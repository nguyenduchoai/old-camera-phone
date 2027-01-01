package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// Máy có NPU nhận người giúp máy yếu. Máy yếu tự canh chuyển động và tự ghi sự kiện, chỉ gửi ảnh nhỏ sang
// hỏi có người không. Hỏi không được thì nó tự nhận, nên mọi trục trặc ở đây phải lộ ra ngay thành lỗi.

const (
	maxPersonBytes = 200 << 10 // ảnh 480 điểm nặng chừng 60 KB
	maxPersonSide  = 640
	maxPersonReply = 4 << 10
)

var (
	errNoHelper  = errors.New("chưa có máy nào nhận người giúp")
	errBadHelper = errors.New("máy giúp trả lời sai")
	errNotHost   = errors.New("địa chỉ này không phải app Host, hoặc app Host ở đó còn cũ")
)

// helper là máy đang nhận người giúp máy này; IP rỗng là không có.
type helper struct {
	IP   string `json:"ip"`
	Name string `json:"name"`
}

type helping struct {
	path string

	// change giữ suốt lúc đổi và báo cho app, để hai lần đổi sát nhau không báo ngược thứ tự.
	change sync.Mutex
	told   func(name string)

	mu     sync.Mutex
	by     helper
	finder func(jpeg []byte) (float64, error)
	asking map[string]bool // máy nào đang có ảnh chờ trả lời
}

// openHelping coi tệp hỏng như chưa ai giúp: máy vẫn tự nhận được, không đáng để camera ngừng quay.
func openHelping(path string) *helping {
	p := &helping{path: path, asking: map[string]bool{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p
	}
	if err == nil {
		err = json.Unmarshal(b, &p.by)
	}
	if err != nil {
		log.Printf("đọc máy giúp: %v", err)
		p.by = helper{}
	}
	return p
}

func (p *helping) helper() helper {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.by
}

func (p *helping) set(by helper) error {
	p.change.Lock()
	defer p.change.Unlock()
	b, err := json.Marshal(by)
	if err != nil {
		return err
	}
	if err := writeAtomic(p.path, b); err != nil {
		return err
	}
	p.mu.Lock()
	p.by = by
	p.mu.Unlock()
	if p.told != nil {
		p.told(by.Name)
	}
	return nil
}

// tell báo cho app biết máy nào đang giúp, ngay lúc này và mỗi khi đổi.
func (p *helping) tell(f func(name string)) {
	p.change.Lock()
	defer p.change.Unlock()
	if p.told = f; f != nil {
		f(p.helper().Name)
	}
}

// begin trả phần nhận người nếu máy node được hỏi lúc này. Khác nil thì phải gọi end sau khi xong.
func (p *helping) begin(node string) func(jpeg []byte) (float64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finder == nil || p.asking[node] {
		return nil
	}
	p.asking[node] = true
	return p.finder
}

func (p *helping) end(node string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.asking, node)
}

// ---- app gọi vào ----

// SetPersonFinder cho máy khác của chủ hỏi trong ảnh có người không, tới khi đặt lại nil.
func (h *Hub) SetPersonFinder(f func(jpeg []byte) (float64, error)) {
	h.helping.mu.Lock()
	defer h.helping.mu.Unlock()
	h.helping.finder = f
}

// Help nhận người giúp app Host ở địa chỉ url, hoặc thôi giúp.
func (h *Hub) Help(url string, on bool) error {
	method := http.MethodPut
	if !on {
		method = http.MethodDelete
	}
	_, code, err := h.callHost(method, url+"/api/helper", nil, remoteTimeout)
	if err != nil {
		return err
	}
	if code != http.StatusNoContent {
		return errNotHost
	}
	return nil
}

// Helping hỏi app Host ở địa chỉ url xem máy này có đang giúp nó không: chủ có thể đã bỏ ngay ở máy đó.
func (h *Hub) Helping(url string) (bool, error) {
	b, code, err := h.callHost(http.MethodGet, url+"/api/helper", nil, remoteTimeout)
	if err != nil {
		return false, err
	}
	var v struct {
		You *bool `json:"you"`
	}
	if code != http.StatusOK || json.Unmarshal(b, &v) != nil || v.You == nil {
		return false, errNotHost
	}
	return *v.You, nil
}

// DropHelper thôi nhờ máy khác.
func (h *Hub) DropHelper() error { return h.helping.set(helper{}) }

// AskHelper hỏi máy đang giúp xem trong ảnh có người không: từ 0 tới 1. Lỗi thì máy này phải tự nhận.
func (h *Hub) AskHelper(jpeg []byte) (float64, error) {
	by := h.helping.helper()
	if by.IP == "" {
		return 0, errNoHelper
	}
	b, code, err := h.callHost(http.MethodPost, "http://"+net.JoinHostPort(by.IP, "80")+"/api/person", jpeg, h.cfg.HelperTimeout)
	if err != nil {
		return 0, err
	}
	var v struct {
		Score *float64 `json:"score"`
	}
	if code != http.StatusOK || json.Unmarshal(b, &v) != nil || v.Score == nil || !validScore(*v.Score) {
		return 0, errBadHelper
	}
	return *v.Score, nil
}

func validScore(s float64) bool { return 0 <= s && s <= 1 }

func (h *Hub) callHost(method, url string, body []byte, timeout time.Duration) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	q, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	c := h.remoteClient()
	resp, err := c.Do(q)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPersonReply))
	return b, resp.StatusCode, err
}

// ---- máy khác gọi vào ----

func (h *Hub) handleHelper(w http.ResponseWriter, r *http.Request, a access) {
	by := h.helping.helper()
	writeJSON(w, http.StatusOK, map[string]bool{"you": by.IP != "" && by.IP == callerIP(r)})
}

// handleSetHelper: máy đang gọi tới sẽ nhận người giúp máy này. Địa chỉ lấy từ chính kết nối, không đọc từ nội dung:
// ảnh trong nhà sẽ được gửi tới đó.
func (h *Hub) handleSetHelper(w http.ResponseWriter, r *http.Request, a access) {
	h.changeHelper(w, helper{IP: callerIP(r), Name: a.NodeName})
}

func (h *Hub) handleDropHelper(w http.ResponseWriter, r *http.Request, a access) {
	h.changeHelper(w, helper{})
}

func (h *Hub) changeHelper(w http.ResponseWriter, by helper) {
	if err := h.helping.set(by); err != nil {
		serverError(w, "lưu máy giúp", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func callerIP(r *http.Request) string {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr) // cửa vào đã nhận diện được địa chỉ này nên nó đúng dạng
	return ip
}

// handlePerson trả điểm có người trong ảnh. Ảnh chỉ nằm trong bộ nhớ: không ghi xuống đĩa, không ghi vào nhật ký.
func (h *Hub) handlePerson(w http.ResponseWriter, r *http.Request, a access) {
	b, ok := readBody(w, r, maxPersonBytes)
	if !ok {
		return
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil || size.Width > maxPersonSide || size.Height > maxPersonSide {
		http.Error(w, "phải là ảnh JPEG, mỗi cạnh không quá 640 điểm", http.StatusBadRequest)
		return
	}
	find := h.helping.begin(a.NodeID)
	if find == nil {
		http.Error(w, "máy này đang bận hoặc không nhận người giúp", http.StatusServiceUnavailable)
		return
	}
	defer h.helping.end(a.NodeID)
	score, err := find(b)
	if err != nil || !validScore(score) {
		http.Error(w, "máy này không nhận được hình", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]float64{"score": score})
}
