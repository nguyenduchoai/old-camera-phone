package hub

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// galleryBefore: đoạn chép bắt đầu từ chừng này trước lúc có chuyển động.
const galleryBefore = 5 * time.Second

// GalleryDriver là thư viện ảnh của điện thoại chạy trạm, do app cài đặt.
type GalleryDriver struct {
	// Save chép tệp MP4 vào thư viện ảnh. Trạm xoá tệp ngay sau khi hàm này trả về.
	Save func(file, camera string, at time.Time) error
	// Wants, nếu có, trả lời chuyển động lúc at có nằm trong giờ chép chủ đã chọn không. nil là lúc nào cũng chép.
	Wants func(at time.Time) bool
	// Failed, nếu có, được gọi mỗi khi chưa chép được, kể cả khi trạm hỏng trước lúc gọi Save (máy đầy thì hết chỗ cho tệp tạm).
	Failed func()
}

// galleryNote nằm trên đĩa, để máy tắt ngang rồi mở lại vẫn biết còn phải chép những gì.
type galleryNote struct {
	Mark    string   `json:"mark"`    // đã xét tới sự kiện này
	Pending []string `json:"pending"` // còn phải chép, cũ trước mới sau
}

// gallery chép đoạn có chuyển động vào thư viện ảnh. Tắt thì note là nil và không có tệp nào trên đĩa.
type gallery struct {
	dir  string
	wake chan struct{}

	mu     sync.Mutex
	driver *GalleryDriver
	note   *galleryNote
	retry  map[string]time.Time // chưa đưa lại sự kiện này trước giờ đó
}

func openGallery(dir string) *gallery {
	g := &gallery{dir: dir, wake: make(chan struct{}, 1), retry: map[string]time.Time{}}
	if err := os.RemoveAll(g.drafts()); err != nil { // tệp tạm của lần bị tắt ngang
		log.Printf("dọn tệp tạm của thư viện ảnh: %v", err)
	}
	b, err := os.ReadFile(g.path())
	if err != nil {
		return g
	}
	var n galleryNote
	err = json.Unmarshal(b, &n)
	if _, ok := markTime(n.Mark); err != nil || !ok {
		log.Printf("sổ thư viện ảnh hỏng, bắt đầu lại từ lúc này: %v", err)
		return g
	}
	n.Pending = slices.DeleteFunc(n.Pending, func(id string) bool { return !eventFile.MatchString(id) })
	g.note = &n
	return g
}

func (g *gallery) path() string   { return filepath.Join(g.dir, "gallery.json") }
func (g *gallery) drafts() string { return filepath.Join(g.dir, "gallery") }

func (g *gallery) saveNote() {
	b, err := json.Marshal(g.note)
	if err == nil {
		err = writeAtomic(g.path(), b)
	}
	if err != nil {
		log.Printf("lưu sổ thư viện ảnh: %v", err)
	}
}

// SetGallery bật việc tự chép đoạn có chuyển động vào thư viện ảnh, tính từ lúc bật lần đầu; nil là tắt hẳn.
func (h *Hub) SetGallery(d *GalleryDriver) { h.gallery.set(d, h.events) }

func (g *gallery) set(d *GalleryDriver, events *eventStore) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.driver = d
	switch {
	case d == nil:
		g.note = nil
		clear(g.retry)
		if err := os.Remove(g.path()); err != nil && !os.IsNotExist(err) {
			log.Printf("xoá sổ thư viện ảnh: %v", err)
		}
	case g.note == nil:
		g.note = &galleryNote{Mark: events.last()}
		g.saveNote()
	}
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// next trả sự kiện đã tới lúc chép; chưa có thì id rỗng và wait là lúc nên xem lại.
func (g *gallery) next(events *eventStore, after time.Duration) (d *GalleryDriver, id string, added <-chan struct{}, wait time.Duration) {
	wait = time.Hour
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.driver == nil {
		return
	}
	fresh, added := events.after(g.note.Mark)
	for _, e := range fresh {
		g.note.Mark = e.ID
		// Hỏi đúng một lần, lúc vừa thấy chuyển động: chủ đổi giờ về sau không đụng tới đoạn đã nhận chép hay đã bỏ.
		if g.driver.Wants == nil || g.driver.Wants(e.At) {
			g.note.Pending = append(g.note.Pending, e.ID)
		}
	}
	if len(fresh) > 0 {
		g.saveNote()
	}
	for _, id := range g.note.Pending {
		ms, _ := markTime(id)
		due := time.UnixMilli(ms).Add(after + clipTail)
		if t := g.retry[id]; t.After(due) {
			due = t
		}
		left := time.Until(due)
		if left <= 0 {
			return g.driver, id, added, 0
		}
		wait = min(wait, left)
	}
	return g.driver, "", added, wait
}

// done gạch sự kiện khỏi sổ, hoặc hẹn lần sau nếu chưa chép được.
func (g *gallery) done(id string, err error, retry time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.note == nil { // chủ vừa tắt
		return
	}
	if err != nil {
		log.Printf("chưa chép được đoạn hình vào thư viện ảnh: %v", err)
		g.retry[id] = time.Now().Add(retry)
		return
	}
	delete(g.retry, id)
	g.note.Pending = slices.DeleteFunc(g.note.Pending, func(x string) bool { return x == id })
	g.saveNote()
}

func (h *Hub) galleryLoop() {
	for {
		d, id, added, wait := h.gallery.next(h.events, h.cfg.GalleryAfter)
		if id != "" {
			err := h.saveToGallery(d, id)
			if err != nil && d.Failed != nil {
				d.Failed()
			}
			h.gallery.done(id, err, h.cfg.GalleryRetry)
		}
		select {
		case <-h.stop:
			return
		case <-added:
		case <-h.gallery.wake:
		case <-time.After(wait):
		}
	}
}

// saveToGallery trả nil cả khi không có hình nào để chép: hỏi lại cũng không có thêm.
func (h *Hub) saveToGallery(d *GalleryDriver, id string) error {
	camera := eventFile.FindStringSubmatch(id)[2]
	ms, _ := markTime(id)
	at := time.UnixMilli(ms).UTC()
	c := &clip{store: h.recordings, camera: camera, from: at.Add(-galleryBefore), to: at.Add(h.cfg.GalleryAfter)}
	defer c.close()
	if ok, _ := c.begin(); !ok {
		return nil
	}
	if err := os.MkdirAll(h.gallery.drafts(), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(h.gallery.drafts(), "*.mp4")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(c.header())
	for err == nil {
		part, ok, over := c.next()
		if !ok || over {
			break
		}
		_, err = f.Write(c.pack(part))
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return d.Save(f.Name(), h.cameraName(camera), at)
}
