package hub

import (
	"net"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// Trong app thật, cả máy camera lẫn máy xem đều chỉ có một cổng UDP. Máy xem mất đường mà không kịp báo thì lần nối lại
// tới từ đúng địa chỉ cũ, trong khi máy camera còn giữ phiên trước. Bộ test nhiều camera cho máy camera cổng ngẫu nhiên
// nên không thấy cảnh này.

func motCong(t *testing.T, diaChi string) (*webrtc.API, *duongMang) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", diaChi)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	d := &duongMang{PacketConn: conn}
	se := webrtc.SettingEngine{}
	se.SetICEUDPMux(webrtc.NewICEUDPMux(nil, d))
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	se.SetIncludeLoopbackCandidate(true)
	return webrtc.NewAPI(webrtc.WithSettingEngine(se)), d
}

func TestAppXemBiTatNgangRoiMoLaiThiCoHinhNgay(t *testing.T) {
	rtcSan, _ := motCong(t, "127.0.0.1:0")
	san := batMay(t, "Sân", 100_000, rtcSan)
	rtcMan, mang := motCong(t, "127.0.0.1:0")
	man := batMay(t, "Fold 4", 0, rtcMan)
	moO(t, man, san).coHinhMoi(5*time.Second, "lúc đầu")

	cong := mang.LocalAddr().String()
	mang.dut.Store(true) // tắt ngang thì không gửi được lời chào nào
	man.tatApp()
	mang.Close()

	rtcMoi, _ := motCong(t, cong)
	moO(t, batMay(t, "Fold 4", 0, rtcMoi), san).coHinhMoi(5*time.Second, "mở lại app")
	cho(t, "máy camera bỏ phiên cũ", 5*time.Second, func() bool { return san.dangXem() == 1 })
}

func TestMayXemMatMangRoiCoLaiThiTuCoHinh(t *testing.T) {
	rtcSan, _ := motCong(t, "127.0.0.1:0")
	san := batMay(t, "Sân", 100_000, rtcSan)
	rtcMan, mang := motCong(t, "127.0.0.1:0")
	o := moO(t, batMay(t, "Fold 4", 0, rtcMan), san)
	o.coHinhMoi(5*time.Second, "lúc đầu")
	san.treo.Store(true)
	mang.dut.Store(true)
	time.Sleep(9 * time.Second)
	san.treo.Store(false)
	mang.dut.Store(false)
	o.coHinhMoi(hanCoHinh, "có mạng lại")
}

// Hai máy xem khác nhau thì không được đá nhau ra.
func TestHaiMayXemCungLucThiAiCungCoHinh(t *testing.T) {
	rtcSan, _ := motCong(t, "127.0.0.1:0")
	san := batMay(t, "Sân", 100_000, rtcSan)
	rtcA, _ := motCong(t, "127.0.0.1:0")
	rtcB, _ := motCong(t, "127.0.0.1:0")
	a := moO(t, batMay(t, "A", 0, rtcA), san)
	a.coHinhMoi(5*time.Second, "máy A")
	b := moO(t, batMay(t, "B", 0, rtcB), san)
	b.coHinhMoi(5*time.Second, "máy B")
	a.coHinhMoi(2*time.Second, "máy A sau khi B vào")
	if n := san.dangXem(); n != 2 {
		t.Fatalf("đang có %d phiên xem, muốn 2", n)
	}
}
