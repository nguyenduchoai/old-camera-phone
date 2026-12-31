package hub

import (
	"bytes"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// quayTaiCho gửi hình như bộ nén của Android: khai báo SPS/PPS chỉ tới một lần, trong một gói riêng.
func quayTaiCho(t *testing.T, c *LocalCamera, xin *atomic.Bool) (daGui func() [][]byte, dung func()) {
	t.Helper()
	hinh := docHinh(t, "160x120")
	m := &mayQuay{hinh: hinh}
	het, xong := make(chan struct{}), make(chan struct{})
	khaiBao, _, _ := bytes.Cut(hinh[0].goi, append([]byte{0, 0, 0, 1}, hinh[0].hinh...))
	c.WriteFrame(khaiBao, 0)
	go func() {
		defer close(xong)
		for at := time.Duration(0); ; at += nhip {
			select {
			case <-het:
				return
			case <-time.After(nhip):
			}
			if xin.Swap(false) {
				m.i = 0
			}
			k := hinh[m.i%len(hinh)]
			m.i++
			m.sua(func() { m.daGui = append(m.daGui, k.hinh) })
			c.WriteFrame(append([]byte{0, 0, 0, 1}, k.hinh...), at)
		}
	}()
	var tat atomic.Bool
	dung = func() {
		if !tat.Swap(true) {
			close(het)
			<-xong
		}
	}
	t.Cleanup(dung)
	return func() (ds [][]byte) { m.sua(func() { ds = slices.Clone(m.daGui) }); return ds }, dung
}

func TestCameraTrongMayHostDuocXemVaGhiNhuCameraThuong(t *testing.T) {
	h, _, tram := tramGhi(t, motGiay)
	var xin atomic.Bool
	c, err := tram.OpenLocalCamera("Phòng khách", 90, LocalDriver{Keyframe: func() { xin.Store(true) }, Control: func(string, any) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	daGui, dung := quayTaiCho(t, c, &xin)
	cho(t, "camera báo đang phát", 3*time.Second, func() bool { return motCamera(t, h, chu, LocalCameraID).Live })
	if cam := motCamera(t, h, chu, LocalCameraID); cam.Name != "Phòng khách" || !cam.Approved || cam.Rotation != 90 {
		t.Fatalf("camera hiện sai: %+v", cam)
	}

	pc, err := rtcTaiCho().NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	var coKhaiBao atomic.Bool
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			p, _, err := tr.ReadRTP()
			if err != nil {
				return
			}
			// 24 là gói gộp: khai báo SPS/PPS đi kèm khung đầy đủ, thiếu nó thì máy xem không giải mã được.
			if len(p.Payload) > 0 && p.Payload[0]&31 == 24 {
				coKhaiBao.Store(true)
			}
		}
	})
	o, _ := pc.CreateOffer(nil)
	g := webrtc.GatheringCompletePromise(pc)
	pc.SetLocalDescription(o)
	<-g
	w := goi(h, nguoiNha, "POST", "/api/cameras/"+LocalCameraID+"/watch", pc.LocalDescription().SDP)
	muonMa(t, w, http.StatusCreated, "người nhà xem")
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: w.Body.String()}); err != nil {
		t.Fatal(err)
	}
	cho(t, "người vào giữa chừng nhận được khai báo hình", 5*time.Second, coKhaiBao.Load)

	time.Sleep(2500 * time.Millisecond)
	dung()
	c.Close()
	ds := choGhiXong(t, h)
	if len(ds) < 2 {
		t.Fatalf("quay hơn 2 giây với đoạn 1 giây mà chỉ có %d đoạn", len(ds))
	}
	var tep []tepMP4
	for _, d := range ds {
		tep = append(tep, taiDoan(t, h, d))
	}
	(&mayQuay{daGui: daGui()}).lienMach(t, tep)
}

func TestDieuKhienCameraTrongMayHost(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	lam := make(chan string, 1)
	c, err := tram.OpenLocalCamera("Sân", 0, LocalDriver{Keyframe: func() {}, Control: func(viec string, v any) error {
		if viec == "torch" {
			return errors.New("máy không có đèn")
		}
		lam <- viec
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	muonMa(t, dieuKhien(h, chu, LocalCameraID, `{"action":"lens","value":"front"}`), http.StatusOK, "đổi ống kính")
	if v := <-lam; v != "lens" {
		t.Fatalf("app nhận lệnh %q", v)
	}
	w := dieuKhien(h, chu, LocalCameraID, `{"action":"torch","value":true}`)
	muonMa(t, w, http.StatusUnprocessableEntity, "bật đèn trên máy không có đèn")
	if !strings.Contains(w.Body.String(), "máy không có đèn") {
		t.Fatalf("không nói lý do: %s", w.Body)
	}
	muonMa(t, dieuKhien(h, nguoiNha, LocalCameraID, `{"action":"lens","value":"front"}`), http.StatusForbidden, "người chỉ xem điều khiển")
	// Gỡ camera của chính Host thì app vẫn quay mà không ai xem được, nên không cho.
	muonMa(t, goi(h, chu, "DELETE", "/api/cameras/"+LocalCameraID, ""), http.StatusConflict, "gỡ camera của Host")

	if c.SetState(CameraState{Lens: "giua"}) {
		t.Fatal("nhận tình trạng sai")
	}
	if !c.SetState(CameraState{Lens: "back", Zoom: 1, ZoomMax: 4, Quality: "medium", Capturing: true}) {
		t.Fatal("từ chối tình trạng đúng")
	}
	if st := motCamera(t, h, chu, LocalCameraID).State; st == nil || st.ZoomMax != 4 {
		t.Fatalf("người xem thấy tình trạng %+v", st)
	}
	if err := c.Motion([]byte(anh(t))); err != nil {
		t.Fatal(err)
	}
	if ev := danhSachSuKien(t, h, nguoiNha); len(ev) != 1 || ev[0].CameraID != LocalCameraID {
		t.Fatalf("sự kiện: %+v", ev)
	}
}

func TestDoiChieuDatMayThiDoanGhiMoiMangGocMoi(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	var xin atomic.Bool
	c, err := tram.OpenLocalCamera("Sân", 90, LocalDriver{Keyframe: func() { xin.Store(true) }, Control: func(string, any) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	_, dung := quayTaiCho(t, c, &xin)
	time.Sleep(1500 * time.Millisecond)
	if err := c.SetRotation(270); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1700 * time.Millisecond)
	dung()
	c.Close()
	if err := c.SetRotation(45); err == nil {
		t.Fatal("nhận góc 45 độ")
	}
	if g := motCamera(t, h, chu, LocalCameraID).Rotation; g != 270 {
		t.Fatalf("camera báo góc %d", g)
	}
	ds := choGhiXong(t, h)
	if len(ds) != 2 {
		t.Fatalf("có %d đoạn, muốn 2", len(ds))
	}
	for i, goc := range []int{90, 270} {
		w := goi(h, chu, "GET", "/api/recordings/"+ds[i].ID, "")
		if !bytes.Contains(w.Body.Bytes(), turned(goc, 160, 120)) {
			t.Fatalf("đoạn %d không mang góc %d", i, goc)
		}
	}
}

// App bị tắt giữa lúc đang quay: trạm phải đóng tệp rồi dừng, không treo chờ app.
func TestTatTramKhiCameraTrongMayHostDangQuay(t *testing.T) {
	_, _, tram := tramGhi(t, nil)
	var xin atomic.Bool
	c, err := tram.OpenLocalCamera("Sân", 0, LocalDriver{Keyframe: func() { xin.Store(true) }, Control: func(string, any) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	quayTaiCho(t, c, &xin)
	time.Sleep(1500 * time.Millisecond)
	xong := make(chan struct{})
	go func() { tram.Close(); close(xong) }()
	select {
	case <-xong:
	case <-time.After(5 * time.Second):
		t.Fatal("trạm treo khi tắt")
	}
	if len(tram.recordings.find("", time.Time{}, time.Time{})) != 1 {
		t.Fatal("mất đoạn đang ghi")
	}
	c.WriteFrame([]byte{0, 0, 0, 1, 0x65, 1}, time.Hour) // app còn gửi thêm vài khung sau đó cũng không sao
}
