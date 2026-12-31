package hub

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// xemTaiCho mở hình như trang xem và trả hàm đếm số gói đã nhận.
func xemTaiCho(t *testing.T, h http.Handler, tu string) (soGoi func() int64) {
	t.Helper()
	pc, err := rtcTaiCho().NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	var n atomic.Int64
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			if _, _, err := tr.ReadRTP(); err != nil {
				return
			}
			n.Add(1)
		}
	})
	o, _ := pc.CreateOffer(nil)
	g := webrtc.GatheringCompletePromise(pc)
	pc.SetLocalDescription(o)
	<-g
	w := goi(h, tu, "POST", "/api/cameras/"+LocalCameraID+"/watch", pc.LocalDescription().SDP)
	muonMa(t, w, http.StatusCreated, tu+" mở hình")
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: w.Body.String()}); err != nil {
		t.Fatal(err)
	}
	cho(t, tu+" thấy hình", 5*time.Second, func() bool { return n.Load() > 0 })
	return n.Load
}

// Hình là một kết nối mở sẵn: chặn yêu cầu mới thôi thì người vừa bị xoá vẫn xem tiếp.
func TestXoaKhachDangXemThiHinhTatNgay(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	var xin atomic.Bool
	c, err := tram.OpenLocalCamera("Sân", 0, LocalDriver{Keyframe: func() { xin.Store(true) }, Control: func(string, any) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	quayTaiCho(t, c, &xin)
	cho(t, "camera báo đang phát", 3*time.Second, func() bool { return motCamera(t, h, chu, LocalCameraID).Live })
	ma, _ := layMa(t, h)
	if got := dungMa(h, nguoiLa, ma); got != 200 {
		t.Fatalf("dùng mã: trả %d", got)
	}
	khach, nha := xemTaiCho(t, h, nguoiLa), xemTaiCho(t, h, nguoiNha)

	muonMa(t, goi(h, chu, "DELETE", "/api/guests/la@example.com", ""), 204, "xoá khách đang xem")
	time.Sleep(300 * time.Millisecond) // những gói đã rời trạm trước khi cắt
	k, n := khach(), nha()
	cho(t, "người nhà vẫn nhận hình", 3*time.Second, func() bool { return nha() > n+10 })
	if khach() != k {
		t.Fatalf("khách đã xoá vẫn nhận thêm %d gói hình", khach()-k)
	}
	muonMa(t, goi(h, chu, "DELETE", "/api/guests/la@example.com", ""), 404, "xoá lần hai")
}

func TestNhieuNguoiDungCungMaMotLucThiChiMotNguoiVao(t *testing.T) {
	cfg := cauHinh(t)
	cfg.Viewers = nil
	h := dungTram(t, cfg)
	ma, _ := layMa(t, h)
	var vao atomic.Int64
	var wg sync.WaitGroup
	for _, tu := range []string{nguoiLa, nguoiNha} {
		wg.Go(func() {
			if dungMa(h, tu, ma) == 200 {
				vao.Add(1)
			}
		})
	}
	wg.Wait()
	if vao.Load() != 1 {
		t.Fatalf("%d người vào được bằng một mã", vao.Load())
	}
}

func TestNguoiDaXemDuocMoLoiMoiThiKhongTieuMatMa(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	ma, _ := layMa(t, h)
	for _, tu := range []string{chu, nguoiNha} {
		if got := dungMa(h, tu, ma); got != 200 {
			t.Fatalf("%s: trả %d", tu, got)
		}
	}
	if got := dungMa(h, nguoiLa, ma); got != 200 {
		t.Fatalf("mã phải còn dùng được cho khách: trả %d", got)
	}
}

func TestMayDaLamCameraKhongDungDuocMaMoi(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	ma, _ := layMa(t, h)
	if got := dungMa(h, mayCu, ma); got != 403 {
		t.Fatalf("máy camera dùng mã: trả %d", got)
	}
}

// Người chưa được mời chỉ thấy trang nhận lời mời, không thấy gì khác của trạm.
func TestTrangNhanLoiMoi(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	w := goi(h, nguoiLa, "GET", "/moi", "")
	muonMa(t, w, 200, "mở lời mời")
	if !strings.Contains(w.Body.String(), "/moi/moi.js") {
		t.Fatal("sai trang")
	}
	for _, f := range []string{"moi.js", "chung.js", "style.css", "icon.svg"} {
		muonMa(t, goi(h, nguoiLa, "GET", "/moi/"+f, ""), 200, f)
	}
	for _, f := range []string{"xem.js", "xem.html", "camera.js", "ma-qr.js", "..%2fhub.go"} {
		muonMa(t, goi(h, nguoiLa, "GET", "/moi/"+f, ""), 404, f)
	}
	for _, tu := range []string{khongRoAi, mayTagLa} {
		muonMa(t, goi(h, tu, "GET", "/moi", ""), 403, tu+" mở lời mời")
	}
}
