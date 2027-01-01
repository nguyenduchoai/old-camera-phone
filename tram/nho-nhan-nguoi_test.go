package tram

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"net/http/httptest"
	"testing"
	"time"

	"old-camera-phone/hub"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

// Máy được giúp lấy địa chỉ máy giúp từ chính kết nối gọi tới. Chỉ mạng thật mới cho biết địa chỉ đó gọi ngược lại được không.
func TestHaiAppHostNhoNhauNhanNguoiQuaTailscale(t *testing.T) {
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
	fold, san := mo("fold-4"), mo("san")
	fold.tram.SetPersonFinder(func([]byte) (float64, error) { return 0.61, nil })
	if err := fold.tram.Help("http://"+san.at.IP.String(), true); err != nil {
		t.Fatal(err)
	}
	var anh bytes.Buffer
	if err := jpeg.Encode(&anh, image.NewGray(image.Rect(0, 0, 480, 270)), nil); err != nil {
		t.Fatal(err)
	}
	var diem float64
	var err error
	for het := time.Now().Add(10 * time.Second); time.Now().Before(het); time.Sleep(300 * time.Millisecond) {
		if diem, err = san.tram.AskHelper(anh.Bytes()); err == nil { // lần đầu hai máy còn đang tìm đường tới nhau
			break
		}
	}
	if err != nil || diem != 0.61 {
		t.Fatalf("hỏi qua Tailscale: %v, %v", diem, err)
	}
}
