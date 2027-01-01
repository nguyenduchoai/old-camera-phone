// Package hub là trạm trung tâm: nhận hình từ điện thoại cũ, phát lại cho người xem.
//
// Trạm không có mật khẩu riêng. Mọi quyết định cho hay không cho đều dựa vào
// danh tính mà Tailscale xác nhận cho kết nối đó.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pion/webrtc/v4"
	"old-camera-phone/retention"
)

const (
	maxNameRunes = 60
	maxJSONBytes = 4 << 10
	maxSDPBytes  = 64 << 10
	maxSnapBytes = 2 << 20
)

// Identity là thứ Tailscale xác nhận về đầu bên kia của một kết nối.
type Identity struct {
	NodeID   string // mã cố định của thiết bị, không đổi khi đổi tên hay đổi IP
	NodeName string
	Login    string // tài khoản đăng nhập; rỗng với thiết bị gắn tag
	Tags     []string
}

// Identifier hỏi Tailscale xem địa chỉ này là ai. Không biết thì phải trả lỗi.
type Identifier interface {
	Identify(ctx context.Context, remoteAddr string) (Identity, error)
}

type Config struct {
	Owners    []string // toàn quyền; bắt buộc có ít nhất một
	Viewers   []string // chỉ xem
	CameraTag string   // thiết bị gắn tag này được xin làm camera
	DataDir   string
	// ControlTimeout là thời gian chờ điện thoại trả lời một lệnh điều khiển.
	ControlTimeout time.Duration
	// SegmentLength là độ dài một tệp ghi hình; CleanEvery là nhịp dọn đoạn cũ theo Keep.
	SegmentLength time.Duration
	CleanEvery    time.Duration
	Keep          retention.Limits
	// InviteLife là hạn của mã mời một lần cho người dùng tài khoản khác.
	InviteLife time.Duration
	// AlertBeat là nhịp gửi một dòng rỗng trên đường báo chuyển động, để điện thoại biết đường còn sống.
	// Giữ trên 45 giây: dưới mức đó Tailscale coi đường luôn bận, cứ 3 giây lại dò một lần, tốn pin.
	AlertBeat time.Duration
	// ScreenIdle: chủ ngừng xem màn hình chừng này thì điện thoại thôi báo là đang có người vào.
	ScreenIdle time.Duration
	// PictureGrace: camera đang phải quay mà không có hình quá chừng này thì báo là mất hình.
	PictureGrace time.Duration
	// GalleryAfter: đoạn chép vào thư viện ảnh kéo tới chừng này sau lúc có chuyển động.
	// GalleryRetry: thư viện không nhận thì chờ chừng này rồi đưa lại.
	GalleryAfter time.Duration
	GalleryRetry time.Duration
	// Client gọi sang trạm khác, để hiện camera của máy khác. App phải đưa vào client đi trong Tailscale.
	Client *http.Client
	// HelperTimeout là thời gian chờ máy giúp nhận người. Máy yếu nhìn 4 khung mỗi giây, chờ lâu là lỡ khung sau.
	HelperTimeout time.Duration
}

func DefaultConfig() Config {
	return Config{CameraTag: "tag:camera", DataDir: "data", ControlTimeout: 5 * time.Second,
		SegmentLength: time.Minute, CleanEvery: time.Minute, Keep: retention.DefaultLimits(), InviteLife: 5 * time.Minute, AlertBeat: 2 * time.Minute, ScreenIdle: 10 * time.Second, PictureGrace: 30 * time.Second,
		GalleryAfter: 20 * time.Second, GalleryRetry: time.Minute, HelperTimeout: 400 * time.Millisecond}
}

type Event struct {
	ID       string    `json:"id"`
	CameraID string    `json:"camera_id"`
	At       time.Time `json:"at"`
}

type Camera struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Approved bool   `json:"approved"`
	// Rotation là số độ phải xoay hình theo chiều kim đồng hồ cho đứng thẳng: app Android gửi
	// hình theo chiều của cảm biến, còn trình duyệt thì đã tự xoay sẵn.
	Rotation int  `json:"rotation,omitempty"`
	Live     bool `json:"live"`
	// State là tình trạng do chính điện thoại báo; nil khi điện thoại không kết nối.
	State *CameraState `json:"state,omitempty"`
	// Motion là vùng canh và độ nhạy; nil trong tệp lưu là chưa ai đặt.
	Motion *MotionSettings `json:"motion,omitempty"`
	// Health là pin và nhiệt độ; chỉ có ở camera nằm ngay trong máy chạy trạm.
	Health *PhoneHealth `json:"health,omitempty"`
	// Path: "direct" là đi thẳng, "relay" là vòng qua máy chủ trung gian, rỗng là chưa biết.
	Path string `json:"path,omitempty"`
}

type Hub struct {
	cfg    Config
	who    Identifier
	rtc    *webrtc.API
	events *eventStore
	guests *guestStore

	recordings *recordingStore
	gallery    *gallery
	helping    *helping
	stop       chan struct{}
	stopOnce   sync.Once
	background sync.WaitGroup // việc phải xong trước khi trạm tắt: đóng tệp đang ghi

	// mu giữ chung danh sách camera và phiên phát, để gỡ một camera và nhận
	// phiên phát mới của chính nó không bao giờ chen vào nhau.
	mu        sync.Mutex
	cameras   *cameraStore
	sessions  map[string]*session
	remotes   map[*Remote]struct{} // camera ở máy khác đang hiện trên máy này; nil là trạm đã tắt
	condition condition
	screen    *screen // nil: điện thoại chưa cho vào màn hình
}

// New dựng trạm. rtc mang cấu hình cổng UDP đi trong Tailscale.
func New(cfg Config, who Identifier, rtc *webrtc.API) (*Hub, error) {
	cfg.Owners, cfg.Viewers = cleanLogins(cfg.Owners), cleanLogins(cfg.Viewers)
	if len(cfg.Owners) == 0 {
		return nil, errors.New("chưa khai chủ của trạm")
	}
	if cfg.ControlTimeout <= 0 {
		return nil, errors.New("thời gian chờ lệnh phải lớn hơn 0")
	}
	// Mức giữ bằng 0 nghĩa là xoá sạch hình, nên coi là khai sai.
	if cfg.SegmentLength <= 0 || cfg.CleanEvery <= 0 || cfg.Keep.MaxBytes <= 0 || cfg.Keep.MaxAge <= 0 {
		return nil, errors.New("độ dài đoạn ghi, nhịp dọn và mức giữ hình phải lớn hơn 0")
	}
	if cfg.InviteLife <= 0 || cfg.AlertBeat <= 0 || cfg.ScreenIdle <= 0 || cfg.PictureGrace <= 0 || cfg.GalleryAfter <= 0 || cfg.GalleryRetry <= 0 || cfg.HelperTimeout <= 0 {
		return nil, errors.New("hạn của mã mời, nhịp giữ đường báo, thời gian chờ màn hình, chờ hình, chép vào thư viện ảnh và chờ máy giúp phải lớn hơn 0")
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	cameras, err := openCameras(filepath.Join(cfg.DataDir, "cameras.json"))
	if err != nil {
		return nil, err
	}
	events, err := openEvents(filepath.Join(cfg.DataDir, "events"))
	if err != nil {
		return nil, err
	}
	guests, err := openGuests(filepath.Join(cfg.DataDir, "guests.json"))
	if err != nil {
		return nil, err
	}
	recordings, err := openRecordings(filepath.Join(cfg.DataDir, "recordings"))
	if err != nil {
		return nil, err
	}
	recordings.clean(time.Now(), cfg.Keep)
	h := &Hub{cfg: cfg, who: who, rtc: rtc, events: events, guests: guests, recordings: recordings, gallery: openGallery(cfg.DataDir), helping: openHelping(filepath.Join(cfg.DataDir, "helper.json")), cameras: cameras, sessions: map[string]*session{}, remotes: map[*Remote]struct{}{}, condition: newCondition(), stop: make(chan struct{})}
	h.background.Go(h.cleanLoop)
	h.background.Go(h.conditionLoop)
	h.background.Go(h.galleryLoop)
	return h, nil
}

// cleanLogins bỏ mục rỗng: thiết bị gắn tag có Login rỗng, để sót một mục rỗng
// là mọi thiết bị gắn tag thành chủ.
func cleanLogins(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (h *Hub) Close() error {
	h.SetScreen(nil)
	h.closeRemotes()
	h.mu.Lock()
	all := make([]*session, 0, len(h.sessions))
	for _, s := range h.sessions {
		all = append(all, s)
	}
	clear(h.sessions)
	h.mu.Unlock()
	for _, s := range all {
		s.close()
	}
	h.stopOnce.Do(func() { close(h.stop) })
	h.background.Wait()
	return nil
}

// access là những việc một thiết bị được làm.
type access struct {
	Identity
	view, manage, register, publish bool
	join                            bool // được đưa mã mời ra đổi lấy quyền xem
}

func (h *Hub) accessOf(id Identity) access {
	a := access{Identity: id}
	h.mu.Lock()
	cam, known := h.cameras.get(id.NodeID)
	h.mu.Unlock()
	// Vai camera đè lên vai của tài khoản: điện thoại cũ đăng nhập bằng tài khoản
	// của chủ, nhưng người nhặt được nó không được xem các camera khác.
	if known && cam.Approved {
		a.publish, a.register = true, true
		return a
	}
	login := strings.ToLower(id.Login)
	owner := login != "" && slices.Contains(h.cfg.Owners, login)
	a.manage = owner
	a.view = owner || login != "" && (slices.Contains(h.cfg.Viewers, login) || h.guests.has(login))
	a.join = login != "" // thiết bị gắn tag không thuộc về ai nên không thành khách được
	a.register = owner || h.cfg.CameraTag != "" && slices.Contains(id.Tags, h.cfg.CameraTag)
	return a
}

func (h *Hub) Handler() http.Handler {
	type handler func(http.ResponseWriter, *http.Request, access)
	var crossOrigin http.CrossOriginProtection
	mux := http.NewServeMux()
	route := func(pattern string, allowed func(access) bool, fn handler) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			a := r.Context().Value(accessKey{}).(access)
			if !allowed(a) {
				http.Error(w, "thiết bị này không có quyền", http.StatusForbidden)
				return
			}
			fn(w, r, a)
		})
	}
	view := func(a access) bool { return a.view }
	manage := func(a access) bool { return a.manage }
	register := func(a access) bool { return a.register }
	publish := func(a access) bool { return a.publish }
	join := func(a access) bool { return a.join }
	anyone := func(a access) bool { return a.view || a.register }

	route("GET /{$}", anyone, h.handleHome)
	route("GET /xem-lai", view, playbackPage)
	route("GET /camera", register, servePage("camera.html"))
	route("GET /moi", join, servePage("moi.html"))
	route("GET /moi/{file}", join, h.handleInviteAsset)
	route("GET /assets/{file}", anyone, h.handleAsset)
	route("GET /api/me", anyone, h.handleMe)
	route("POST /api/cameras/register", register, h.handleRegister)
	route("GET /api/cameras", view, h.handleCameras)
	route("POST /api/cameras/{id}/approve", manage, h.handleApprove)
	route("DELETE /api/cameras/{id}", manage, h.handleRemove)
	route("POST /api/cameras/{id}/watch", view, h.handleWatch)
	route("POST /api/cameras/{id}/control", manage, h.handleControl)
	route("PUT /api/cameras/{id}/motion", manage, h.handleMotion)
	route("POST /api/publish", publish, h.handlePublish)
	route("POST /api/events", publish, h.handleNewEvent)
	route("GET /api/events", view, h.handleEvents)
	route("GET /api/alerts", view, h.handleAlerts)
	route("GET /man-hinh", manage, servePage("man-hinh.html"))
	route("GET /api/screen", manage, h.handleScreen)
	// POST vì bộ chặn trang web lạ không xét GET.
	route("POST /api/screen/frame", manage, h.handleScreenFrame)
	route("POST /api/screen/input", manage, h.handleScreenInput)
	route("GET /api/recordings", view, h.handleRecordings)
	route("GET /api/recordings/{id}", view, h.handleRecording)
	route("GET /api/clip", view, h.handleClip)
	route("GET /api/events/{id}/snapshot", view, h.handleSnapshot)
	route("POST /api/invites", manage, h.handleInvite)
	route("POST /api/join", join, h.handleJoin)
	route("GET /api/helper", manage, h.handleHelper)
	route("PUT /api/helper", manage, h.handleSetHelper)
	route("DELETE /api/helper", manage, h.handleDropHelper)
	route("POST /api/person", manage, h.handlePerson)
	route("GET /api/guests", manage, h.handleGuests)
	route("DELETE /api/guests/{login}", manage, h.handleRemoveGuest)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Cross-Origin-Resource-Policy", "same-origin")
		hd.Set("Content-Security-Policy", contentPolicy)

		id, err := h.who.Identify(r.Context(), r.RemoteAddr)
		if err != nil || id.NodeID == "" {
			http.Error(w, "không nhận diện được thiết bị", http.StatusForbidden)
			return
		}
		a := h.accessOf(id)
		if !a.view && !a.register && !a.join {
			http.Error(w, "thiết bị này không có quyền", http.StatusForbidden)
			return
		}
		// Quyền đi theo thiết bị, nên trang web lạ mở trên máy của chủ cũng mang
		// quyền của chủ. Phải chặn yêu cầu xuất phát từ trang khác.
		if err := crossOrigin.Check(r); err != nil {
			http.Error(w, "yêu cầu đến từ trang web khác", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accessKey{}, a)))
	})
}

type accessKey struct{}

func (h *Hub) handleRegister(w http.ResponseWriter, r *http.Request, a access) {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes)).Decode(&in); err != nil {
		http.Error(w, "nội dung không hợp lệ", http.StatusBadRequest)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = a.NodeName
	}
	if utf8.RuneCountInString(in.Name) > maxNameRunes {
		http.Error(w, "tên camera quá dài", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	cam, _ := h.cameras.get(a.NodeID)
	cam.ID, cam.Name = a.NodeID, in.Name
	err := h.cameras.put(cam)
	h.mu.Unlock()
	if err != nil {
		serverError(w, "lưu camera", err)
		return
	}
	code := http.StatusAccepted
	if cam.Approved {
		code = http.StatusOK
	}
	writeJSON(w, code, cam)
}

func (h *Hub) handleCameras(w http.ResponseWriter, r *http.Request, a access) {
	var paths map[string]string
	if p, ok := h.who.(pathReporter); ok {
		paths, _ = p.Paths(r.Context()) // không hỏi được thì để trống, danh sách vẫn phải hiện
	}
	h.mu.Lock()
	list := h.cameras.list()
	for i := range list {
		if s := h.sessions[list[i].ID]; s != nil {
			list[i].Live = s.live()
			list[i].State = s.phoneState()
			list[i].Path = paths[list[i].ID]
		}
		motion := list[i].motion()
		list[i].Motion = &motion
		if list[i].ID == LocalCameraID {
			list[i].Health = h.condition.phone
		}
	}
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, list)
}

func (h *Hub) handleApprove(w http.ResponseWriter, r *http.Request, a access) {
	id := r.PathValue("id")
	if id == a.NodeID {
		http.Error(w, "không thể duyệt chính máy đang cầm: máy này sẽ mất quyền xem", http.StatusConflict)
		return
	}
	h.mu.Lock()
	cam, ok := h.cameras.get(id)
	var err error
	if ok {
		cam.Approved = true
		err = h.cameras.put(cam)
	}
	h.mu.Unlock()
	switch {
	case !ok:
		http.Error(w, "không có camera này", http.StatusNotFound)
	case err != nil:
		serverError(w, "duyệt camera", err)
	default:
		writeJSON(w, http.StatusOK, cam)
	}
}

func (h *Hub) handleRemove(w http.ResponseWriter, r *http.Request, a access) {
	id := r.PathValue("id")
	if id == LocalCameraID {
		http.Error(w, "camera này nằm ngay trong máy Host, muốn bỏ thì tắt app Host", http.StatusConflict)
		return
	}
	h.mu.Lock()
	_, ok := h.cameras.get(id)
	var err error
	var live *session
	if ok {
		if err = h.cameras.remove(id); err == nil {
			live = h.sessions[id]
			delete(h.sessions, id)
		}
	}
	h.mu.Unlock()
	if live != nil {
		live.close()
	}
	switch {
	case !ok:
		http.Error(w, "không có camera này", http.StatusNotFound)
	case err != nil:
		serverError(w, "gỡ camera", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// serverError ghi chi tiết vào nhật ký của trạm, không trả đường dẫn tệp ra ngoài.
func serverError(w http.ResponseWriter, what string, err error) {
	log.Printf("%s: %v", what, err)
	http.Error(w, "trạm gặp lỗi khi "+what, http.StatusInternalServerError)
}

// readBody đọc nội dung có giới hạn và tự trả lỗi cho người gọi khi không đọc được.
func readBody(w http.ResponseWriter, r *http.Request, max int64) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	if err == nil {
		return b, true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		http.Error(w, "nội dung quá lớn", http.StatusRequestEntityTooLarge)
	} else {
		http.Error(w, "không đọc được nội dung", http.StatusBadRequest)
	}
	return nil, false
}
