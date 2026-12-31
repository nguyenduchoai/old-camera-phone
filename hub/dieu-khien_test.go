package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

// rtcTaiCho cho hai đầu nối nhau ngay trên máy chạy test, không cần card mạng.
func rtcTaiCho() *webrtc.API {
	se := webrtc.SettingEngine{}
	se.SetIncludeLoopbackCandidate(true)
	return webrtc.NewAPI(webrtc.WithSettingEngine(se))
}

func tramDieuKhien(t *testing.T, cho time.Duration) http.Handler {
	t.Helper()
	cfg := cauHinh(t)
	if cho > 0 {
		cfg.ControlTimeout = cho
	}
	h, err := New(cfg, danhBa{
		"100.64.0.10": {NodeID: "nChu", Login: "chu@example.com"},
		"100.64.0.11": {NodeID: "nNha", Login: "nha@example.com"},
		"100.64.0.12": {NodeID: "nLa", Login: "la@example.com"},
		"100.64.0.20": {NodeID: "nCu", Login: "chu@example.com"},
		"100.64.0.21": {NodeID: "nCuTag", Tags: []string{"tag:camera"}},
	}, rtcTaiCho())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h.Handler()
}

// mayGia đóng vai trang camera trên điện thoại cũ: nối WebRTC thật, mở kênh lệnh thật.
// Nó không gửi khung hình nào, đúng như khi chủ đang tạm dừng quay.
type mayGia struct {
	pc   *webrtc.PeerConnection
	dc   *webrtc.DataChannel
	lenh chan map[string]any
	dong chan struct{}
}

type phat func(offer string) (answer string)

func noiMay(t *testing.T, api *webrtc.API, gui phat, traLoi func(*mayGia, map[string]any)) *mayGia {
	t.Helper()
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	track, _ := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "cam")
	if _, err := pc.AddTrack(track); err != nil {
		t.Fatal(err)
	}
	dc, err := pc.CreateDataChannel(controlLabel, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := &mayGia{pc: pc, dc: dc, lenh: make(chan map[string]any, 32), dong: make(chan struct{})}
	mo := make(chan struct{})
	dc.OnOpen(func() { close(mo) })
	var once sync.Once
	dc.OnClose(func() { once.Do(func() { close(m.dong) }) })
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		var v map[string]any
		if err := json.Unmarshal(msg.Data, &v); err != nil {
			t.Errorf("trạm gửi nội dung không phải JSON: %q", msg.Data)
			return
		}
		m.lenh <- v
		traLoi(m, v)
	})
	o, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	g := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(o); err != nil {
		t.Fatal(err)
	}
	<-g
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: gui(pc.LocalDescription().SDP)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-mo:
	case <-time.After(10 * time.Second):
		t.Fatal("kênh lệnh không mở được")
	}
	return m
}

func moMay(t *testing.T, h http.Handler, tu string, traLoi func(*mayGia, map[string]any)) *mayGia {
	t.Helper()
	return noiMay(t, rtcTaiCho(), func(offer string) string {
		w := goi(h, tu, "POST", "/api/publish", offer)
		muonMa(t, w, http.StatusCreated, "phát hình")
		return w.Body.String()
	}, traLoi)
}

func (m *mayGia) gui(v any) {
	b, _ := json.Marshal(v)
	m.dc.SendText(string(b))
}

func dongY(m *mayGia, l map[string]any) {
	m.gui(map[string]any{"type": "reply", "id": l["id"], "ok": true})
}

func (m *mayGia) khongNhanGi(t *testing.T, viec string) {
	t.Helper()
	select {
	case l := <-m.lenh:
		t.Fatalf("%s: lệnh vẫn tới điện thoại: %v", viec, l)
	case <-time.After(200 * time.Millisecond):
	}
}

func dieuKhien(h http.Handler, tu, id, body string, header ...string) *httptest.ResponseRecorder {
	return goi(h, tu, "POST", "/api/cameras/"+id+"/control", body, header...)
}

func motCamera(t *testing.T, h http.Handler, tu, id string) Camera {
	t.Helper()
	w := goi(h, tu, "GET", "/api/cameras", "")
	muonMa(t, w, http.StatusOK, "xem danh sách camera")
	var ds []Camera
	if err := json.Unmarshal(w.Body.Bytes(), &ds); err != nil {
		t.Fatal(err)
	}
	for _, c := range ds {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("không thấy camera %s trong %+v", id, ds)
	return Camera{}
}

func TestLenhCuaChuToiDungDienThoai(t *testing.T) {
	h := tramDieuKhien(t, 0) // giữ thời gian chờ mặc định của app
	san, bep := dangKy(t, h, mayCu, "Sân"), dangKy(t, h, mayCuTag, "Bếp")
	duyet(t, h, san)
	duyet(t, h, bep)
	maySan, mayBep := moMay(t, h, mayCu, dongY), moMay(t, h, mayCuTag, dongY)
	for _, c := range []struct {
		action string
		value  any
	}{
		{"lens", "front"}, {"lens", "back"}, {"torch", true}, {"torch", false},
		{"zoom", 1.0}, {"zoom", 2.5}, {"zoom", 10.0},
		{"quality", "low"}, {"quality", "medium"}, {"quality", "high"},
		{"capture", false}, {"capture", true}, // máy giả không gửi khung nào: đang tạm dừng vẫn phải bật lại được
	} {
		body, _ := json.Marshal(map[string]any{"action": c.action, "value": c.value})
		muonMa(t, dieuKhien(h, chu, san, string(body)), http.StatusOK, "chủ gửi "+string(body))
		l := <-maySan.lenh
		if l["action"] != c.action || l["value"] != c.value || l["id"] == "" || l["id"] == nil || len(l) != 3 {
			t.Fatalf("điện thoại nhận %v, muốn %s kèm mã lệnh", l, body)
		}
	}
	mayBep.khongNhanGi(t, "lệnh cho camera sân")
}

func TestChiChuDuocDieuKhien(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san, bep := dangKy(t, h, mayCu, "Sân"), dangKy(t, h, mayCuTag, "Bếp")
	duyet(t, h, san)
	duyet(t, h, bep)
	may := moMay(t, h, mayCu, dongY)
	const batDen = `{"action":"torch","value":true}`
	for ten, tu := range map[string]string{
		"người nhà chỉ được xem":    nguoiNha,
		"người lạ trong mạng":       nguoiLa,
		"thiết bị không rõ":         khongRoAi,
		"camera khác":               mayCuTag,
		"chính camera, máy của chủ": mayCu,
	} {
		muonMa(t, dieuKhien(h, tu, san, batDen), http.StatusForbidden, ten)
	}
	muonMa(t, dieuKhien(h, chu, san, batDen, "Origin", "https://trang-la.example", "Sec-Fetch-Site", "cross-site"),
		http.StatusForbidden, "trang web lạ mở trên máy của chủ")
	may.khongNhanGi(t, "mọi yêu cầu bị từ chối")
}

func TestLenhKhongHopLeKhongToiDienThoai(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	may := moMay(t, h, mayCu, dongY)
	for _, body := range []string{
		``, `{}`, `khong-phai-json`,
		`{"action":"reboot","value":true}`,
		`{"action":"torch"}`, `{"action":"torch","value":"true"}`, `{"action":"torch","value":null}`,
		`{"action":"capture","value":1}`,
		`{"action":"lens","value":"side"}`, `{"action":"quality","value":"8k"}`,
		`{"action":"zoom","value":0.5}`, `{"action":"zoom","value":10.1}`, `{"action":"zoom","value":"2"}`,
		`{"action":"torch","value":true,"url":"https://trang-la.example"}`,
	} {
		muonMa(t, dieuKhien(h, chu, san, body), http.StatusBadRequest, "lệnh "+body)
	}
	may.khongNhanGi(t, "lệnh không hợp lệ")
}

func TestDienThoaiKhongLamDuocThiChuBietLyDo(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	moMay(t, h, mayCu, func(m *mayGia, l map[string]any) {
		m.gui(map[string]any{"type": "reply", "id": l["id"], "ok": false, "error": "máy không có đèn"})
	})
	w := dieuKhien(h, chu, san, `{"action":"torch","value":true}`)
	muonMa(t, w, http.StatusUnprocessableEntity, "điện thoại từ chối")
	if !strings.Contains(w.Body.String(), "máy không có đèn") {
		t.Fatalf("chủ phải thấy lý do, nhận %q", w.Body.String())
	}
}

func TestDienThoaiImLangThiBaoHetGio(t *testing.T) {
	h := tramDieuKhien(t, 300*time.Millisecond)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	moMay(t, h, mayCu, func(*mayGia, map[string]any) {})
	batDau := time.Now()
	muonMa(t, dieuKhien(h, chu, san, `{"action":"torch","value":true}`), http.StatusGatewayTimeout, "điện thoại không trả lời")
	if qua := time.Since(batDau); qua < 300*time.Millisecond || qua > 2*time.Second {
		t.Fatalf("báo hết giờ sau %s, muốn khoảng 300ms", qua)
	}
}

func TestCameraKhongKetNoiThiBaoNgay(t *testing.T) {
	h := tramDieuKhien(t, 0)
	const batDen = `{"action":"torch","value":true}`
	san := dangKy(t, h, mayCu, "Sân")
	batDau := time.Now()
	muonMa(t, dieuKhien(h, chu, san, batDen), http.StatusConflict, "camera chờ duyệt")
	duyet(t, h, san)
	muonMa(t, dieuKhien(h, chu, san, batDen), http.StatusConflict, "camera chưa mở máy")
	muonMa(t, dieuKhien(h, chu, "nKhongCo", batDen), http.StatusNotFound, "camera không tồn tại")
	if qua := time.Since(batDau); qua > time.Second {
		t.Fatalf("phải báo ngay, không chờ hết giờ: mất %s", qua)
	}
}

func TestHaiLenhCungLucKhongLanTraLoi(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	may := moMay(t, h, mayCu, func(*mayGia, map[string]any) {})
	ketQua := map[string]chan int{"torch": make(chan int, 1), "zoom": make(chan int, 1)}
	for action, value := range map[string]string{"torch": "true", "zoom": "2"} {
		go func() {
			ketQua[action] <- dieuKhien(h, chu, san, `{"action":"`+action+`","value":`+value+`}`).Code
		}()
	}
	nhan := map[any]any{} // lệnh → mã
	for range 2 {
		select {
		case l := <-may.lenh:
			nhan[l["action"]] = l["id"]
		case <-time.After(3 * time.Second):
			t.Fatal("điện thoại không nhận đủ hai lệnh")
		}
	}
	may.gui(map[string]any{"type": "reply", "id": "ma-la", "ok": true}) // mã trạm chưa từng phát ra
	may.gui(map[string]any{"type": "reply", "id": nhan["zoom"], "ok": true})
	may.gui(map[string]any{"type": "reply", "id": nhan["torch"], "ok": false, "error": "không có đèn"})
	if z, d := <-ketQua["zoom"], <-ketQua["torch"]; z != http.StatusOK || d != http.StatusUnprocessableEntity {
		t.Fatalf("zoom trả %d (muốn 200), torch trả %d (muốn 422)", z, d)
	}
}

func TestMayNoiLaiThiLenhVaoKetNoiMoi(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	cu := moMay(t, h, mayCu, dongY)
	moi := moMay(t, h, mayCu, dongY) // điện thoại tải lại trang
	muonMa(t, dieuKhien(h, chu, san, `{"action":"torch","value":true}`), http.StatusOK, "điều khiển sau khi nối lại")
	select {
	case <-moi.lenh:
	case <-time.After(time.Second):
		t.Fatal("kết nối mới không nhận được lệnh")
	}
	cu.khongNhanGi(t, "kết nối cũ")
}

func TestGoCameraThiKenhLenhDong(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	may := moMay(t, h, mayCu, dongY)
	muonMa(t, dieuKhien(h, chu, san, `{"action":"torch","value":true}`), http.StatusOK, "điều khiển trước khi gỡ")
	<-may.lenh
	muonMa(t, goi(h, chu, "DELETE", "/api/cameras/"+san, ""), http.StatusNoContent, "gỡ camera")
	muonMa(t, dieuKhien(h, chu, san, `{"action":"torch","value":true}`), http.StatusNotFound, "điều khiển sau khi gỡ")
	select {
	case <-may.dong:
	case <-time.After(5 * time.Second):
		t.Fatal("kênh lệnh vẫn mở sau khi gỡ camera")
	}
	may.khongNhanGi(t, "sau khi gỡ")
}

func TestTinhTrangMayHienTrongDanhSach(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	if s := motCamera(t, h, nguoiNha, san).State; s != nil {
		t.Fatalf("máy chưa kết nối mà đã có tình trạng: %+v", s)
	}
	may := moMay(t, h, mayCu, dongY)
	bao := func(zoom float64) {
		may.gui(map[string]any{"type": "state", "state": map[string]any{
			"lens": "back", "torch": nil, "zoom": zoom, "zoom_max": 4, "quality": "high", "capturing": true}})
	}
	thay := func(zoom float64) func() bool {
		return func() bool {
			s := motCamera(t, h, nguoiNha, san).State
			return s != nil && *s == CameraState{Lens: "back", Zoom: zoom, ZoomMax: 4, Quality: "high", Capturing: true}
		}
	}
	bao(1)
	cho(t, "người xem thấy tình trạng máy, đèn là null vì máy không có đèn", 2*time.Second, thay(1))
	// Điện thoại lỗi hay bị chiếm gửi rác thì giữ tình trạng cũ và kênh lệnh vẫn sống.
	may.dc.SendText("khong-phai-json")
	may.dc.SendText(`{"type":"state","state":{"lens":"<script>","zoom":1,"zoom_max":4,"quality":"high"}}`)
	may.dc.SendText(`{"type":"state","state":{"lens":"back","quality":"high","rac":"` + strings.Repeat("x", 20<<10) + `"}}`)
	muonMa(t, dieuKhien(h, chu, san, `{"action":"zoom","value":2}`), http.StatusOK, "điều khiển sau khi máy gửi rác")
	if !thay(1)() {
		t.Fatalf("rác đã làm đổi tình trạng: %+v", motCamera(t, h, nguoiNha, san).State)
	}
	bao(2)
	cho(t, "tình trạng mới", 2*time.Second, thay(2))
	may.pc.Close()
	cho(t, "máy ngắt thì tình trạng biến mất", 5*time.Second, func() bool { return motCamera(t, h, nguoiNha, san).State == nil })
}

func TestBaoDungDiThangHayDiVong(t *testing.T) {
	for _, c := range []struct {
		ten  string
		p    *ipnstate.PeerStatus
		muon string
	}{
		{"không có thông tin", nil, ""},
		{"lâu không liên lạc", &ipnstate.PeerStatus{Relay: "sin"}, ""},
		// Tailscale luôn điền Relay, kể cả khi đang đi thẳng.
		{"đi thẳng", &ipnstate.PeerStatus{Active: true, CurAddr: "192.0.2.7:41641", Relay: "sin"}, "direct"},
		{"vòng qua Tailscale", &ipnstate.PeerStatus{Active: true, Relay: "sin"}, "relay"},
		{"vòng qua máy khác", &ipnstate.PeerStatus{Active: true, PeerRelay: "192.0.2.9:7777:vni:1", Relay: "sin"}, "relay"},
	} {
		if co := pathOf(c.p); co != c.muon {
			t.Errorf("%s: báo %q, muốn %q", c.ten, co, c.muon)
		}
	}
}

// Ba nút Tailscale thật (máy điều phối giả chạy tại chỗ), không có đường nào ngoài Tailscale.
func TestDieuKhienQuaTailscaleVaBaoDiThang(t *testing.T) {
	ctl := &testcontrol.Server{DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"), Logf: logger.Discard, AllNodesSameUser: true}
	ctl.HTTPTestServer = httptest.NewUnstartedServer(ctl)
	ctl.HTTPTestServer.Start()
	t.Cleanup(ctl.HTTPTestServer.Close)
	control := ctl.HTTPTestServer.URL
	tram, dienThoai, mayChu := moNut(t, control, "tram"), moNut(t, control, "dien-thoai-cu"), moNut(t, control, "may-chu")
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
	mayChu.goi(t, "POST", goc+"/api/cameras/"+cam.ID+"/approve", "", http.StatusOK)
	may := noiMay(t, dienThoai.rtcQua(t), func(offer string) string {
		return dienThoai.goi(t, "POST", goc+"/api/publish", offer, http.StatusCreated)
	}, dongY)

	mayChu.goi(t, "POST", goc+"/api/cameras/"+cam.ID+"/control", `{"action":"lens","value":"front"}`, http.StatusOK)
	if l := <-may.lenh; l["action"] != "lens" || l["value"] != "front" {
		t.Fatalf("điện thoại nhận %v", l)
	}
	cho(t, "trạm báo camera đi thẳng", 10*time.Second, func() bool {
		var ds []Camera
		json.Unmarshal([]byte(mayChu.goi(t, "GET", goc+"/api/cameras", "", http.StatusOK)), &ds)
		return len(ds) == 1 && ds[0].Path == "direct"
	})
}
