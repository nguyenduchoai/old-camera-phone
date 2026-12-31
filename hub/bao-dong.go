package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"
)

const (
	// maxMissed: điện thoại mất mạng cả tuần thì chỉ báo chừng này tin mới nhất, phần còn lại xem trong danh sách sự kiện.
	maxMissed = 20
	// alertWriteTimeout: quá hạn này mà máy xem chưa nhận thì coi như đã rớt mạng.
	alertWriteTimeout = 30 * time.Second
	// noEvents là mốc của một trạm chưa có sự kiện nào.
	noEvents = "0"
)

// alert là một tin báo chuyển động gửi về điện thoại.
type alert struct {
	Event
	Camera string `json:"camera"` // rỗng khi camera đã bị gỡ
}

// markTime đọc giờ nằm sẵn trong mã sự kiện, để tìm được chỗ nối tiếp cả khi sự kiện đó đã bị dọn.
func markTime(mark string) (ms int64, ok bool) {
	if mark == noEvents {
		return 0, true
	}
	m := eventFile.FindStringSubmatch(mark)
	if m == nil {
		return 0, false
	}
	ms, err := strconv.ParseInt(m[1], 10, 64)
	return ms, err == nil
}

// last trả mốc của sự kiện mới nhất.
func (s *eventStore) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.list) == 0 {
		return noEvents
	}
	return s.list[len(s.list)-1].ID
}

// since như after, nhưng bỏ bớt tin cũ khi máy xem đã lỡ quá nhiều.
func (s *eventStore) since(mark string) ([]Event, <-chan struct{}) {
	all, added := s.after(mark)
	return all[max(0, len(all)-maxMissed):], added
}

// after trả những sự kiện sau mốc, cũ trước mới sau, và một kênh sẽ đóng khi có sự kiện mới hơn.
// Lấy cả hai trong một khoá nên không sự kiện nào lọt vào giữa.
func (s *eventStore) after(mark string) ([]Event, <-chan struct{}) {
	ms, _ := markTime(mark)
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.list, func(e Event) bool { return e.ID == mark }) + 1
	if i == 0 {
		for i < len(s.list) && s.list[i].At.UnixMilli() <= ms {
			i++
		}
	}
	return slices.Clone(s.list[i:]), s.added
}

func (h *Hub) cameraName(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	cam, _ := h.cameras.get(id)
	return cam.Name
}

// handleAlerts giữ một kết nối mở, đẩy tin chuyển động và những trục trặc đang có xuống. Mỗi máy xem tự đi theo mốc của mình trong
// danh sách sự kiện, nên máy bị kẹt không giữ chân camera hay máy khác.
func (h *Hub) handleAlerts(w http.ResponseWriter, r *http.Request, a access) {
	mark := r.Header.Get("Last-Event-ID")
	if _, ok := markTime(mark); !ok {
		mark = h.events.last()
	}
	conn := http.NewResponseController(w)
	send := func(text string) error {
		conn.SetWriteDeadline(time.Now().Add(alertWriteTimeout))
		if _, err := w.Write([]byte(text)); err != nil {
			return err
		}
		return conn.Flush()
	}
	defer conn.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	// Gửi lại đúng mốc máy xem đưa, không phải mốc mới nhất: mạng rớt thêm lần nữa trước khi
	// gửi hết phần đã lỡ thì máy xem vẫn hỏi lại được từ chỗ cũ.
	if send("id: "+mark+"\n\n") != nil {
		return
	}
	beat := time.NewTicker(h.cfg.AlertBeat)
	defer beat.Stop()
	told := -1 // chưa gửi tình trạng lần nào
	for {
		problems, revision, changed := h.currentProblems()
		revoked := h.guests.revoked()
		missed, added := h.events.since(mark)
		if !h.accessOf(a.Identity).view { // quyền có thể đã bị thu từ lúc mở đường
			return
		}
		for _, e := range missed {
			b, err := json.Marshal(alert{e, h.cameraName(e.CameraID)})
			if err != nil || send(fmt.Sprintf("id: %s\ndata: %s\n\n", e.ID, b)) != nil {
				return
			}
			mark = e.ID
		}
		if revision != told {
			// Không kèm id: đây là tình trạng lúc này chứ không phải tin để nhận bù, và app bản cũ bỏ qua khối không id.
			b, err := json.Marshal(map[string]any{"problems": problems})
			if err != nil || send(fmt.Sprintf("event: status\ndata: %s\n\n", b)) != nil {
				return
			}
			told = revision
		}
		select {
		case <-added:
		case <-changed:
		case <-revoked:
		case <-beat.C:
			if send(":\n\n") != nil {
				return
			}
		case <-r.Context().Done():
			return
		case <-h.stop:
			return
		}
	}
}
