package hub

import (
	"slices"
	"time"
)

// Việc trục trặc mà điện thoại xem cần biết ngay. Bốn việc sau do điện thoại quay tự báo,
// riêng mất hình thì trạm tự thấy.
const (
	ProblemNoPicture  = "no_picture"
	ProblemHot        = "hot"         // nóng, đã tự giảm chất lượng
	ProblemTooHot     = "too_hot"     // quá nóng, đã tạm dừng quay
	ProblemUnplugged  = "unplugged"   // mất nguồn sạc
	ProblemLowBattery = "low_battery" // sắp hết pin
)

// PhoneHealth là pin và nhiệt độ của điện thoại chạy trạm.
type PhoneHealth struct {
	Battery     int      `json:"battery"` // phần trăm
	Plugged     bool     `json:"plugged"`
	Temperature float64  `json:"temperature"` // độ C của pin; 0 là máy không cho biết
	Problems    []string `json:"problems"`
}

// Problem là một trục trặc đang diễn ra ở một camera.
type Problem struct {
	CameraID    string    `json:"camera_id"`
	Camera      string    `json:"camera"`
	Kind        string    `json:"kind"`
	Since       time.Time `json:"since"`
	Battery     int       `json:"battery,omitempty"`
	Temperature float64   `json:"temperature,omitempty"`
}

func (p Problem) same(o Problem) bool { return p.CameraID == o.CameraID && p.Kind == o.Kind }

func (v PhoneHealth) valid() bool {
	if v.Battery < 0 || v.Battery > 100 || !(-30 <= v.Temperature && v.Temperature <= 100) {
		return false
	}
	for i, k := range v.Problems {
		if !slices.Contains([]string{ProblemHot, ProblemTooHot, ProblemUnplugged, ProblemLowBattery}, k) || slices.Contains(v.Problems[:i], k) {
			return false
		}
	}
	return true
}

// condition là tình trạng chung của các camera. Hub.mu giữ nó.
type condition struct {
	phone *PhoneHealth
	// fine là lần cuối thấy từng camera có hình, hoặc không có hình vì được bảo tạm dừng.
	// Chỉ có camera đã nối xong ít nhất một lần từ lúc trạm chạy: máy cũ bỏ không thì không nhắc mãi,
	// máy còn đang bắt tay qua mạng yếu thì chưa coi là mất hình.
	fine     map[string]time.Time
	problems []Problem
	revision int
	changed  chan struct{} // đóng rồi thay mới mỗi khi danh sách trục trặc đổi
}

func newCondition() condition {
	return condition{fine: map[string]time.Time{}, problems: []Problem{}, changed: make(chan struct{})}
}

// currentProblems trả danh sách đang có, số hiệu của nó và một kênh sẽ đóng khi có danh sách mới.
func (h *Hub) currentProblems() ([]Problem, int, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.condition.problems, h.condition.revision, h.condition.changed
}

func (h *Hub) conditionLoop() {
	tick := time.NewTicker(max(h.cfg.PictureGrace/10, time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case <-h.stop:
			return
		case now := <-tick.C:
			h.mu.Lock()
			h.review(now)
			h.mu.Unlock()
		}
	}
}

// review tính lại danh sách trục trặc. Người gọi giữ h.mu.
func (h *Hub) review(now time.Time) {
	c := &h.condition
	found := []Problem{}
	add := func(p Problem) {
		p.Since = now
		if i := slices.IndexFunc(c.problems, p.same); i >= 0 {
			p.Since = c.problems[i].Since
		}
		found = append(found, p)
	}
	fine := map[string]time.Time{}
	for _, cam := range h.cameras.list() {
		s := h.sessions[cam.ID]
		last, joined := c.fine[cam.ID]
		if s != nil {
			st := s.phoneState()
			if !joined && s.connected() || s.live() || st != nil && !st.Capturing {
				last, joined = now, true
			}
		}
		if joined {
			fine[cam.ID] = last
			if now.Sub(last) >= h.cfg.PictureGrace {
				add(Problem{CameraID: cam.ID, Camera: cam.Name, Kind: ProblemNoPicture})
			}
		}
		if cam.ID == LocalCameraID && c.phone != nil {
			for _, kind := range c.phone.Problems {
				add(Problem{CameraID: cam.ID, Camera: cam.Name, Kind: kind, Battery: c.phone.Battery, Temperature: c.phone.Temperature})
			}
		}
	}
	c.fine = fine
	// Chỉ đổi khi có trục trặc mới hay vừa hết: pin và nhiệt độ nhích liên tục, gửi theo từng lần
	// nhích thì điện thoại xem phải thức cả đêm.
	if len(found) == len(c.problems) && !slices.ContainsFunc(found, func(p Problem) bool { return !slices.ContainsFunc(c.problems, p.same) }) {
		return
	}
	c.problems = found
	c.revision++
	close(c.changed)
	c.changed = make(chan struct{})
}

// SetHealth báo pin và nhiệt độ của máy; false là tin không hợp lệ và bị bỏ qua.
func (c *LocalCamera) SetHealth(v PhoneHealth) bool {
	if !v.valid() {
		return false
	}
	v.Problems = append([]string{}, v.Problems...)
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	c.h.condition.phone = &v
	c.h.review(time.Now())
	return true
}
