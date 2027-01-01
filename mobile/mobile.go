// Package mobile là phần trạm mà app Android Host gọi vào. gomobile chỉ chuyển được các kiểu
// đơn giản, nên ở đây toàn chữ, số và mảng byte.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"old-camera-phone/hub"
	"old-camera-phone/retention"
	"old-camera-phone/tram"
)

// Phone do app cài đặt. Các hàm được gọi từ luồng của Go, không phải luồng giao diện.
type Phone interface {
	Login(url string)
	Ready(url, owner string, https bool)
	Stopped(reason string) // rỗng là do app bảo dừng
	// Control làm một lệnh: lens, torch, zoom, quality, capture, motion. value ở dạng JSON.
	Control(action, value string) error
	Keyframe()
	// Helped nhận tên máy đang nhận người giúp máy này; rỗng là không có.
	Helped(name string)
}

// Screen là màn hình của chính điện thoại này, do dịch vụ Trợ năng của app cài đặt.
// Lỗi trả về được đưa nguyên văn cho người đang điều khiển, nên không được chứa chữ họ đã gõ.
type Screen interface {
	Capture() ([]byte, error) // một ảnh JPEG
	Input(action string, x, y, x2, y2 float64, ms int, key, text string) error
	Watching(login string) // rỗng là không còn ai
}

// Gallery là thư viện ảnh của điện thoại này. Save phải chép xong mới trả về; at tính bằng mili giây.
// Failed được gọi mỗi khi chưa chép được, dù hỏng ở app hay ở trạm.
// Wants trả lời chuyển động lúc at có nằm trong giờ chép không; hàm này phải trả về ngay.
type Gallery interface {
	Save(file, camera string, at int64) error
	Failed()
	Wants(at int64) bool
}

// Finder là phần nhận người của điện thoại này, cho máy khác hỏi. Score trả điểm có người từ 0 tới 1;
// không nhận được thì phải trả lỗi, đừng trả 0.
type Finder interface {
	Score(jpeg []byte) (float64, error)
}

// Tile là một ô trên màn nhiều camera, do app vẽ. state là một trong các hub.RemoteState.
// Các hàm được gọi từ luồng của Go và phải trả về ngay.
type Tile interface {
	Info(name string, rotation int)
	State(state string)
	Picture(data []byte, micros int64) // trọn một khung Annex B
	Motion()
}

type Options struct {
	Dir        string // thư mục riêng của app
	Name       string // tên hiện cho người xem
	Rotation   int
	KeepGB     int
	KeepDays   int
	ControlURL string
	// Gallery nil là chủ đang tắt việc tự chép. Phải biết ngay từ lúc khởi động: tắt nghĩa là bỏ luôn những đoạn đang chờ.
	Gallery Gallery
}

func NewOptions() *Options { return &Options{KeepGB: 50, KeepDays: 7} }

// Host là trạm đang chạy trong app.
type Host struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	cam     *hub.LocalCamera
	station *hub.Hub
	screen  *hub.ScreenDriver // app có thể bật trước khi trạm kịp chạy
	gallery *hub.GalleryDriver
	finder  func(jpeg []byte) (float64, error)
}

func Start(o *Options, p Phone) (*Host, error) {
	if o.KeepGB < 1 || o.KeepDays < 1 { // khởi động là dọn ngay, mức 0 sẽ xoá sạch hình cũ
		return nil, errors.New("mức giữ hình phải từ 1 GB và 1 ngày trở lên")
	}
	cfg := hub.DefaultConfig()
	cfg.DataDir = filepath.Join(o.Dir, "tram")
	cfg.Keep = retention.Limits{MaxBytes: int64(o.KeepGB) << 30, MaxAge: time.Duration(o.KeepDays) * 24 * time.Hour}
	// Android không có thư mục người dùng, mà Tailscale cần một chỗ ghi nhật ký của nó.
	logs := filepath.Join(cfg.DataDir, "nhat-ky")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return nil, err
	}
	os.Setenv("TS_LOGS_DIR", logs)
	os.Setenv("HOME", o.Dir)
	ctx, cancel := context.WithCancel(context.Background())
	h := &Host{cancel: cancel, done: make(chan struct{}), gallery: galleryDriver(o.Gallery)}
	name, rotation := o.Name, o.Rotation
	opts := tram.Options{
		Hub: cfg, Name: "camera", OwnerIsLogin: true, ControlURL: o.ControlURL, OnLogin: p.Login,
		OnReady: func(station *hub.Hub, at tram.Address) {
			cam, err := station.OpenLocalCamera(name, rotation, hub.LocalDriver{
				Keyframe: p.Keyframe,
				Helped:   p.Helped,
				Control: func(action string, value any) error {
					v, _ := json.Marshal(value)
					return p.Control(action, string(v))
				},
			})
			if err != nil {
				log.Printf("mở camera của máy: %v", err)
				cancel()
				return
			}
			h.mu.Lock()
			h.cam, h.station = cam, station
			station.SetScreen(h.screen)
			station.SetGallery(h.gallery)
			station.SetPersonFinder(h.finder)
			h.mu.Unlock()
			p.Ready("http://"+at.IP.String(), at.Owner, at.HTTPS)
		},
	}
	go func() {
		defer close(h.done)
		err := protect(func() error { return tram.Run(ctx, opts) })
		h.mu.Lock()
		h.cam, h.station = nil, nil
		h.mu.Unlock()
		reason := ""
		if err != nil && ctx.Err() == nil {
			reason = err.Error()
		}
		cancel()
		p.Stopped(reason)
	}()
	return h, nil
}

// protect biến lỗi hỏng nặng lúc khởi động thành lời báo, để app không tắt ngang mà không rõ vì sao.
func protect(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("trạm hỏng: %v", r)
		}
	}()
	return f()
}

func (h *Host) camera() *hub.LocalCamera {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cam
}

// Frame nhận một khung H.264 (Annex B) từ MediaCodec, giờ tính bằng phần triệu giây.
func (h *Host) Frame(data []byte, micros int64) {
	if c := h.camera(); c != nil {
		c.WriteFrame(data, time.Duration(micros)*time.Microsecond)
	}
}

func (h *Host) SetState(state string) error {
	var st hub.CameraState
	if err := json.Unmarshal([]byte(state), &st); err != nil {
		return err
	}
	if c := h.camera(); c != nil && !c.SetState(st) {
		return errors.New("tình trạng máy ảnh không hợp lệ")
	}
	return nil
}

// SetHealth báo pin và nhiệt độ của máy, ở dạng JSON của hub.PhoneHealth.
func (h *Host) SetHealth(health string) error {
	var v hub.PhoneHealth
	if err := json.Unmarshal([]byte(health), &v); err != nil {
		return err
	}
	if c := h.camera(); c != nil && !c.SetHealth(v) {
		return errors.New("pin hoặc nhiệt độ không hợp lệ")
	}
	return nil
}

func (h *Host) SetRotation(degrees int) error {
	if c := h.camera(); c != nil {
		return c.SetRotation(degrees)
	}
	return nil
}

func (h *Host) Motion(jpeg []byte) error {
	if c := h.camera(); c != nil {
		return c.Motion(jpeg)
	}
	return nil
}

// OpenScreen cho chủ xem và chạm màn hình máy này từ xa, tới khi CloseScreen.
func (h *Host) OpenScreen(s Screen) {
	h.setScreen(&hub.ScreenDriver{Capture: s.Capture, Watching: s.Watching, Input: func(v hub.ScreenInput) error {
		return s.Input(v.Action, v.X, v.Y, v.X2, v.Y2, v.MS, v.Key, v.Text)
	}})
}

func (h *Host) CloseScreen() { h.setScreen(nil) }

func (h *Host) setScreen(d *hub.ScreenDriver) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.screen = d
	if h.station != nil {
		h.station.SetScreen(d)
	}
}

func galleryDriver(g Gallery) *hub.GalleryDriver {
	if g == nil {
		return nil
	}
	return &hub.GalleryDriver{
		Save:   func(file, camera string, at time.Time) error { return g.Save(file, camera, at.UnixMilli()) },
		Failed: g.Failed,
		Wants:  func(at time.Time) bool { return g.Wants(at.UnixMilli()) },
	}
}

// OpenGallery tự chép đoạn có chuyển động vào thư viện ảnh, tới khi CloseGallery.
func (h *Host) OpenGallery(g Gallery) { h.setGallery(galleryDriver(g)) }

func (h *Host) CloseGallery() { h.setGallery(nil) }

func (h *Host) setGallery(d *hub.GalleryDriver) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gallery = d
	if h.station != nil {
		h.station.SetGallery(d)
	}
}

// OpenFinder cho các máy khác của chủ hỏi trong ảnh có người không, tới khi CloseFinder.
func (h *Host) OpenFinder(f Finder) { h.setFinder(f.Score) }

func (h *Host) CloseFinder() { h.setFinder(nil) }

func (h *Host) setFinder(f func(jpeg []byte) (float64, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.finder = f
	if h.station != nil {
		h.station.SetPersonFinder(f)
	}
}

var errNotReady = errors.New("trạm chưa vào mạng")

func (h *Host) ready() (*hub.Hub, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.station == nil {
		return nil, errNotReady
	}
	return h.station, nil
}

// Help nhận người giúp app Host ở địa chỉ url, hoặc thôi giúp. Chờ mạng, đừng gọi từ luồng giao diện.
func (h *Host) Help(url string, on bool) error {
	s, err := h.ready()
	if err != nil {
		return err
	}
	return s.Help(url, on)
}

// Helping hỏi app Host ở địa chỉ url xem máy này có đang giúp nó không.
func (h *Host) Helping(url string) (bool, error) {
	s, err := h.ready()
	if err != nil {
		return false, err
	}
	return s.Helping(url)
}

// AskHelper hỏi máy đang giúp xem trong ảnh có người không. Lỗi thì máy này phải tự nhận.
func (h *Host) AskHelper(jpeg []byte) (float64, error) {
	s, err := h.ready()
	if err != nil {
		return 0, err
	}
	return s.AskHelper(jpeg)
}

// DropHelper thôi nhờ máy khác nhận người.
func (h *Host) DropHelper() error {
	s, err := h.ready()
	if err != nil {
		return err
	}
	return s.DropHelper()
}

// Remote là một camera ở máy khác đang hiện trên máy này.
type Remote struct{ r *hub.Remote }

// Watch hiện camera của app Host ở địa chỉ url cho tới khi Close. Trả nil khi trạm chưa chạy.
func (h *Host) Watch(url string, t Tile) *Remote {
	h.mu.Lock()
	station := h.station
	h.mu.Unlock()
	if station == nil {
		return nil
	}
	return &Remote{station.OpenRemote(url, hub.RemoteOut{
		Info:    func(i hub.RemoteInfo) { t.Info(i.Name, i.Rotation) },
		State:   func(s hub.RemoteState) { t.State(string(s)) },
		Picture: func(b []byte, at time.Duration) { t.Picture(b, at.Microseconds()) },
		Motion:  t.Motion,
	})}
}

func (r *Remote) RequestKeyframe() { r.r.RequestKeyframe() }

// Close chờ mọi lần gọi vào Tile xong rồi mới trả về, nên đừng gọi từ trong Tile hay từ luồng giao diện.
func (r *Remote) Close() { r.r.Close() }

// Stop chờ trạm đóng xong tệp đang ghi.
func (h *Host) Stop() {
	h.cancel()
	<-h.done
}
