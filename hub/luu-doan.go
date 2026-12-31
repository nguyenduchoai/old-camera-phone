package hub

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"os"
	"time"
)

const (
	maxClip = 5 * time.Minute // dài hơn thì một lần tải chiếm hết đường mạng của máy camera
	// clipPoll: mảnh hình xuống đĩa mỗi giây một lần, hỏi dày hơn chừng này không được thêm gì.
	clipPoll = 200 * time.Millisecond
	// clipPatience: camera im quá chừng này thì coi như không còn hình để gửi.
	clipPatience = 5 * time.Second
	// clipTail: hình của lúc này chỉ nằm trên đĩa sau vài giây.
	clipTail = 3 * time.Second
	// clipGap: giờ bắt đầu của tệp ghi là giờ trạm nhận khung, lệch chút ít so với giờ trong tệp trước.
	// Chỉ khoảng hở lớn hơn chừng này mới là lúc camera nghỉ thật.
	clipGap = 500 * time.Millisecond
)

// Vị trí các ô trong một mảnh do mp4Fragment ghi ra.
const (
	moofSeq     = 8 + 12
	moofStart   = 8 + 16 + 8 + 16 + 12
	moofCount   = moofStart + 8 + 12
	moofSamples = moofCount + 8 // mỗi khung 12 byte: độ dài, cỡ, cờ
)

// clipFragment là chỗ nằm của một mảnh trong tệp ghi; hình chỉ được đọc lên lúc gửi.
type clipFragment struct {
	at        time.Time // giờ của khung đầu
	ticks     uint64
	key       bool // mở đầu bằng khung đầy đủ
	off, size int64
}

func ticksToTime(ticks uint64) time.Duration {
	return time.Duration(ticks) * time.Second / clockRate
}

func (f clipFragment) end() time.Time { return f.at.Add(ticksToTime(f.ticks)) }

// clipFile đọc lần lượt từng mảnh của một tệp ghi, kể cả tệp đang ghi dở hay bị cắt ngang vì mất điện.
type clipFile struct {
	rec    Recording
	f      *os.File
	header []byte
	off    int64
}

// openClipFile trả nil khi tệp đã bị xoá hoặc chưa ghi xong phần đầu.
func (s *recordingStore) openClipFile(rec Recording) *clipFile {
	f, err := s.open(rec.ID)
	if err != nil {
		return nil
	}
	c := &clipFile{rec: rec, f: f}
	ftyp, ok := c.boxSize(0, "ftyp")
	moov, ok2 := c.boxSize(ftyp, "moov")
	if ok && ok2 {
		c.off = ftyp + moov
		c.header = c.read(0, c.off)
	}
	if c.header == nil {
		f.Close()
		return nil
	}
	return c
}

// boxSize chỉ nhận khối đã nằm trọn trên đĩa.
func (c *clipFile) boxSize(off int64, name string) (int64, bool) {
	var h [8]byte
	if _, err := c.f.ReadAt(h[:], off); err != nil || string(h[4:]) != name {
		return 0, false
	}
	n := int64(binary.BigEndian.Uint32(h[:]))
	info, err := c.f.Stat()
	return n, err == nil && n >= 8 && off+n <= info.Size()
}

func (c *clipFile) read(off, size int64) []byte {
	b := make([]byte, size)
	if _, err := c.f.ReadAt(b, off); err != nil {
		return nil
	}
	return b
}

// next trả false khi chưa có mảnh trọn vẹn nào nữa; hỏi lại sau thì có thể có.
func (c *clipFile) next() (clipFragment, bool) {
	moof, ok := c.boxSize(c.off, "moof")
	if !ok {
		return clipFragment{}, false
	}
	mdat, ok := c.boxSize(c.off+moof, "mdat")
	b := c.read(c.off, moof)
	if !ok || len(b) < moofSamples {
		return clipFragment{}, false
	}
	samples := b[moofSamples:]
	if n := int(binary.BigEndian.Uint32(b[moofCount:])); n == 0 || n != len(samples)/12 {
		return clipFragment{}, false
	}
	f := clipFragment{
		at:   c.rec.Start.Add(ticksToTime(binary.BigEndian.Uint64(b[moofStart:]))),
		key:  binary.BigEndian.Uint32(samples[8:]) == keyFlags,
		off:  c.off,
		size: moof + mdat,
	}
	for ; len(samples) > 0; samples = samples[12:] {
		f.ticks += uint64(binary.BigEndian.Uint32(samples))
	}
	c.off += f.size
	return f, true
}

// clip đi dọc các tệp ghi của một camera, từ khung đầy đủ gần nhất trước lúc hỏi.
type clip struct {
	store    *recordingStore
	camera   string
	from, to time.Time

	file *clipFile
	lead []clipFragment // đã đọc qua lúc tìm chỗ bắt đầu, chưa gửi
	last time.Time      // hình đã đi qua tới lúc này
	// clock là chỗ của mảnh kế tiếp trong tệp gửi đi, chạy liền dù mỗi tệp ghi tự đếm lại từ 0.
	clock uint64
	seq   uint32
}

func (c *clip) close() {
	if c.file != nil {
		c.file.f.Close()
		c.file = nil
	}
}

// begin tìm chỗ bắt đầu. writing: chưa có gì để gửi nhưng camera đang ghi, đáng để chờ.
func (c *clip) begin() (ok, writing bool) {
	for _, rec := range c.store.find(c.camera, c.from, c.to) {
		writing = writing || rec.Writing
		file := c.store.openClipFile(rec)
		if file == nil {
			continue
		}
		var lead []clipFragment
		for f, more := file.next(); more; f, more = file.next() {
			if f.key && !f.at.After(c.from) {
				lead = nil
			}
			lead = append(lead, f)
			if f.end().After(c.from) {
				c.file, c.lead = file, lead
				return true, writing
			}
		}
		file.f.Close()
	}
	return false, writing
}

// next trả mảnh kế tiếp. over: không bao giờ có thêm nữa.
func (c *clip) next() (f clipFragment, ok, over bool) {
	if len(c.lead) > 0 {
		f, c.lead = c.lead[0], c.lead[1:]
	} else if f, ok = c.file.next(); !ok {
		rec, found := c.store.after(c.file.rec)
		if !found {
			return f, false, false
		}
		// Có tệp mới nghĩa là tệp này đã đóng, nhưng mảnh cuối có thể vừa xuống đĩa ngay sau lần hỏi trên.
		if f, ok = c.file.next(); !ok {
			if !rec.Start.Before(c.to) {
				return f, false, true
			}
			file := c.store.openClipFile(rec)
			if file == nil {
				return f, false, false
			}
			if !bytes.Equal(file.header, c.file.header) { // một tệp MP4 chỉ mang được một cỡ hình, một góc xoay
				file.f.Close()
				return f, false, true
			}
			c.close()
			c.file = file
			if f, ok = file.next(); !ok {
				return f, false, false
			}
		}
	}
	return f, true, !f.at.Before(c.to)
}

// place xếp mảnh vào tệp gửi đi, chừa đúng khoảng camera nghỉ.
func (c *clip) place(f clipFragment) (start uint64) {
	if gap := f.at.Sub(c.last); !c.last.IsZero() && gap > clipGap {
		c.clock += uint64(gap.Seconds() * clockRate)
	}
	start = c.clock
	c.clock += f.ticks
	c.last = f.end()
	return start
}

// header là phần đầu của tệp gửi đi; gọi sau begin.
func (c *clip) header() []byte {
	return clipHeader(c.file.header, c.lead[0].at, c.store.clipTicks(c.camera, c.from, c.to))
}

// pack đọc một mảnh lên và đánh lại số, giờ cho khớp tệp gửi đi; nil khi không đọc được.
func (c *clip) pack(f clipFragment) []byte {
	b := c.file.read(f.off, f.size)
	if b == nil {
		return nil
	}
	c.seq++
	binary.BigEndian.PutUint32(b[moofSeq:], c.seq)
	binary.BigEndian.PutUint64(b[moofStart:], c.place(f))
	return b
}

// complete: đã đi hết khoảng hỏi, có chờ cũng không thêm hình.
func (c *clip) complete() bool {
	return !c.last.Before(c.to) || time.Now().After(c.to.Add(clipTail))
}

// clipTicks đo trước độ dài của cả đoạn; 0 khi hình còn đang tới nên chưa biết.
func (s *recordingStore) clipTicks(camera string, from, to time.Time) uint64 {
	c := &clip{store: s, camera: camera, from: from, to: to}
	defer c.close()
	if ok, _ := c.begin(); !ok {
		return 0
	}
	for {
		f, ok, over := c.next()
		if over || !ok && c.complete() {
			return c.clock
		}
		if !ok {
			return 0
		}
		c.place(f)
	}
}

// after trả đoạn ghi kế tiếp của cùng camera.
func (s *recordingStore) after(r Recording) (Recording, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.list {
		if x.CameraID == r.CameraID && x.Start.After(r.Start) {
			return x, true
		}
	}
	return Recording{}, false
}

// handleClip nối các tệp ghi thành một tệp MP4. Phần chưa xảy ra thì gửi dần từng giây, để máy camera
// bị lấy mất giữa chừng thì phần đã gửi vẫn nằm trên máy xem.
func (h *Hub) handleClip(w http.ResponseWriter, r *http.Request, a access) {
	from, to, ok := timeRange(w, r)
	if !ok {
		return
	}
	camera := r.URL.Query().Get("camera")
	if camera == "" || from.IsZero() || !to.After(from) || to.Sub(from) > maxClip {
		http.Error(w, "cần camera, from và to; to phải sau from, không quá 5 phút", http.StatusBadRequest)
		return
	}
	tick := time.NewTicker(clipPoll)
	defer tick.Stop()
	// wait trả false khi phải bỏ dở: máy xem đi mất, trạm tắt, hoặc quyền xem bị thu.
	wait := func() bool {
		revoked := h.guests.revoked()
		if !h.accessOf(a.Identity).view {
			return false
		}
		select {
		case <-tick.C:
			return true
		case <-revoked:
			return h.accessOf(a.Identity).view
		case <-r.Context().Done():
			return false
		case <-h.stop:
			return false
		}
	}

	c := &clip{store: h.recordings, camera: camera, from: from, to: to}
	defer c.close()
	moved := time.Now()
	for {
		ok, writing := c.begin()
		if ok {
			break
		}
		if !writing || time.Since(moved) > clipPatience {
			http.Error(w, "không có hình trong khoảng này", http.StatusNotFound)
			return
		}
		if !wait() {
			panic(http.ErrAbortHandler)
		}
	}

	conn := http.NewResponseController(w)
	defer conn.SetWriteDeadline(time.Time{})
	// Bỏ dở thì cắt ngang kết nối, để máy xem biết là tệp chưa đủ và hỏi lại sau.
	send := func(b []byte) {
		conn.SetWriteDeadline(time.Now().Add(alertWriteTimeout))
		if b == nil {
			panic(http.ErrAbortHandler)
		}
		if _, err := w.Write(b); err != nil {
			panic(http.ErrAbortHandler)
		}
		conn.Flush()
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", "attachment")
	send(c.header())
	for {
		f, ok, over := c.next()
		if over {
			return
		}
		if !ok {
			if c.complete() || time.Since(moved) > clipPatience {
				return
			}
			if !wait() {
				panic(http.ErrAbortHandler)
			}
			continue
		}
		send(c.pack(f))
		moved = time.Now()
	}
}
