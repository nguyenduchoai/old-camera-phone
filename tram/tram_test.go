package tram

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"old-camera-phone/hub"
	"tailscale.com/ipn/store/mem"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func TestChiNhanDungTenCuaTram(t *testing.T) {
	h := OnlyNames([]string{"100.64.0.1", "tram.abc.ts.net", "tram"}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for host, muon := range map[string]int{
		"100.64.0.1": 200, "100.64.0.1:80": 200, "tram": 200, "TRAM.abc.ts.net": 200, "tram.abc.ts.net.": 200,
		"trang-la.example": 421, "100.64.0.1.trang-la.example": 421, "": 421, "100.64.0.2": 421, "[::1]:80": 421,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != muon {
			t.Errorf("gọi bằng tên %q: trả %d, muốn %d", host, w.Code, muon)
		}
	}
}

// Từ lúc chưa đăng nhập tới lúc máy khác vào xem, qua Tailscale thật với máy điều phối giả.
func TestDangNhapXongThiTaiKhoanDoLaChu(t *testing.T) {
	ctl := &testcontrol.Server{DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"), Logf: logger.Discard, RequireAuth: true}
	ctl.HTTPTestServer = httptest.NewUnstartedServer(ctl)
	ctl.HTTPTestServer.Start()
	t.Cleanup(ctl.HTTPTestServer.Close)

	cfg := hub.DefaultConfig()
	cfg.DataDir = t.TempDir()
	ctx, dung := context.WithCancel(context.Background())
	sanSang, xong := make(chan Address, 1), make(chan error, 1)
	var soLan int
	go func() {
		xong <- Run(ctx, Options{Hub: cfg, Name: "camera", OwnerIsLogin: true, ControlURL: ctl.HTTPTestServer.URL,
			OnLogin: func(url string) {
				soLan++
				if !ctl.CompleteAuth(url) {
					t.Errorf("đường dẫn đăng nhập lạ: %s", url)
				}
			},
			OnReady: func(_ *hub.Hub, at Address) { sanSang <- at }})
	}()
	var at Address
	select {
	case at = <-sanSang:
	case err := <-xong:
		t.Fatal("dừng sớm: ", err)
	case <-time.After(40 * time.Second):
		t.Fatal("quá 40 giây chưa vào được mạng")
	}
	if soLan != 1 || at.Owner == "" || !at.IP.Is4() {
		t.Fatalf("báo đăng nhập %d lần, địa chỉ %+v", soLan, at)
	}

	ctl.RequireAuth = false // máy điều phối giả cho mỗi máy một tài khoản riêng
	goi := func() (int, string) {
		s := &tsnet.Server{Dir: t.TempDir(), ControlURL: ctl.HTTPTestServer.URL, Hostname: "xem", Store: new(mem.Store), Ephemeral: true, Logf: logger.Discard, UserLogf: logger.Discard}
		t.Cleanup(func() { s.Close() })
		c, bo := context.WithTimeout(ctx, 40*time.Second)
		defer bo()
		if _, err := s.Up(c); err != nil {
			t.Fatal(err)
		}
		r, err := s.HTTPClient().Get("http://" + at.IP.String() + "/api/me")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if ma, noi := goi(); ma != http.StatusForbidden {
		t.Fatalf("tài khoản lạ gọi trạm: %d %s", ma, noi)
	}

	dung()
	select {
	case err := <-xong:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("bảo dừng mà trạm không dừng")
	}
}

// Đường báo chuyển động mở mãi: tắt trạm phải cắt nó ngay, không ngồi chờ máy xem tự ngắt.
func TestTatNhanhKhiConMayDangNgheBao(t *testing.T) {
	ctl := &testcontrol.Server{DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"), Logf: logger.Discard, AllNodesSameUser: true}
	ctl.HTTPTestServer = httptest.NewUnstartedServer(ctl)
	ctl.HTTPTestServer.Start()
	t.Cleanup(ctl.HTTPTestServer.Close)

	cfg := hub.DefaultConfig()
	cfg.DataDir = t.TempDir()
	ctx, dung := context.WithCancel(context.Background())
	defer dung()
	sanSang, xong := make(chan Address, 1), make(chan error, 1)
	go func() {
		xong <- Run(ctx, Options{Hub: cfg, Name: "camera", OwnerIsLogin: true, ControlURL: ctl.HTTPTestServer.URL, OnReady: func(_ *hub.Hub, at Address) { sanSang <- at }})
	}()
	var at Address
	select {
	case at = <-sanSang:
	case err := <-xong:
		t.Fatal("dừng sớm: ", err)
	case <-time.After(40 * time.Second):
		t.Fatal("quá 40 giây chưa vào được mạng")
	}
	s := &tsnet.Server{Dir: t.TempDir(), ControlURL: ctl.HTTPTestServer.URL, Hostname: "xem", Store: new(mem.Store), Ephemeral: true, Logf: logger.Discard, UserLogf: logger.Discard}
	t.Cleanup(func() { s.Close() })
	c, bo := context.WithTimeout(t.Context(), 40*time.Second)
	defer bo()
	if _, err := s.Up(c); err != nil {
		t.Fatal(err)
	}
	r, err := s.HTTPClient().Get("http://" + at.IP.String() + "/api/alerts")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("mở đường báo: %d", r.StatusCode)
	}
	luc := time.Now()
	dung()
	select {
	case err := <-xong:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("trạm treo khi tắt")
	}
	if mat := time.Since(luc); mat > 3*time.Second {
		t.Fatalf("tắt mất %s vì chờ máy đang nghe báo", mat)
	}
}

// Hai app Host thật trên cùng một tài khoản, qua Tailscale thật với máy điều phối giả: máy nối màn hình lớn
// chỉ biết địa chỉ in dưới mã QR của máy kia, không cần cài app Tailscale và không cần máy nào đứng giữa.
func TestHaiAppHostXemNhauQuaTailscale(t *testing.T) {
	ctl := &testcontrol.Server{DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"), Logf: logger.Discard, AllNodesSameUser: true}
	ctl.HTTPTestServer = httptest.NewUnstartedServer(ctl)
	ctl.HTTPTestServer.Start()
	t.Cleanup(ctl.HTTPTestServer.Close)

	type app struct {
		tram *hub.Hub
		at   Address
	}
	mo := func(ten string) app {
		t.Helper()
		cfg := hub.DefaultConfig()
		cfg.DataDir = t.TempDir()
		ctx, dung := context.WithCancel(context.Background())
		sanSang, xong := make(chan app, 1), make(chan error, 1)
		go func() {
			xong <- Run(ctx, Options{Hub: cfg, Name: ten, OwnerIsLogin: true, ControlURL: ctl.HTTPTestServer.URL, OnReady: func(h *hub.Hub, at Address) { sanSang <- app{h, at} }})
		}()
		t.Cleanup(func() {
			dung()
			select {
			case <-xong:
			case <-time.After(15 * time.Second):
				t.Error("bảo dừng mà trạm không dừng")
			}
		})
		select {
		case a := <-sanSang:
			return a
		case err := <-xong:
			xong <- err
			t.Fatal("dừng sớm: ", err)
		case <-time.After(40 * time.Second):
			t.Fatal("quá 40 giây chưa vào được mạng")
		}
		return app{}
	}
	san, man := mo("san"), mo("man-lon")

	c, err := san.tram.OpenLocalCamera("Sân", 90, hub.LocalDriver{Keyframe: func() {}, Control: func(string, any) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	tep, err := os.ReadFile("../hub/testdata/hinh-160x120.h264")
	if err != nil {
		t.Fatal(err)
	}
	// Khung đầu tiên của tệp là khung đầy đủ kèm khai báo; gửi đi gửi lại nó là đủ để biết hình có tới không.
	dau := bytes.Index(tep, []byte{0, 0, 1, 0x65})
	if dau < 0 {
		t.Fatal("tệp mẫu không có khung đầy đủ")
	}
	khung := tep
	if n := bytes.Index(tep[dau+4:], []byte{0, 0, 1}); n >= 0 {
		khung = bytes.TrimRight(tep[:dau+4+n], "\x00")
	}
	het := make(chan struct{})
	xongQuay := make(chan struct{})
	t.Cleanup(func() { close(het); <-xongQuay })
	go func() {
		defer close(xongQuay)
		for at := time.Duration(0); ; at += 50 * time.Millisecond {
			c.WriteFrame(khung, at)
			select {
			case <-het:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()

	hinh, tin, tinhTrang := make(chan []byte, 1000), make(chan hub.RemoteInfo, 1000), make(chan hub.RemoteState, 1000)
	r := man.tram.OpenRemote("http://"+san.at.IP.String(), hub.RemoteOut{
		Info: func(i hub.RemoteInfo) { tin <- i }, State: func(s hub.RemoteState) { tinhTrang <- s }, Motion: func() {},
		Picture: func(b []byte, _ time.Duration) {
			select {
			case hinh <- bytes.Clone(b):
			default:
			}
		},
	})
	defer r.Close()
	han := time.After(20 * time.Second)
	for n := 0; n < 20; n++ {
		select {
		case b := <-hinh:
			if !bytes.Contains(b, khung[dau:]) {
				t.Fatalf("hình tới nơi bị khác: %d byte, đã gửi %d byte", len(b), len(khung))
			}
		case <-han:
			t.Fatalf("sau 20 giây mới có %d khung", n)
		}
	}
	if i := <-tin; i != (hub.RemoteInfo{Name: "Sân", Rotation: 90}) {
		t.Fatalf("nhận tên và góc xoay %+v", i)
	}
	for {
		select {
		case s := <-tinhTrang:
			if s == hub.RemoteLive {
				return
			}
		case <-time.After(3 * time.Second):
			t.Fatal("có hình mà không ghi là đang có hình")
		}
	}
}
