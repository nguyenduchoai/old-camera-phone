package hub

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// maxWrongInvites: ai trong mạng cũng gọi được cửa đổi mã, nên đoán sai chừng này lần là huỷ mã.
const maxWrongInvites = 5

var errBadInvite = errors.New("mã mời sai, đã dùng hoặc đã hết hạn")

// guestStore giữ những tài khoản được mời vào xem và mã mời đang chờ. Mã chỉ nằm trong bộ nhớ:
// trạm khởi động lại là mã cũ hết dùng.
type guestStore struct {
	path string

	mu      sync.Mutex
	logins  []string
	removed chan struct{} // đóng rồi thay mới mỗi khi xoá một khách
	code    string
	expires time.Time
	wrong   int
}

func openGuests(path string) (*guestStore, error) {
	s := &guestStore{path: path, removed: make(chan struct{})}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.logins); err != nil {
		return nil, fmt.Errorf("đọc %s: %w", path, err)
	}
	// Tệp bị sửa tay có thể lọt một mục rỗng, mà thiết bị gắn tag thì có Login rỗng.
	s.logins = cleanLogins(s.logins)
	return s, nil
}

func (s *guestStore) has(login string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.logins, login)
}

func (s *guestStore) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.logins...) // không bao giờ nil, để JSON ra [] chứ không ra null
}

// invite tạo mã mới và bỏ mã đang chờ.
func (s *guestStore) invite(life time.Duration) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.code, s.expires, s.wrong = rand.Text(), time.Now().Add(life), 0
	return s.code
}

// join đổi mã lấy quyền xem. Kiểm tra, ghi khách và huỷ mã nằm trong một khoá, nên hai người
// dùng cùng một mã cùng lúc thì chỉ một người vào được.
func (s *guestStore) join(login, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.code == "" || !time.Now().Before(s.expires) {
		s.code = ""
		return errBadInvite
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.code)) != 1 {
		if s.wrong++; s.wrong >= maxWrongInvites {
			s.code = ""
		}
		return errBadInvite
	}
	if !slices.Contains(s.logins, login) {
		if err := s.save(append(slices.Clone(s.logins), login)); err != nil {
			return err
		}
	}
	s.code = ""
	return nil
}

func (s *guestStore) remove(login string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.logins, login)
	if i < 0 {
		return false, nil
	}
	if err := s.save(slices.Delete(slices.Clone(s.logins), i, i+1)); err != nil {
		return true, err
	}
	close(s.removed)
	s.removed = make(chan struct{})
	return true, nil
}

// revoked trả kênh sẽ đóng ở lần xoá khách kế tiếp, để các đường đang mở xét lại quyền.
func (s *guestStore) revoked() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removed
}

// save chỉ đổi danh sách đang dùng khi đã ghi được xuống đĩa.
func (s *guestStore) save(next []string) error {
	slices.Sort(next)
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(s.path, b); err != nil {
		return err
	}
	s.logins = next
	return nil
}

func (h *Hub) handleInvite(w http.ResponseWriter, r *http.Request, a access) {
	writeJSON(w, http.StatusOK, struct {
		Code    string `json:"code"`
		Seconds int    `json:"seconds"`
	}{h.guests.invite(h.cfg.InviteLife), int(h.cfg.InviteLife.Seconds())})
}

func (h *Hub) handleJoin(w http.ResponseWriter, r *http.Request, a access) {
	if a.view { // đã xem được rồi thì đừng tiêu mất mã đang dành cho người khác
		w.WriteHeader(http.StatusOK)
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes)).Decode(&in); err != nil {
		http.Error(w, "nội dung không hợp lệ", http.StatusBadRequest)
		return
	}
	switch err := h.guests.join(strings.ToLower(a.Login), in.Code); {
	case errors.Is(err, errBadInvite):
		http.Error(w, err.Error(), http.StatusForbidden)
	case err != nil:
		serverError(w, "lưu khách", err)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

func (h *Hub) handleGuests(w http.ResponseWriter, r *http.Request, a access) {
	writeJSON(w, http.StatusOK, h.guests.list())
}

func (h *Hub) handleRemoveGuest(w http.ResponseWriter, r *http.Request, a access) {
	login := strings.ToLower(r.PathValue("login"))
	known, err := h.guests.remove(login)
	switch {
	case err != nil:
		serverError(w, "xoá khách", err)
	case !known:
		http.Error(w, "không có khách này", http.StatusNotFound)
	default:
		h.dropViewersOf(login)
		w.WriteHeader(http.StatusNoContent)
	}
}

// dropViewersOf cắt hình đang phát: kết nối hình mở một lần rồi chạy mãi, chặn yêu cầu mới
// thôi thì người vừa bị xoá vẫn xem tiếp tới khi tự tắt trang.
func (h *Hub) dropViewersOf(login string) {
	h.mu.Lock()
	all := make([]*session, 0, len(h.sessions))
	for _, s := range h.sessions {
		all = append(all, s)
	}
	h.mu.Unlock()
	for _, s := range all {
		s.dropLogin(login)
	}
}
