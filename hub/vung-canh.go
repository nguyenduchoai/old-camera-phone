package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"
)

// watchCells: khung hình chia 16 cột, 9 hàng; ô số = hàng × 16 + cột, đếm trên hình chưa xoay.
const watchCells = 16 * 9

// greetTries: điện thoại vừa nối còn bận mở máy ảnh nên có thể trả lời trễ, thử lại vài lần rồi thôi.
const greetTries = 3

// MotionSettings là độ nhạy và những ô không cần canh, do chủ đặt cho từng camera.
type MotionSettings struct {
	Sensitivity string `json:"sensitivity"` // "low", "medium", "high"
	Lens        string `json:"lens"`        // ống kính lúc vẽ: cùng một ô ở ống kính kia là chỗ khác
	Ignore      []int  `json:"ignore"`
}

// defaultMotion cũng là mức điện thoại tự dùng mỗi khi vừa nối.
func defaultMotion() MotionSettings {
	return MotionSettings{Sensitivity: "medium", Lens: "back", Ignore: []int{}}
}

// same so tác dụng: không bỏ ô nào thì vẽ ở ống kính nào cũng như nhau.
func (m MotionSettings) same(o MotionSettings) bool {
	return m.Sensitivity == o.Sensitivity && slices.Equal(m.Ignore, o.Ignore) && (m.Lens == o.Lens || len(m.Ignore) == 0)
}

func (c Camera) motion() MotionSettings {
	if c.Motion == nil {
		return defaultMotion()
	}
	return *c.Motion
}

func parseMotion(b []byte) (MotionSettings, bool) {
	var m MotionSettings
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil {
		return m, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return m, false
	}
	if m.Lens == "" && len(m.Ignore) == 0 {
		m.Lens = "back"
	}
	slices.Sort(m.Ignore)
	m.Ignore = append([]int{}, slices.Compact(m.Ignore)...) // luôn là mảng: trang xem duyệt nó, null là trang hỏng
	n := len(m.Ignore)
	// Bỏ qua cả khung là tắt báo mà không ai biết, nên không nhận.
	inside := n == 0 || m.Ignore[0] >= 0 && m.Ignore[n-1] < watchCells && n < watchCells
	return m, inside && validQuality(m.Sensitivity) && validLens(m.Lens)
}

func (h *Hub) handleMotion(w http.ResponseWriter, r *http.Request, a access) {
	b, ok := readBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	m, ok := parseMotion(b)
	if !ok {
		http.Error(w, "vùng canh hoặc độ nhạy không hợp lệ", http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	h.mu.Lock()
	cam, known := h.cameras.get(id)
	var err error
	if known {
		cam.Motion = &m
		err = h.cameras.put(cam)
	}
	s := h.sessions[id]
	h.mu.Unlock()
	switch {
	case !known:
		http.Error(w, "không có camera này", http.StatusNotFound)
	case err != nil:
		serverError(w, "lưu vùng canh", err)
	default:
		// Người đặt đóng trang ngay sau khi bấm thì điện thoại vẫn phải nhận được.
		ctx := context.WithoutCancel(r.Context())
		writeJSON(w, http.StatusOK, map[string]bool{"applied": s != nil && h.tellMotion(ctx, id, s) == nil})
	}
}

var errMotionRefused = errors.New("điện thoại không nhận vùng canh")

// phoneMotion nhớ thiết lập điện thoại đang dùng trong một lần nối.
type phoneMotion struct {
	turn  chan struct{}   // sức chứa 1, ai giữ thì được gửi và đụng tới using
	using *MotionSettings // nil là không chắc
}

func newPhoneMotion() phoneMotion {
	m := defaultMotion()
	return phoneMotion{turn: make(chan struct{}, 1), using: &m}
}

// tell gửi thiết lập đang lưu, trừ khi điện thoại đã dùng đúng thiết lập này.
// Mỗi lúc chỉ một lệnh, và luôn đọc bản mới nhất, để hai lần đặt sát nhau không áp ngược thứ tự.
func (p *phoneMotion) tell(ctx context.Context, done <-chan struct{}, saved func() MotionSettings, send func(context.Context, command) (reply, error)) error {
	select {
	case p.turn <- struct{}{}:
		defer func() { <-p.turn }()
	case <-done:
		return errOffline
	case <-ctx.Done():
		return ctx.Err()
	}
	m := saved()
	if p.using != nil && p.using.same(m) {
		return nil
	}
	r, err := send(ctx, command{Action: "motion", Value: m})
	if err != nil {
		p.using = nil // có thể máy đã nhận mà câu trả lời bị mất: lần sau phải gửi lại
		return err
	}
	if !r.ok {
		return errMotionRefused
	}
	p.using = &m
	return nil
}

func (h *Hub) tellMotion(ctx context.Context, id string, s *session) error {
	ctx, cancel := context.WithTimeout(ctx, h.cfg.ControlTimeout)
	defer cancel()
	return s.tellMotion(ctx, func() MotionSettings {
		h.mu.Lock()
		defer h.mu.Unlock()
		cam, _ := h.cameras.get(id)
		return cam.motion()
	})
}

func (s *session) tellMotion(ctx context.Context, saved func() MotionSettings) error {
	return s.motion.tell(ctx, s.done, saved, s.send)
}

// greetMotion: điện thoại vừa nối đang dùng mức mặc định, đưa cho nó thiết lập đã lưu.
func (h *Hub) greetMotion(id string, s *session) {
	select {
	case <-s.control.ready:
	case <-s.done:
		return
	}
	for range greetTries {
		err := h.tellMotion(context.Background(), id, s)
		if err == nil || errors.Is(err, errMotionRefused) || errors.Is(err, errOffline) {
			return
		}
		select {
		case <-s.done:
			return
		case <-time.After(h.cfg.ControlTimeout):
		}
	}
}
