package hub

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/pion/webrtc/v4"
	"tailscale.com/ipn/ipnstate"
)

// Lệnh đi từ chủ tới trạm bằng HTTPS để qua cùng một cửa quyền với mọi việc khác,
// rồi từ trạm tới điện thoại bằng kênh dữ liệu nằm chung kết nối với hình.
//
//	chủ → trạm:         POST /api/cameras/{id}/control  {"action":"torch","value":true}
//	trạm → điện thoại:  {"id":"…","action":"torch","value":true}
//	điện thoại → trạm:  {"type":"reply","id":"…","ok":false,"error":"máy không có đèn"}
//	                    {"type":"state","state":{…}}
const (
	controlLabel    = "control"
	maxZoom         = 10
	maxPhoneMessage = 4 << 10
	maxReasonRunes  = 200
)

// CameraState do điện thoại tự báo. Sai một trường là bỏ cả bản tin, giữ bản cũ.
type CameraState struct {
	Lens      string  `json:"lens"`     // "front" hoặc "back"
	Torch     *bool   `json:"torch"`    // null: máy không có đèn
	Zoom      float64 `json:"zoom"`     // từ 1 tới ZoomMax
	ZoomMax   float64 `json:"zoom_max"` // 1: máy không phóng to được; cao nhất là maxZoom
	Quality   string  `json:"quality"`  // "low", "medium", "high"
	Capturing bool    `json:"capturing"`
}

func validLens(s string) bool    { return s == "front" || s == "back" }
func validQuality(s string) bool { return slices.Contains([]string{"low", "medium", "high"}, s) }

func (c CameraState) valid() bool {
	return validLens(c.Lens) && validQuality(c.Quality) && 1 <= c.Zoom && c.Zoom <= c.ZoomMax && c.ZoomMax <= maxZoom
}

type command struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Value  any    `json:"value"`
}

// valid là danh sách trắng cho lệnh từ ngoài vào. Vùng canh không ở đây vì trạm phải lưu nó: xem handleMotion.
func (c command) valid() bool {
	switch v := c.Value.(type) {
	case bool:
		return c.Action == "torch" || c.Action == "capture"
	case float64:
		return c.Action == "zoom" && 1 <= v && v <= maxZoom
	case string:
		return c.Action == "lens" && validLens(v) || c.Action == "quality" && validQuality(v)
	}
	return false
}

func parseCommand(b []byte) (command, bool) {
	var in struct {
		Action string `json:"action"`
		Value  any    `json:"value"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil {
		return command{}, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return command{}, false
	}
	c := command{Action: in.Action, Value: in.Value}
	return c, c.valid()
}

type reply struct {
	ok     bool
	reason string
}

// controlLink là đầu kênh lệnh ở phía trạm của một phiên phát. session.mu giữ nó.
type controlLink struct {
	deliver func([]byte) error // đưa một lệnh tới camera
	ready   chan struct{}      // đóng khi deliver dùng được
	waiting map[string]chan reply
	state   *CameraState
}

var errOffline = errors.New("camera không kết nối")

func (s *session) attachControl(dc *webrtc.DataChannel) {
	if dc.Label() != controlLabel {
		return
	}
	dc.OnMessage(func(m webrtc.DataChannelMessage) { s.fromPhone(m.Data) })
	dc.OnOpen(func() { s.openControl(func(b []byte) error { return dc.SendText(string(b)) }) })
}

func (s *session) openControl(deliver func([]byte) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.control.deliver == nil { // mỗi phiên chỉ nhận kênh lệnh đầu tiên
		s.control.deliver = deliver
		close(s.control.ready)
	}
}

// fromPhone đọc tin từ điện thoại. Điện thoại có thể hỏng hoặc bị chiếm, nên tin lạ thì bỏ qua.
func (s *session) fromPhone(b []byte) {
	if len(b) > maxPhoneMessage {
		return
	}
	var m struct {
		Type  string       `json:"type"`
		ID    string       `json:"id"`
		OK    bool         `json:"ok"`
		Error string       `json:"error"`
		State *CameraState `json:"state"`
	}
	if json.Unmarshal(b, &m) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch m.Type {
	case "reply":
		if ch, ok := s.control.waiting[m.ID]; ok {
			delete(s.control.waiting, m.ID)
			ch <- reply{ok: m.OK, reason: cleanReason(m.Error)} // sức chứa 1 và chỉ gửi một lần
		}
	case "state":
		if m.State != nil && m.State.valid() {
			s.control.state = m.State
		}
	}
}

func cleanReason(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxReasonRunes {
		s = string(r[:maxReasonRunes])
	}
	if s == "" {
		return "điện thoại không làm được lệnh này"
	}
	return s
}

func (s *session) phoneState() *CameraState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.control.state
}

// send gửi một lệnh và chờ đúng câu trả lời của lệnh đó.
func (s *session) send(ctx context.Context, c command) (reply, error) {
	c.ID = rand.Text()
	b, err := json.Marshal(c)
	if err != nil {
		return reply{}, err
	}
	// Điện thoại vừa nối thì kênh lệnh mở sau vài phần giây; chờ thay vì báo mất kết nối.
	select {
	case <-s.control.ready:
	case <-s.done:
		return reply{}, errOffline
	case <-ctx.Done():
		return reply{}, ctx.Err()
	}
	answer := make(chan reply, 1)
	s.mu.Lock()
	deliver := s.control.deliver
	s.control.waiting[c.ID] = answer
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.control.waiting, c.ID)
		s.mu.Unlock()
	}()
	if err := deliver(b); err != nil {
		return reply{}, errOffline
	}
	select {
	case r := <-answer:
		return r, nil
	case <-s.done:
		return reply{}, errOffline
	case <-ctx.Done():
		return reply{}, ctx.Err()
	}
}

func (h *Hub) handleControl(w http.ResponseWriter, r *http.Request, a access) {
	id := r.PathValue("id")
	h.mu.Lock()
	_, known := h.cameras.get(id)
	s := h.sessions[id]
	h.mu.Unlock()
	if !known {
		http.Error(w, "không có camera này", http.StatusNotFound)
		return
	}
	b, ok := readBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	c, ok := parseCommand(b)
	if !ok {
		http.Error(w, "lệnh không hợp lệ", http.StatusBadRequest)
		return
	}
	if s == nil {
		http.Error(w, errOffline.Error(), http.StatusConflict)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.ControlTimeout)
	defer cancel()
	res, err := s.send(ctx, c)
	switch {
	case errors.Is(err, errOffline):
		http.Error(w, errOffline.Error(), http.StatusConflict)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		http.Error(w, "điện thoại không trả lời", http.StatusGatewayTimeout)
	case err != nil:
		serverError(w, "gửi lệnh", err)
	case !res.ok:
		http.Error(w, res.reason, http.StatusUnprocessableEntity)
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// pathReporter là phần thêm của Identifier: biết hình đang đi đường nào tới từng thiết bị.
type pathReporter interface {
	Paths(ctx context.Context) (map[string]string, error)
}

// pathOf cho biết hình đang đi thẳng hay đi vòng tới một thiết bị.
// Không dựa vào Relay để kết luận đi vòng: Tailscale luôn điền trường đó, kể cả khi đi thẳng.
func pathOf(p *ipnstate.PeerStatus) string {
	switch {
	case p == nil || !p.Active:
		return ""
	case p.CurAddr != "":
		return "direct"
	default:
		return "relay"
	}
}
