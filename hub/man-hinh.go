package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxTextRunes = 500
	minSwipeMS   = 50
	maxSwipeMS   = 5000
)

// ScreenInput là một thao tác lên màn hình của điện thoại chạy Host. Toạ độ là phần của màn hình,
// từ 0 tới 1, nên không phụ thuộc cỡ ảnh người xem đang thấy.
type ScreenInput struct {
	Action string  `json:"action"` // "tap", "hold", "swipe", "key", "text"
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	X2     float64 `json:"x2"` // điểm cuối của swipe
	Y2     float64 `json:"y2"`
	MS     int     `json:"ms"`   // thời gian vuốt
	Key    string  `json:"key"`  // "back", "home", "recents", "enter", "delete", "wake", "lock"
	Text   string  `json:"text"` // có thể là mật khẩu: không bao giờ ghi vào nhật ký
}

// ScreenDriver là phía app: chụp màn hình và làm thao tác qua quyền Trợ năng của Android.
type ScreenDriver struct {
	Capture func() ([]byte, error) // một ảnh JPEG
	Input   func(ScreenInput) error
	// Watching cho người đứng cạnh điện thoại biết ai đang vào màn hình; rỗng là không còn ai.
	Watching func(login string)
}

// SetScreen bật cho chủ vào màn hình; nil là tắt. Chỉ app trên chính điện thoại gọi được, không có đường nào từ mạng.
func (h *Hub) SetScreen(d *ScreenDriver) {
	var s *screen
	if d != nil {
		s = &screen{driver: *d, idle: h.cfg.ScreenIdle, off: make(chan struct{}), shots: make(chan struct{}, 1), inputs: make(chan struct{}, 1)}
	}
	h.mu.Lock()
	old := h.screen
	h.screen = s
	h.mu.Unlock()
	if old != nil {
		old.close()
	}
}

// screen là một lần bật. Tắt rồi bật lại là một screen khác, nên việc của lần trước không sống sang lần sau.
type screen struct {
	driver ScreenDriver
	idle   time.Duration
	off    chan struct{}
	// Android huỷ thao tác đang làm dở và từ chối lần chụp chen ngang, nên mỗi loại việc chỉ có một lượt.
	// Hai loại tách nhau: chụp bị kẹt vẫn phải bấm được.
	shots, inputs chan struct{}

	mu       sync.Mutex
	closed   bool
	watching string
	leave    *time.Timer
}

var errScreenOff = errors.New("điện thoại chưa bật cho điều khiển màn hình")

// screenRefusal là lý do do chính điện thoại đưa ra.
type screenRefusal struct{ reason string }

func (e screenRefusal) Error() string { return e.reason }

func (s *screen) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	close(s.off)
	if s.leave != nil {
		s.leave.Stop()
	}
	if s.watching != "" {
		s.watching = ""
		s.driver.Watching("")
	}
}

// enter báo lên điện thoại ai đang vào, trước khi bất cứ việc gì của người đó tới máy.
func (s *screen) enter(login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.watching != login {
		s.watching = login
		s.driver.Watching(login)
	}
	if s.leave != nil {
		s.leave.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(s.idle, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.leave == t && !s.closed { // có người vào lại đúng lúc đồng hồ reo thì đồng hồ này đã cũ
			s.watching = ""
			s.driver.Watching("")
		}
	})
	s.leave = t
}

// do chờ tới lượt rồi làm việc. Hết giờ hay bị tắt trong lúc xếp hàng thì việc không bao giờ được làm.
func (s *screen) do(ctx context.Context, turn chan struct{}, work func() error) error {
	select {
	case turn <- struct{}{}:
	case <-s.off:
		return errScreenOff
	case <-ctx.Done():
		return ctx.Err()
	}
	// select chọn ngẫu nhiên khi nhiều nhánh cùng sẵn sàng, nên có lượt rồi vẫn phải hỏi lại.
	if s.isOff() || ctx.Err() != nil {
		<-turn
		if s.isOff() {
			return errScreenOff
		}
		return ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		err := work()
		<-turn // điện thoại kẹt thì giữ lượt tới khi nó xong thật, dù người gọi đã bỏ đi
		done <- err
	}()
	select {
	case err := <-done:
		if s.isOff() {
			return errScreenOff
		}
		if err != nil {
			return screenRefusal{cleanReason(err.Error())}
		}
		return nil
	case <-s.off:
		return errScreenOff
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *screen) isOff() bool {
	select {
	case <-s.off:
		return true
	default:
		return false
	}
}

func (h *Hub) currentScreen() *screen {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.screen
}

// runScreen làm một việc trên màn hình và tự trả lỗi cho người gọi khi không xong.
func (h *Hub) runScreen(w http.ResponseWriter, r *http.Request, a access, work func(context.Context, *screen) error) bool {
	err := errScreenOff
	if s := h.currentScreen(); s != nil {
		ctx, cancel := context.WithTimeout(r.Context(), h.cfg.ControlTimeout)
		defer cancel()
		s.enter(strings.ToLower(a.Login))
		err = work(ctx, s)
	}
	var refusal screenRefusal
	switch {
	case err == nil:
		return true
	case errors.Is(err, errScreenOff):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.As(err, &refusal):
		http.Error(w, refusal.reason, http.StatusUnprocessableEntity)
	default:
		http.Error(w, "điện thoại không trả lời", http.StatusGatewayTimeout)
	}
	return false
}

func (h *Hub) handleScreen(w http.ResponseWriter, r *http.Request, a access) {
	writeJSON(w, http.StatusOK, map[string]bool{"on": h.currentScreen() != nil})
}

func (h *Hub) handleScreenFrame(w http.ResponseWriter, r *http.Request, a access) {
	image := make(chan []byte, 1)
	ok := h.runScreen(w, r, a, func(ctx context.Context, s *screen) error {
		return s.do(ctx, s.shots, func() error {
			b, err := s.driver.Capture()
			image <- b
			return err
		})
	})
	if ok {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(<-image)
	}
}

func (h *Hub) handleScreenInput(w http.ResponseWriter, r *http.Request, a access) {
	b, ok := readBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	v, ok := parseScreenInput(b)
	if !ok {
		http.Error(w, "thao tác không hợp lệ", http.StatusBadRequest)
		return
	}
	ok = h.runScreen(w, r, a, func(ctx context.Context, s *screen) error {
		return s.do(ctx, s.inputs, func() error { return s.driver.Input(v) })
	})
	if ok {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// screenFields là danh sách trắng: thao tác nào phải có đúng những trường nào.
var screenFields = map[string][]string{
	"tap": {"x", "y"}, "hold": {"x", "y"}, "swipe": {"x", "y", "x2", "y2", "ms"}, "key": {"key"}, "text": {"text"},
}

// parseScreenInput bắt đủ và đúng trường: thiếu toạ độ mà coi là 0 thì cú chạm rơi vào góc màn hình.
func parseScreenInput(b []byte) (ScreenInput, bool) {
	var v ScreenInput
	var given map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(b))
	if dec.Decode(&given) != nil {
		return v, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return v, false
	}
	if json.Unmarshal(b, &v) != nil {
		return v, false
	}
	fields, known := screenFields[v.Action]
	if !known || len(given) != len(fields)+1 {
		return v, false
	}
	for _, f := range fields {
		if raw, ok := given[f]; !ok || string(raw) == "null" {
			return v, false
		}
	}
	return v, v.valid()
}

func (v ScreenInput) valid() bool {
	for _, part := range []float64{v.X, v.Y, v.X2, v.Y2} {
		if !(0 <= part && part <= 1) {
			return false
		}
	}
	switch v.Action {
	case "swipe":
		return minSwipeMS <= v.MS && v.MS <= maxSwipeMS
	case "key":
		return slices.Contains([]string{"back", "home", "recents", "enter", "delete", "wake", "lock"}, v.Key)
	case "text":
		return v.Text != "" && utf8.RuneCountInString(v.Text) <= maxTextRunes && !strings.ContainsFunc(v.Text, unicode.IsControl)
	}
	return true
}
