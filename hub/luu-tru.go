package hub

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxEvents chặn một camera hỏng hay bị chiếm gửi ảnh tới khi đầy ổ đĩa.
const maxEvents = 2000

// writeAtomic ghi tệp tạm rồi đổi tên, để mất điện giữa chừng không làm hỏng tệp cũ.
func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tam-*") // CreateTemp đặt quyền 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// cameraStore không tự khoá: Hub.mu giữ nó.
type cameraStore struct {
	path string
	m    map[string]Camera
}

func openCameras(path string) (*cameraStore, error) {
	s := &cameraStore{path: path, m: map[string]Camera{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Camera
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("đọc %s: %w", path, err)
	}
	for _, c := range list {
		s.m[c.ID] = c
	}
	return s, nil
}

func (s *cameraStore) get(id string) (Camera, bool) { c, ok := s.m[id]; return c, ok }

func (s *cameraStore) list() []Camera { return sorted(s.m) }

func (s *cameraStore) put(c Camera) error {
	next := maps.Clone(s.m)
	next[c.ID] = c
	return s.save(next)
}

func (s *cameraStore) remove(id string) error {
	next := maps.Clone(s.m)
	delete(next, id)
	return s.save(next)
}

// save chỉ đổi danh sách đang dùng khi đã ghi được xuống đĩa.
func (s *cameraStore) save(next map[string]Camera) error {
	b, err := json.MarshalIndent(sorted(next), "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(s.path, b); err != nil {
		return err
	}
	s.m = next
	return nil
}

func sorted(m map[string]Camera) []Camera {
	out := make([]Camera, 0, len(m))
	for _, c := range m {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Camera) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) })
	return out
}

// eventStore: mỗi sự kiện là một tệp ảnh, tên tệp mang đủ giờ và mã camera,
// nên không có tệp mục lục nào để lệch với ảnh.
type eventStore struct {
	dir   string
	mu    sync.Mutex
	list  []Event       // cũ nhất trước
	added chan struct{} // đóng rồi thay mới mỗi khi có thêm sự kiện
}

var eventFile = regexp.MustCompile(`^(\d+)_[A-Z0-9]+_([A-Za-z0-9]+)$`)
var plainID = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func openEvents(dir string) (*eventStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	s := &eventStore{dir: dir, added: make(chan struct{})}
	for _, f := range files {
		id, isJPEG := strings.CutSuffix(f.Name(), ".jpg")
		m := eventFile.FindStringSubmatch(id)
		if !isJPEG || m == nil {
			continue
		}
		ms, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			continue
		}
		s.list = append(s.list, Event{ID: id, CameraID: m[2], At: time.UnixMilli(ms).UTC()})
	}
	slices.SortStableFunc(s.list, func(a, b Event) int { return a.At.Compare(b.At) })
	return s, nil
}

func (s *eventStore) path(id string) string { return filepath.Join(s.dir, id+".jpg") }

func (s *eventStore) add(cameraID string, at time.Time, snapshot []byte) (Event, error) {
	if !plainID.MatchString(cameraID) {
		return Event{}, fmt.Errorf("mã camera lạ: %q", cameraID)
	}
	at = at.UTC().Truncate(time.Millisecond)
	ev := Event{ID: fmt.Sprintf("%d_%s_%s", at.UnixMilli(), rand.Text(), cameraID), CameraID: cameraID, At: at}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeAtomic(s.path(ev.ID), snapshot); err != nil {
		return Event{}, err
	}
	s.list = append(s.list, ev)
	close(s.added)
	s.added = make(chan struct{})
	for len(s.list) > maxEvents {
		if err := os.Remove(s.path(s.list[0].ID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return ev, err
		}
		s.list = s.list[1:]
	}
	return ev, nil
}

func (s *eventStore) newestFirst() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append(make([]Event, 0, len(s.list)), s.list...)
	slices.Reverse(out)
	return out
}

// snapshot chỉ mở tệp của sự kiện có trong danh sách, nên mã do người gọi đưa
// vào không bao giờ thành đường dẫn tuỳ ý.
func (s *eventStore) snapshot(id string) ([]byte, error) {
	s.mu.Lock()
	known := slices.ContainsFunc(s.list, func(e Event) bool { return e.ID == id })
	s.mu.Unlock()
	if !known {
		return nil, fs.ErrNotExist
	}
	return os.ReadFile(s.path(id))
}

func (h *Hub) handleNewEvent(w http.ResponseWriter, r *http.Request, a access) {
	b, ok := readBody(w, r, maxSnapBytes)
	if !ok {
		return
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil {
		http.Error(w, "ảnh phải là JPEG", http.StatusBadRequest)
		return
	}
	// Mã camera và giờ do trạm quyết: máy cũ hay sai giờ và không được mạo danh máy khác.
	ev, err := h.events.add(a.NodeID, time.Now(), b)
	if err != nil {
		serverError(w, "lưu sự kiện", err)
		return
	}
	writeJSON(w, http.StatusCreated, ev)
}

func (h *Hub) handleEvents(w http.ResponseWriter, r *http.Request, a access) {
	from, to, ok := timeRange(w, r)
	if !ok {
		return
	}
	evs := h.events.newestFirst()
	evs = slices.DeleteFunc(evs, func(e Event) bool {
		return !from.IsZero() && e.At.Before(from) || !to.IsZero() && !e.At.Before(to)
	})
	writeJSON(w, http.StatusOK, evs)
}

func (h *Hub) handleSnapshot(w http.ResponseWriter, r *http.Request, a access) {
	b, err := h.events.snapshot(r.PathValue("id"))
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "không có ảnh này", http.StatusNotFound)
		return
	}
	if err != nil {
		serverError(w, "đọc ảnh", err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(b)
}
