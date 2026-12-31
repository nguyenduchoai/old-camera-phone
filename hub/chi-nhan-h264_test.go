package hub

import (
	"net"
	"net/http"
	"testing"

	"github.com/pion/webrtc/v4"
)

// Dùng đúng cấu hình WebRTC mà trạm chạy thật (NewRTC), không dùng cấu hình riêng của test.
func TestMayKhongCoH264BiTuChoiThayViImLang(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	rtc, err := NewRTC(conn)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(cauHinh(t), danhBa{
		"100.64.0.10": {NodeID: "nChu", Login: "chu@example.com"},
		"100.64.0.20": {NodeID: "nCu", Login: "chu@example.com"},
	}, rtc)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	tram := h.Handler()
	duyet(t, tram, dangKy(t, tram, mayCu, "Sân"))

	for mime, muon := range map[string]int{webrtc.MimeTypeVP8: http.StatusBadRequest, webrtc.MimeTypeH264: http.StatusCreated} {
		me := &webrtc.MediaEngine{}
		cap := webrtc.RTPCodecCapability{MimeType: mime, ClockRate: 90000}
		if mime == webrtc.MimeTypeH264 {
			cap.SDPFmtpLine = "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"
		}
		if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: cap, PayloadType: 96}, webrtc.RTPCodecTypeVideo); err != nil {
			t.Fatal(err)
		}
		pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me)).NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		defer pc.Close()
		if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo); err != nil {
			t.Fatal(err)
		}
		o, err := pc.CreateOffer(nil)
		if err != nil {
			t.Fatal(err)
		}
		muonMa(t, goi(tram, mayCu, "POST", "/api/publish", o.SDP), muon, "phát bằng "+mime)
	}
}
