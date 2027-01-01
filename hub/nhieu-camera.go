package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
)

// RemoteState là tình trạng một camera ở máy khác, để màn nhiều camera vẽ đúng ô của nó.
type RemoteState string

const (
	RemoteConnecting RemoteState = "connecting"
	RemoteLive       RemoteState = "live"
	RemotePaused     RemoteState = "paused"     // chủ đang tạm dừng quay ở máy đó
	RemoteNoPicture  RemoteState = "no_picture" // máy đó còn sống nhưng không gửi hình
	RemoteLost       RemoteState = "lost"       // không liên lạc được
	RemoteRefused    RemoteState = "refused"    // máy đó không cho xem
)

const (
	remotePoll     = 2 * time.Second // nhịp hỏi thăm, cũng là nhịp nối lại
	remoteTimeout  = 5 * time.Second
	remoteSilence  = 150 * time.Second      // đường báo có nhịp 2 phút; quá mức này mà im thì đường đã chết
	remoteLate     = 400 * time.Millisecond // chờ gói tới trễ chừng này rồi mới coi là mất
	maxRemoteReply = 1 << 20
)

type RemoteInfo struct {
	Name     string
	Rotation int // độ, xoay theo chiều kim đồng hồ cho hình đứng thẳng
}

// RemoteOut là chỗ nhận của app. Các hàm được gọi từ luồng của trạm, phải trả về ngay và không được gọi Close.
type RemoteOut struct {
	Info  func(RemoteInfo)
	State func(RemoteState)
	// Picture nhận trọn một khung H.264 dạng Annex B; khung đầy đủ luôn kèm SPS, PPS ở trước.
	Picture func(annexB []byte, at time.Duration)
	Motion  func()
}

// reach là kết quả lần hỏi thăm gần nhất.
type reach int

const (
	reachUnknown reach = iota
	reachOK
	reachRefused
	reachLost
)

// Remote là một camera ở máy khác đang được hiện trên máy này. Trạm này không ghi lại và không phát lại nó.
type Remote struct {
	h      *Hub
	url    string
	out    RemoteOut
	client http.Client
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// tell được giữ suốt lúc gọi app: Close lấy được nó nghĩa là không còn ai đang gọi.
	tell   sync.Mutex
	closed bool
	info   RemoteInfo
	known  bool // đã báo info
	state  RemoteState

	mu        sync.Mutex
	reach     reach
	camera    Camera
	lastFrame time.Time
	pc        *webrtc.PeerConnection
	ssrc      uint32
	opened    time.Time // lúc mở pc
	cutAlerts context.CancelFunc
}

// remoteClient gọi sang app Host ở máy khác. Máy kia không được đẩy yêu cầu của máy này sang nơi khác.
func (h *Hub) remoteClient() http.Client {
	var c http.Client
	if h.cfg.Client != nil {
		c = *h.cfg.Client
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// OpenRemote xem camera nằm trong app Host ở địa chỉ url, và tự nối lại cho tới khi Close.
func (h *Hub) OpenRemote(url string, out RemoteOut) *Remote {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Remote{h: h, url: url, out: out, cancel: cancel, client: h.remoteClient()}
	h.mu.Lock()
	open := h.remotes != nil
	if open {
		h.remotes[r] = struct{}{}
	}
	h.mu.Unlock()
	if !open { // trạm vừa tắt
		r.closed = true
		cancel()
		return r
	}
	r.show()
	r.wg.Go(func() { r.visit(ctx) })
	r.wg.Go(func() { r.listen(ctx) })
	r.wg.Go(func() { // hình ngừng tới thì không có việc gì xảy ra để nhắc, nên phải tự nhìn đồng hồ
		for wait(ctx, 500*time.Millisecond) {
			r.show()
		}
	})
	return r
}

// Close trả về rồi thì không hàm nào của RemoteOut được gọi nữa.
func (r *Remote) Close() {
	r.tell.Lock()
	r.closed = true
	r.tell.Unlock()
	r.h.mu.Lock()
	delete(r.h.remotes, r)
	r.h.mu.Unlock()
	r.cancel()
	r.wg.Wait()
	r.hangUp(nil)
}

func (h *Hub) closeRemotes() {
	h.mu.Lock()
	all := h.remotes
	h.remotes = nil
	h.mu.Unlock()
	for r := range all {
		r.Close()
	}
}

// RequestKeyframe xin máy kia một khung đầy đủ, khi bộ mở nén của máy này phải làm lại từ đầu.
func (r *Remote) RequestKeyframe() {
	r.mu.Lock()
	pc, ssrc := r.pc, r.ssrc
	r.mu.Unlock()
	if pc != nil && ssrc != 0 {
		_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}})
	}
}

// wait trả false khi ctx đã bị huỷ.
func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// ---- kể lại cho app ----

func (r *Remote) call(f func()) {
	r.tell.Lock()
	defer r.tell.Unlock()
	if !r.closed {
		f()
	}
}

func (r *Remote) current() RemoteState {
	r.mu.Lock()
	defer r.mu.Unlock()
	fresh := time.Since(r.lastFrame) < liveWindow
	switch {
	case r.reach == reachRefused:
		return RemoteRefused
	case r.reach == reachOK && r.camera.State != nil && !r.camera.State.Capturing:
		return RemotePaused
	case fresh: // hỏi thăm lỡ một nhịp mà hình vẫn tới thì chưa phải là mất
		return RemoteLive
	case r.reach == reachLost:
		return RemoteLost
	case r.reach == reachOK && !r.camera.Live:
		return RemoteNoPicture
	}
	return RemoteConnecting
}

// show báo tình trạng nếu nó vừa đổi. Tính ngay trong lúc giữ tell, để hai luồng không báo ngược thứ tự.
func (r *Remote) show() {
	r.call(func() {
		if s := r.current(); s != r.state {
			r.state = s
			r.out.State(s)
		}
	})
}

// ---- hỏi thăm và nối hình ----

func (r *Remote) ask(ctx context.Context, method, path, body string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	q, err := http.NewRequestWithContext(ctx, method, r.url+path, strings.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	resp, err := r.client.Do(q)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteReply))
	return b, resp.StatusCode, err
}

func (r *Remote) visit(ctx context.Context) {
	for {
		now, cam := r.look(ctx)
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.reach = now
		if now == reachOK {
			r.camera = cam
		}
		live := time.Since(r.lastFrame) < liveWindow
		pc := r.pc
		stuck := pc != nil && !live && time.Since(r.opened) > remoteTimeout
		cut := r.cutAlerts
		r.mu.Unlock()

		if now == reachRefused || now == reachLost && !live {
			r.hangUp(pc)
			if cut != nil { // đường báo cũ có thể đã chết mà không ai hay
				cut()
			}
		}
		if now == reachOK {
			info := RemoteInfo{cam.Name, cam.Rotation}
			r.call(func() {
				if !r.known || r.info != info {
					r.known, r.info = true, info
					r.out.Info(info)
				}
			})
			if cam.Live && (pc == nil || stuck) {
				r.hangUp(pc)
				r.connect(ctx)
			}
		}
		r.show()
		if !wait(ctx, remotePoll) {
			return
		}
	}
}

func (r *Remote) look(ctx context.Context) (reach, Camera) {
	b, code, err := r.ask(ctx, "GET", "/api/cameras", "")
	if err == nil && code == http.StatusForbidden {
		return reachRefused, Camera{}
	}
	var all []Camera
	if err != nil || code != http.StatusOK || json.Unmarshal(b, &all) != nil {
		return reachLost, Camera{}
	}
	i := slices.IndexFunc(all, func(c Camera) bool { return c.ID == LocalCameraID })
	if i < 0 || !validRotation(all[i].Rotation) {
		return reachLost, Camera{} // không phải app Host
	}
	return reachOK, all[i]
}

// hangUp đóng đường hình đang mở; only khác nil thì chỉ đóng khi đúng là đường đó.
func (r *Remote) hangUp(only *webrtc.PeerConnection) {
	r.mu.Lock()
	pc := r.pc
	if pc == nil || only != nil && only != pc {
		r.mu.Unlock()
		return
	}
	r.pc, r.ssrc = nil, 0
	r.mu.Unlock()
	pc.Close()
}

func (r *Remote) connect(ctx context.Context) {
	pc, err := r.h.rtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		log.Printf("mở kết nối xem máy khác: %v", err)
		return
	}
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		r.mu.Lock()
		mine := r.pc == pc
		if mine {
			r.ssrc = uint32(t.SSRC())
		}
		r.mu.Unlock()
		if mine && t.Kind() == webrtc.RTPCodecTypeVideo {
			r.receive(t)
			r.hangUp(pc) // máy kia vừa cắt: lần hỏi thăm tới sẽ nối lại ngay
		}
	})
	r.mu.Lock()
	r.pc, r.ssrc, r.opened = pc, 0, time.Now()
	r.mu.Unlock()
	if err := r.offer(ctx, pc); err != nil {
		if ctx.Err() == nil {
			log.Printf("xem camera ở máy khác: %v", err)
		}
		r.hangUp(pc)
	}
}

func (r *Remote) offer(ctx context.Context, pc *webrtc.PeerConnection) error {
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		return err
	}
	o, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(o); err != nil {
		return err
	}
	select {
	case <-gathered:
	case <-ctx.Done():
		return ctx.Err()
	}
	b, code, err := r.ask(ctx, "POST", "/api/cameras/"+LocalCameraID+"/watch", pc.LocalDescription().SDP)
	if err != nil {
		return err
	}
	if code != http.StatusCreated {
		return fmt.Errorf("máy kia trả %d", code)
	}
	return pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: string(b)})
}

// receive ghép gói thành khung. Mất gói thì bỏ mọi khung cho tới khung đầy đủ kế tiếp, vì chúng dựa vào phần đã mất.
func (r *Remote) receive(t *webrtc.TrackRemote) {
	b := samplebuilder.New(reorderWindow, &codecs.H264Packet{}, clockRate, samplebuilder.WithMaxTimeDelay(remoteLate))
	broken, padding := true, 0
	var at time.Duration // tự cộng dồn, vì đồng hồ 32 bit trong gói quay vòng sau 13 giờ
	var last uint32
	first := true
	for {
		p, _, err := t.ReadRTP()
		if err != nil {
			return
		}
		if len(p.Payload) == 0 {
			padding++
		}
		b.Push(p)
		for s := b.Pop(); s != nil; s = b.Pop() {
			lost := int(s.PrevDroppedPackets)
			if lost > padding {
				broken = true
			}
			padding = max(0, padding-lost)
			if !first {
				at += time.Duration(s.PacketTimestamp-last) * time.Second / clockRate
			}
			first, last = false, s.PacketTimestamp
			if broken && !openable(s.Data) {
				r.RequestKeyframe()
				continue
			}
			broken = false
			r.mu.Lock()
			r.lastFrame = time.Now()
			r.mu.Unlock()
			r.show()
			r.call(func() { r.out.Picture(s.Data, at) })
		}
	}
}

// openable: khung này tự nó mở nén được, tức là khung đầy đủ có đủ khai báo.
func openable(annexB []byte) bool {
	var have [32]bool
	eachNAL(annexB, func(nal []byte) { have[nal[0]&31] = true })
	return have[5] && have[7] && have[8]
}

// ---- báo chuyển động ----

func (r *Remote) listen(ctx context.Context) {
	for {
		r.alerts(ctx)
		if !wait(ctx, remotePoll) {
			return
		}
	}
}

// alerts nghe đường báo cho tới khi nó đứt. Không đưa mốc cũ, nên máy kia không kể lại chuyện đã qua:
// phóng lớn một ô vì chuyện xảy ra lúc mất mạng thì chỉ thấy cảnh trống.
func (r *Remote) alerts(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	r.cutAlerts = cancel
	r.mu.Unlock()
	silence := time.AfterFunc(remoteSilence, cancel)
	defer silence.Stop()
	q, err := http.NewRequestWithContext(ctx, "GET", r.url+"/api/alerts", nil)
	if err != nil {
		return
	}
	resp, err := r.client.Do(q)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	lines := bufio.NewScanner(resp.Body)
	marked, data := false, []byte(nil)
	for lines.Scan() {
		silence.Reset(remoteSilence)
		line := lines.Bytes()
		switch {
		case bytes.HasPrefix(line, []byte("id:")):
			marked = true
		case bytes.HasPrefix(line, []byte("data:")):
			data = bytes.Clone(line[5:])
		case len(line) == 0:
			var e Event // khối không có id là tình trạng máy, không phải chuyển động
			if marked && data != nil && json.Unmarshal(data, &e) == nil && e.CameraID == LocalCameraID {
				r.call(r.out.Motion)
			}
			marked, data = false, nil
		}
	}
}
