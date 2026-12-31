package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"tailscale.com/ipn/store/mem"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

type nut struct {
	*tsnet.Server
	ip    netip.Addr
	login string
}

func moNut(t *testing.T, control, ten string) nut {
	t.Helper()
	s := &tsnet.Server{Dir: t.TempDir(), ControlURL: control, Hostname: ten, Store: new(mem.Store), Ephemeral: true, Logf: logger.Discard, UserLogf: logger.Discard}
	t.Cleanup(func() { s.Close() })
	ctx, xong := context.WithTimeout(context.Background(), 40*time.Second)
	defer xong()
	st, err := s.Up(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return nut{s, st.TailscaleIPs[0], st.User[st.Self.UserID].LoginName}
}

// rtcQua buộc hình ảnh đi trong Tailscale: chỉ có một cổng UDP, nằm trên địa chỉ của nút.
func (n nut) rtcQua(t *testing.T) *webrtc.API {
	t.Helper()
	conn, err := n.ListenPacket("udp", netip.AddrPortFrom(n.ip, 9000).String())
	if err != nil {
		t.Fatal(err)
	}
	se := webrtc.SettingEngine{}
	se.SetICEUDPMux(webrtc.NewICEUDPMux(nil, conn))
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	return webrtc.NewAPI(webrtc.WithSettingEngine(se), webrtc.WithMediaEngine(me))
}

func (n nut) goi(t *testing.T, method, url, body string, muon int) string {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	resp, err := n.HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != muon {
		t.Fatalf("%s %s: trả %d, muốn %d (%s)", method, url, resp.StatusCode, muon, strings.TrimSpace(string(b)))
	}
	return string(b)
}

func (n nut) bat(t *testing.T, pc *webrtc.PeerConnection, url string) {
	t.Helper()
	o, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	g := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(o); err != nil {
		t.Fatal(err)
	}
	<-g
	ans := n.goi(t, "POST", url, pc.LocalDescription().SDP, http.StatusCreated)
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ans}); err != nil {
		t.Fatal(err)
	}
}

func cho(t *testing.T, viec string, toiDa time.Duration, dat func() bool) {
	t.Helper()
	for han := time.Now().Add(toiDa); time.Now().Before(han); time.Sleep(20 * time.Millisecond) {
		if dat() {
			return
		}
	}
	t.Fatalf("quá %s mà chưa thấy: %s", toiDa, viec)
}

// Ba nút Tailscale thật (máy điều phối giả chạy tại chỗ): trạm, điện thoại cũ, máy người xem.
func TestHinhDiTuDienThoaiCuToiNguoiXemQuaTailscale(t *testing.T) {
	ctl := &testcontrol.Server{DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"), Logf: logger.Discard, AllNodesSameUser: true}
	ctl.HTTPTestServer = httptest.NewUnstartedServer(ctl)
	ctl.HTTPTestServer.Start()
	t.Cleanup(ctl.HTTPTestServer.Close)
	control := ctl.HTTPTestServer.URL
	tram, dienThoai, nguoiXem := moNut(t, control, "tram"), moNut(t, control, "dien-thoai-cu"), moNut(t, control, "may-xem")

	lc, err := tram.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Owners, cfg.DataDir = []string{tram.login}, t.TempDir()
	h, err := New(cfg, Tailscale{Client: lc}, tram.rtcQua(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	ln, err := tram.Listen("tcp", ":80")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(ln, h.Handler())
	goc := "http://" + tram.ip.String()

	var cam Camera
	if err := json.Unmarshal([]byte(dienThoai.goi(t, "POST", goc+"/api/cameras/register", `{"name":"Sân"}`, http.StatusAccepted)), &cam); err != nil {
		t.Fatal(err)
	}
	nguoiXem.goi(t, "POST", goc+"/api/cameras/"+cam.ID+"/approve", "", http.StatusOK)

	phat, err := dienThoai.rtcQua(t).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer phat.Close()
	track, _ := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "cam")
	sender, err := phat.AddTrack(track)
	if err != nil {
		t.Fatal(err)
	}
	var xinKhungDay atomic.Int64
	go func() {
		for {
			ps, _, err := sender.ReadRTCP()
			if err != nil {
				return
			}
			for _, p := range ps {
				if _, ok := p.(*rtcp.PictureLossIndication); ok {
					xinKhungDay.Add(1)
				}
			}
		}
	}()
	dienThoai.bat(t, phat, goc+"/api/publish")

	const co = 10000
	khung := append([]byte{0, 0, 0, 1, 0x65}, []byte(strings.Repeat("\xAA", co))...)
	dung := make(chan struct{})
	defer close(dung)
	go func() {
		tick := time.NewTicker(40 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-dung:
				return
			case <-tick.C:
				track.WriteSample(media.Sample{Data: khung, Duration: 40 * time.Millisecond})
			}
		}
	}()
	dangPhat := func() bool {
		var ds []Camera
		json.Unmarshal([]byte(nguoiXem.goi(t, "GET", goc+"/api/cameras", "", http.StatusOK)), &ds)
		return len(ds) == 1 && ds[0].Live
	}
	cho(t, "camera báo đang phát", 10*time.Second, dangPhat)

	xem, err := nguoiXem.rtcQua(t).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer xem.Close()
	if _, err := xem.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	var nhan atomic.Int64
	var hetHinh atomic.Bool
	xem.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			p, _, err := tr.ReadRTP()
			if err != nil {
				hetHinh.Store(true)
				return
			}
			nhan.Add(int64(len(p.Payload)))
		}
	})
	truoc := xinKhungDay.Load()
	nguoiXem.bat(t, xem, goc+"/api/cameras/"+cam.ID+"/watch")

	// Vào xem giữa chừng phải có khung đầy đủ ngay, nếu không màn hình đen tới khung kế tiếp.
	cho(t, "trạm xin điện thoại gửi khung đầy đủ cho người mới vào", 3*time.Second, func() bool { return xinKhungDay.Load() > truoc })
	cho(t, "người xem nhận 3 giây hình", 10*time.Second, func() bool { return nhan.Load() > 75*co })

	nguoiXem.goi(t, "DELETE", goc+"/api/cameras/"+cam.ID, "", http.StatusNoContent)
	cho(t, "gỡ camera thì hình tắt ngay ở máy xem", 5*time.Second, hetHinh.Load)
	dienThoai.goi(t, "POST", goc+"/api/publish", "khong-phai-sdp", http.StatusForbidden)
}
