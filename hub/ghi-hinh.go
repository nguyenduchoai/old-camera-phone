package hub

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
	"old-camera-phone/retention"
)

const (
	recordQueue   = 2048             // gói chờ ghi; đầy nghĩa là ổ đĩa quá chậm, khi đó bỏ gói chứ không bắt hình trực tiếp chờ
	reorderWindow = 1024             // một khung đầy đủ cỡ 1080p có thể dài vài trăm gói
	flushTicks    = clockRate        // mỗi giây nối một mảnh xuống tệp
	syncEvery     = 5 * time.Second  // mất điện thì mất nhiều nhất chừng này
	seekEvery     = 10 * time.Second // khoảng cách khung đầy đủ, để tua không phải giải mã từ đầu tệp
	idleAfter     = 2 * time.Second  // ngừng gửi quá lâu là tạm dừng: đóng đoạn
	minSegment    = clockRate        // đoạn dưới 1 giây thì bỏ, iPhone không mở được tệp quá ngắn
	retryAfter    = 5 * time.Second
)

// Recording là một đoạn hình đã lưu trên ổ đĩa của trạm.
type Recording struct {
	ID       string    `json:"id"`
	CameraID string    `json:"camera_id"`
	Start    time.Time `json:"start"`
	Seconds  float64   `json:"seconds"`
	Bytes    int64     `json:"bytes"`
	Writing  bool      `json:"writing"` // đang ghi dở, vẫn xem được phần đã ghi
}

func (r Recording) end() time.Time {
	return r.Start.Add(time.Duration(r.Seconds * float64(time.Second)))
}

// recordingStore: tên tệp mang giờ bắt đầu và mã camera, giờ sửa tệp là lúc kết thúc,
// nên không có tệp mục lục nào để lệch với hình. Tệp tên khác thì không bao giờ đụng tới.
type recordingStore struct {
	dir  string
	mu   sync.Mutex
	list []Recording // cũ nhất trước
}

var recordingFile = regexp.MustCompile(`^(\d{1,15})_([A-Za-z0-9]+)\.mp4$`)

func openRecordings(dir string) (*recordingStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	s := &recordingStore{dir: dir}
	for _, f := range files {
		m := recordingFile.FindStringSubmatch(f.Name())
		info, err := f.Info()
		if m == nil || err != nil || !info.Mode().IsRegular() {
			continue
		}
		ms, _ := strconv.ParseInt(m[1], 10, 64)
		start := time.UnixMilli(ms).UTC()
		s.list = append(s.list, Recording{
			ID: m[1] + "_" + m[2], CameraID: m[2], Start: start,
			Seconds: max(0, info.ModTime().Sub(start).Seconds()), Bytes: info.Size(),
		})
	}
	slices.SortStableFunc(s.list, func(a, b Recording) int { return a.Start.Compare(b.Start) })
	return s, nil
}

func (s *recordingStore) path(id string) string { return filepath.Join(s.dir, id+".mp4") }

func (s *recordingStore) index(id string) int {
	return slices.IndexFunc(s.list, func(r Recording) bool { return r.ID == id })
}

func (s *recordingStore) add(r Recording) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, r)
	slices.SortStableFunc(s.list, func(a, b Recording) int { return a.Start.Compare(b.Start) })
}

func (s *recordingStore) update(r Recording) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(r.ID); i >= 0 {
		s.list[i] = r
	}
}

func (s *recordingStore) drop(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropLocked(id)
}

func (s *recordingStore) dropLocked(id string) error {
	if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err // còn trên đĩa thì còn trong danh sách, lần dọn sau thử lại
	}
	if i := s.index(id); i >= 0 {
		s.list = slices.Delete(s.list, i, i+1)
	}
	return nil
}

func (s *recordingStore) clean(now time.Time, keep retention.Limits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	segs := make([]retention.Segment, len(s.list))
	for i, r := range s.list {
		segs[i] = retention.Segment{Path: r.ID, Start: r.Start, Bytes: r.Bytes, Writing: r.Writing}
	}
	for _, id := range retention.ToDelete(segs, now, keep) {
		if err := s.dropLocked(id); err != nil {
			log.Printf("xoá đoạn ghi cũ %s: %v", id, err)
		}
	}
}

func (s *recordingStore) find(camera string, from, to time.Time) []Recording {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Recording{}
	for _, r := range s.list {
		if (camera == "" || r.CameraID == camera) && (from.IsZero() || r.end().After(from)) && (to.IsZero() || r.Start.Before(to)) {
			out = append(out, r)
		}
	}
	return out
}

// open chỉ mở tệp của đoạn có trong danh sách, nên mã do người gọi đưa vào không thành đường dẫn tuỳ ý.
func (s *recordingStore) open(id string) (*os.File, error) {
	s.mu.Lock()
	known := s.index(id) >= 0
	s.mu.Unlock()
	if !known {
		return nil, fs.ErrNotExist
	}
	return os.Open(s.path(id))
}

// segment là tệp đang ghi.
type segment struct {
	rec      Recording
	rotation int
	f        *os.File
	sps, pps []byte
	seq      int
	ticks    uint64 // độ dài đã xuống tệp
	pending  []frame
	pendingT uint64
	lastTS   uint32 // giờ gốc của khung cuối trong pending
	synced   time.Time
}

// recorder ghi hình của một lần phát xuống đĩa. Chỉ một goroutine dùng nó.
type recorder struct {
	store   *recordingStore
	camera  string
	length  time.Duration
	wantKey func()
	turn    func() int // góc xoay hiện tại của máy quay

	seg      *segment
	sps, pps []byte
	broken   bool // vừa mất gói: các khung sau đều hỏng cho tới khung đầy đủ kế tiếp
	padding  int
	lastKey  time.Time
	retryAt  time.Time
}

func newBuilder() *samplebuilder.SampleBuilder {
	return samplebuilder.New(reorderWindow, &codecs.H264Packet{IsAVC: true}, clockRate)
}

func (r *recorder) run(packets <-chan *rtp.Packet) {
	b := newBuilder()
	drain := func() {
		for s := b.Pop(); s != nil; s = b.Pop() {
			// Trình duyệt gửi gói đệm để đo đường truyền; bộ ghép đếm chúng là gói rơi.
			dropped := int(s.PrevDroppedPackets)
			if dropped > r.padding {
				r.broken = true
			}
			r.padding = max(0, r.padding-dropped)
			r.write(s.Data, s.PacketTimestamp, uint32(s.Duration.Seconds()*clockRate+0.5))
		}
	}
	idle := time.NewTimer(idleAfter)
	defer idle.Stop()
	for {
		select {
		case p, ok := <-packets:
			if !ok {
				b.Flush()
				drain()
				r.closeSegment()
				return
			}
			idle.Reset(idleAfter)
			if len(p.Payload) == 0 {
				r.padding++
			}
			b.Push(p)
			drain()
		case <-idle.C:
			b.Flush()
			drain()
			r.closeSegment()
			b, r.padding, r.broken = newBuilder(), 0, false
		}
	}
}

// write nhận một khung. ts là giờ gốc trong gói hình; ticks là độ dài do bộ ghép đoán,
// chỉ dùng tạm cho khung cuối cùng, khi chưa có khung sau để đối chiếu.
func (r *recorder) write(data []byte, ts, ticks uint32) {
	r.stretchLast(ts)
	f, sps, pps := splitFrame(data)
	f.ticks = ticks
	changed := false
	if len(sps) > 0 {
		changed = r.sps != nil && !bytes.Equal(sps, r.sps)
		r.sps = sps
	}
	if len(pps) > 0 {
		changed = changed || r.pps != nil && !bytes.Equal(pps, r.pps)
		r.pps = pps
	}
	if len(f.data) == 0 {
		return
	}
	now := time.Now()
	if !f.key {
		if r.seg == nil {
			if now.After(r.retryAt) { // ổ đĩa đang hỏng thì xin cũng vô ích, chỉ tốn đường truyền
				r.wantKey()
			}
			return
		}
		if r.broken {
			r.wantKey() // khung trước đó đứng yên tới khung lành kế tiếp, nhờ stretchLast
			return
		}
		if now.Sub(r.lastKey) >= seekEvery || now.Sub(r.seg.rec.Start) >= r.length {
			r.wantKey()
		}
	} else {
		r.broken, r.lastKey = false, now
		if r.seg != nil && (changed || r.seg.rotation != r.turn() || now.Sub(r.seg.rec.Start) >= r.length) {
			r.closeSegment()
		}
		if r.seg == nil && !r.openSegment(now) {
			return
		}
	}
	s := r.seg
	if f.key || s.pendingT >= flushTicks {
		if !r.flush() {
			return
		}
	}
	s.pending = append(s.pending, f)
	s.pendingT += uint64(ticks)
	s.lastTS = ts
}

// stretchLast kéo khung cuối dài tới đúng lúc khung mới bắt đầu. Không dùng thẳng độ dài của bộ ghép:
// gói đệm của Chrome mang cùng giờ với khung trước nên làm nó tính ra 0, và khung bị bỏ thì không được tính.
func (r *recorder) stretchLast(ts uint32) {
	if r.seg == nil || len(r.seg.pending) == 0 {
		return
	}
	s := r.seg
	last := &s.pending[len(s.pending)-1]
	if gap := ts - s.lastTS; gap > 0 && gap < uint32(idleAfter.Seconds()*clockRate) {
		s.pendingT += uint64(gap) - uint64(last.ticks)
		last.ticks = gap
	}
}

// splitFrame tách phần khai báo (SPS, PPS) khỏi phần hình: MP4 để khai báo ở đầu tệp.
func splitFrame(data []byte) (f frame, sps, pps []byte) {
	for len(data) > 4 {
		n := int(binary.BigEndian.Uint32(data))
		if n == 0 || n > len(data)-4 {
			break
		}
		nal := data[4 : 4+n]
		switch nal[0] & 31 {
		case 7:
			sps = bytes.Clone(nal)
		case 8:
			pps = bytes.Clone(nal)
		case 9: // dấu ngăn khung, MP4 không cần
		default:
			f.key = f.key || nal[0]&31 == 5
			f.data = append(f.data, data[:4+n]...)
		}
		data = data[4+n:]
	}
	return f, sps, pps
}

func (r *recorder) openSegment(now time.Time) bool {
	if now.Before(r.retryAt) || r.sps == nil || r.pps == nil {
		return false
	}
	width, height, err := spsSize(r.sps)
	if err != nil {
		r.fail(err)
		return false
	}
	start := now.UTC().Truncate(time.Millisecond)
	rec := Recording{ID: fmt.Sprintf("%d_%s", start.UnixMilli(), r.camera), CameraID: r.camera, Start: start, Writing: true}
	f, err := os.OpenFile(r.store.path(rec.ID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		r.fail(err)
		return false
	}
	r.seg = &segment{rec: rec, rotation: r.turn(), f: f, synced: now}
	r.store.add(rec)
	return r.append(mp4Header(r.sps, r.pps, width, height, r.seg.rotation))
}

func (r *recorder) append(b []byte) bool {
	s := r.seg
	n, err := s.f.Write(b)
	s.rec.Bytes += int64(n)
	if err == nil && time.Since(s.synced) >= syncEvery {
		s.synced = time.Now()
		err = s.f.Sync()
	}
	if err != nil {
		s.pending = nil
		r.fail(err)
		r.closeSegment()
		return false
	}
	return true
}

func (r *recorder) flush() bool {
	s := r.seg
	if len(s.pending) == 0 {
		return true
	}
	s.seq++
	if !r.append(mp4Fragment(s.seq, s.ticks, s.pending)) {
		return false
	}
	s.ticks += s.pendingT
	s.pending, s.pendingT = nil, 0
	s.rec.Seconds = float64(s.ticks) / clockRate
	r.store.update(s.rec)
	return true
}

func (r *recorder) closeSegment() {
	if r.seg == nil || !r.flush() || r.seg == nil {
		return // flush hỏng thì đã tự đóng
	}
	s := r.seg
	r.seg = nil
	if err := errors.Join(s.f.Sync(), s.f.Close()); err != nil {
		r.fail(err)
	}
	if s.ticks < minSegment {
		if err := r.store.drop(s.rec.ID); err != nil {
			log.Printf("bỏ đoạn quá ngắn: %v", err)
		}
		return
	}
	s.rec.Writing = false
	r.store.update(s.rec)
}

func (r *recorder) fail(err error) {
	log.Printf("ghi hình camera %s: %v", r.camera, err)
	r.retryAt = time.Now().Add(retryAfter)
}

func (h *Hub) cleanLoop() {
	tick := time.NewTicker(h.cfg.CleanEvery)
	defer tick.Stop()
	for {
		select {
		case <-h.stop:
			return
		case now := <-tick.C:
			h.recordings.clean(now, h.cfg.Keep)
		}
	}
}

// timeRange đọc from và to; bỏ trống là không giới hạn đầu đó. Viết sai thì tự trả lời 400.
func timeRange(w http.ResponseWriter, r *http.Request) (from, to time.Time, ok bool) {
	for name, t := range map[string]*time.Time{"from": &from, "to": &to} {
		v := r.URL.Query().Get(name)
		if v == "" {
			continue
		}
		var err error
		if *t, err = time.Parse(time.RFC3339, v); err != nil {
			http.Error(w, name+" phải là giờ dạng 2026-12-29T15:00:00+07:00", http.StatusBadRequest)
			return from, to, false
		}
	}
	return from, to, true
}

func (h *Hub) handleRecordings(w http.ResponseWriter, r *http.Request, _ access) {
	from, to, ok := timeRange(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, h.recordings.find(r.URL.Query().Get("camera"), from, to))
}

func (h *Hub) handleRecording(w http.ResponseWriter, r *http.Request, _ access) {
	f, err := h.recordings.open(r.PathValue("id"))
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "không có đoạn này", http.StatusNotFound)
		return
	}
	if err != nil {
		serverError(w, "mở đoạn ghi", err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "video/mp4")
	http.ServeContent(w, r, "", time.Time{}, f)
}
