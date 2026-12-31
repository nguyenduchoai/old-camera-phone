package hub

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

const (
	gatherTimeout = 10 * time.Second
	liveWindow    = 5 * time.Second        // quá lâu không có gói hình thì coi như đã tắt
	keyframeGap   = 500 * time.Millisecond // khung đầy đủ rất nặng, không xin dồn dập
)

// NewRTC dựng WebRTC chỉ đi qua conn, là cổng UDP nằm trong Tailscale.
// Chỉ nhận H.264 vì ghi hình và iPhone đều cần; máy không có H.264 sẽ bị từ chối rõ ràng.
func NewRTC(conn net.PacketConn) (*webrtc.API, error) {
	me := &webrtc.MediaEngine{}
	feedback := []webrtc.RTCPFeedback{{Type: "goog-remb"}, {Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"}}
	for i, profile := range []string{"42e01f", "42001f", "4d001f", "64001f"} {
		err := me.RegisterCodec(webrtc.RTPCodecParameters{
			PayloadType: webrtc.PayloadType(102 + i),
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType: webrtc.MimeTypeH264, ClockRate: 90000, RTCPFeedback: feedback,
				SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=" + profile,
			},
		}, webrtc.RTPCodecTypeVideo)
		if err != nil {
			return nil, err
		}
	}
	se := webrtc.SettingEngine{}
	se.SetICEUDPMux(webrtc.NewICEUDPMux(nil, conn))
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	return webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(se)), nil
}

// session là một lần phát của một camera cùng những người đang xem nó.
type session struct {
	pc         *webrtc.PeerConnection // nil với camera nằm ngay trong máy chạy trạm
	lastPacket atomic.Int64
	rotation   atomic.Int64  // độ; chỉ camera trong app Host mới khác 0
	wantKey    chan struct{} // sức chứa 1: nhiều yêu cầu dồn lại thành một, không mất yêu cầu cuối
	done       chan struct{}
	motion     phoneMotion

	mu      sync.Mutex
	control controlLink
	closed  bool
	track   *webrtc.TrackLocalStaticRTP
	viewers map[*webrtc.PeerConnection]string // tài khoản đang xem, để cắt đúng người khi thu quyền
}

func newSession(pc *webrtc.PeerConnection) *session {
	return &session{
		pc: pc, wantKey: make(chan struct{}, 1), done: make(chan struct{}),
		motion:  newPhoneMotion(),
		viewers: map[*webrtc.PeerConnection]string{},
		control: controlLink{ready: make(chan struct{}), waiting: map[string]chan reply{}},
	}
}

func (s *session) live() bool {
	return time.Since(time.UnixMilli(s.lastPacket.Load())) < liveWindow
}

// connected: camera đã nối xong, từ đây trở đi phải có hình.
func (s *session) connected() bool {
	return s.pc == nil || s.pc.ConnectionState() == webrtc.PeerConnectionStateConnected
}

func (s *session) requestKeyframe() {
	select {
	case s.wantKey <- struct{}{}:
	default:
	}
}

func (s *session) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	viewers := s.viewers
	s.viewers = nil
	s.mu.Unlock()
	close(s.done)
	for v := range viewers {
		v.Close()
	}
	if s.pc != nil {
		s.pc.Close()
	}
}

func (s *session) addViewer(v *webrtc.PeerConnection, login string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.viewers[v] = login
	return true
}

func (s *session) dropViewer(v *webrtc.PeerConnection) {
	s.mu.Lock()
	delete(s.viewers, v)
	s.mu.Unlock()
	v.Close()
}

func (s *session) dropLogin(login string) {
	var gone []*webrtc.PeerConnection
	s.mu.Lock()
	for v, l := range s.viewers {
		if l == login {
			gone = append(gone, v)
		}
	}
	s.mu.Unlock()
	for _, v := range gone {
		s.dropViewer(v)
	}
}

// relay chép gói hình của camera sang mọi người xem, không giải mã.
func (h *Hub) relay(camera string, s *session, remote *webrtc.TrackRemote) {
	if !strings.EqualFold(remote.Codec().MimeType, webrtc.MimeTypeH264) {
		log.Printf("camera gửi %s, trạm chỉ nhận H.264", remote.Codec().MimeType)
		s.close()
		return
	}
	f := h.openFeed(camera, s, remote.Codec().RTPCodecCapability)
	if f == nil {
		return
	}
	defer f.close()
	ssrc := uint32(remote.SSRC())
	go s.sendKeyframeRequests(func() error {
		return s.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}})
	})
	for {
		p, _, err := remote.ReadRTP()
		if err != nil {
			return
		}
		f.write(p)
	}
}

// feed đưa gói hình của một camera tới người xem và tới tệp ghi.
type feed struct {
	s       *session
	track   *webrtc.TrackLocalStaticRTP
	packets chan *rtp.Packet
}

// openFeed trả nil khi phiên đã đóng hoặc đã có luồng hình.
func (h *Hub) openFeed(camera string, s *session, codec webrtc.RTPCodecCapability) *feed {
	track, err := webrtc.NewTrackLocalStaticRTP(codec, "video", "camera")
	if err != nil {
		log.Printf("dựng luồng phát lại: %v", err)
		s.close()
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.track != nil || s.closed {
		return nil
	}
	s.track = track
	f := &feed{s: s, track: track, packets: make(chan *rtp.Packet, recordQueue)}
	rec := &recorder{store: h.recordings, camera: camera, length: h.cfg.SegmentLength, wantKey: s.requestKeyframe, turn: func() int { return int(s.rotation.Load()) }}
	h.background.Go(func() { rec.run(f.packets) }) // trong s.mu: trạm đang tắt thì đã thấy s.closed ở trên
	return f
}

// write và close phải được gọi từ cùng một goroutine.
func (f *feed) write(p *rtp.Packet) {
	f.s.lastPacket.Store(time.Now().UnixMilli())
	// Số hiệu phần mở rộng là thoả thuận riêng giữa camera và trạm, người xem đánh số khác.
	p.Extension, p.Extensions = false, nil
	select {
	case f.packets <- p:
	default: // ổ đĩa quá chậm: bỏ gói, hình trực tiếp không phải chờ
	}
	// Lỗi ở đây là của riêng một người xem vừa rời đi, không được làm dừng camera.
	_ = f.track.WriteRTP(p)
}

func (f *feed) close() { close(f.packets) }

func (s *session) sendKeyframeRequests(ask func() error) {
	for {
		select {
		case <-s.done:
			return
		case <-s.wantKey:
		}
		if ask() != nil {
			return
		}
		select {
		case <-s.done:
			return
		case <-time.After(keyframeGap):
		}
	}
}

func (h *Hub) handlePublish(w http.ResponseWriter, r *http.Request, a access) {
	sdp, ok := readBody(w, r, maxSDPBytes)
	if !ok {
		return
	}
	pc, err := h.rtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		serverError(w, "mở kết nối hình", err)
		return
	}
	s := newSession(pc)
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if t.Kind() == webrtc.RTPCodecTypeVideo {
			h.relay(a.NodeID, s, t)
		}
	})
	pc.OnDataChannel(s.attachControl)
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		if st == webrtc.PeerConnectionStateFailed || st == webrtc.PeerConnectionStateClosed {
			go h.endSession(a.NodeID, s)
		}
	})
	answer, err := accept(r.Context(), pc, sdp, nil)
	if err != nil {
		s.close()
		sdpError(w, err)
		return
	}

	h.mu.Lock()
	// Chủ có thể vừa gỡ camera này trong lúc hai bên bắt tay.
	cam, _ := h.cameras.get(a.NodeID)
	old := h.sessions[a.NodeID]
	if cam.Approved {
		h.sessions[a.NodeID] = s
	}
	h.mu.Unlock()
	if !cam.Approved {
		s.close()
		http.Error(w, "camera đã bị gỡ", http.StatusForbidden)
		return
	}
	if old != nil {
		old.close()
	}
	go h.greetMotion(a.NodeID, s)
	writeSDP(w, answer)
}

func (h *Hub) endSession(id string, s *session) {
	h.mu.Lock()
	if h.sessions[id] == s {
		delete(h.sessions, id)
	}
	h.mu.Unlock()
	s.close()
}

func (h *Hub) handleWatch(w http.ResponseWriter, r *http.Request, a access) {
	id := r.PathValue("id")
	h.mu.Lock()
	_, known := h.cameras.get(id)
	s := h.sessions[id]
	h.mu.Unlock()
	if !known {
		http.Error(w, "không có camera này", http.StatusNotFound)
		return
	}
	var track *webrtc.TrackLocalStaticRTP
	if s != nil {
		s.mu.Lock()
		track = s.track
		s.mu.Unlock()
	}
	if track == nil {
		http.Error(w, "camera chưa phát hình", http.StatusConflict)
		return
	}
	sdp, ok := readBody(w, r, maxSDPBytes)
	if !ok {
		return
	}
	s.dropStale(strings.ToLower(a.Login), string(sdp))
	pc, err := h.rtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		serverError(w, "mở kết nối hình", err)
		return
	}
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateConnected:
			s.requestKeyframe()
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			go s.dropViewer(pc)
		}
	})
	if !s.addViewer(pc, strings.ToLower(a.Login)) {
		pc.Close()
		http.Error(w, "camera vừa tắt", http.StatusConflict)
		return
	}
	// Chủ có thể vừa xoá khách này sau khi yêu cầu đã qua cửa quyền.
	if !h.accessOf(a.Identity).view {
		s.dropViewer(pc)
		http.Error(w, "thiết bị này không có quyền", http.StatusForbidden)
		return
	}
	answer, err := accept(r.Context(), pc, sdp, func() error {
		sender, err := pc.AddTrack(track)
		if err == nil {
			go forwardKeyframeRequests(sender, s)
		}
		return err
	})
	if err != nil {
		s.dropViewer(pc)
		sdpError(w, err)
		return
	}
	writeSDP(w, answer)
}

// dropStale bỏ phiên cũ của chính máy xem đang xin xem lại. App Host xem máy khác luôn đi từ một cổng cố định; nó mất mạng
// hay bị tắt ngang thì không kịp báo, và gói của phiên mới sẽ bị giao nhầm cho phiên cũ tới khi phiên đó hết hạn, 30 giây.
func (s *session) dropStale(login, offer string) {
	from := udpAddresses(offer)
	var mine []*webrtc.PeerConnection
	s.mu.Lock()
	for pc, who := range s.viewers {
		if who == login {
			mine = append(mine, pc)
		}
	}
	s.mu.Unlock()
	for _, pc := range mine {
		d := pc.RemoteDescription()
		if d != nil && slices.ContainsFunc(udpAddresses(d.SDP), func(a string) bool { return slices.Contains(from, a) }) {
			s.dropViewer(pc)
		}
	}
}

// udpAddresses chỉ lấy UDP: với TCP mọi trình duyệt đều khai cùng cổng 9, không phân biệt được hai cửa sổ trên một máy.
func udpAddresses(sdp string) (all []string) {
	for line := range strings.Lines(sdp) {
		// a=candidate:<mã> <thành phần> <giao thức> <ưu tiên> <địa chỉ> <cổng> typ ...
		f := strings.Fields(line)
		if len(f) > 5 && strings.HasPrefix(f[0], "a=candidate:") && strings.EqualFold(f[2], "udp") {
			all = append(all, f[4]+" "+f[5])
		}
	}
	return all
}

// forwardKeyframeRequests: máy xem mất gói thì xin khung đầy đủ, trạm chuyển lời tới camera.
func forwardKeyframeRequests(sender *webrtc.RTPSender, s *session) {
	for {
		packets, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		for _, p := range packets {
			switch p.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				s.requestKeyframe()
			}
		}
	}
}

type badOffer struct{ error }

// accept trả lời một đề nghị kết nối. addTracks chạy sau khi đã đọc được đề nghị.
func accept(ctx context.Context, pc *webrtc.PeerConnection, offer []byte, addTracks func() error) (string, error) {
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: string(offer)}); err != nil {
		return "", badOffer{err}
	}
	if addTracks != nil {
		if err := addTracks(); err != nil {
			return "", err
		}
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return "", badOffer{err}
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return "", badOffer{err}
	}
	ctx, cancel := context.WithTimeout(ctx, gatherTimeout)
	defer cancel()
	select {
	case <-gathered:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	sdp := pc.LocalDescription().SDP
	// Hai bên không chung kiểu nén thì câu trả lời vẫn hợp lệ nhưng không bao giờ có hình.
	if !strings.Contains(sdp, "H264/90000") {
		return "", badOffer{errors.New("không có H.264")}
	}
	return sdp, nil
}

func sdpError(w http.ResponseWriter, err error) {
	var bad badOffer
	if errors.As(err, &bad) {
		http.Error(w, "đề nghị kết nối không hợp lệ (cần video H.264)", http.StatusBadRequest)
		return
	}
	serverError(w, "bắt tay kết nối hình", err)
}

func writeSDP(w http.ResponseWriter, sdp string) {
	w.Header().Set("Content-Type", "application/sdp")
	w.WriteHeader(http.StatusCreated)
	w.Write([]byte(sdp))
}
