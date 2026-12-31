package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	chu       = "100.64.0.10:5000" // máy anh dùng hằng ngày
	nguoiNha  = "100.64.0.11:5000" // chỉ được xem
	nguoiLa   = "100.64.0.12:5000" // có trong mạng Tailscale nhưng không có tên trong cấu hình
	mayCu     = "100.64.0.20:5000" // điện thoại cũ, đăng nhập bằng chính tài khoản của anh
	mayCuTag  = "100.64.0.21:5000" // điện thoại cũ gắn tag:camera
	mayTagLa  = "100.64.0.22:5000" // thiết bị gắn tag khác
	khongRoAi = "203.0.113.9:5000" // Tailscale không biết là ai
)

// danhBa đứng thay cửa hỏi Tailscale: địa chỉ sai dạng hoặc không có trong mạng thì báo lỗi như cửa thật.
type danhBa map[string]Identity

func (d danhBa) Identify(_ context.Context, addr string) (Identity, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return Identity{}, err
	}
	id, ok := d[host]
	if !ok {
		return Identity{}, errors.New("không tìm thấy thiết bị")
	}
	return id, nil
}

func cauHinh(t *testing.T) Config {
	cfg := DefaultConfig() // giữ nguyên mặc định của app, chỉ khai người dùng và nơi lưu
	cfg.Owners = []string{"chu@example.com"}
	cfg.Viewers = []string{"nha@example.com"}
	cfg.DataDir = t.TempDir()
	return cfg
}

func dungTram(t *testing.T, cfg Config) http.Handler {
	t.Helper()
	h, err := New(cfg, danhBa{
		"100.64.0.10": {NodeID: "nChu", NodeName: "iphone-moi", Login: "chu@example.com"},
		"100.64.0.11": {NodeID: "nNha", NodeName: "ipad", Login: "nha@example.com"},
		"100.64.0.12": {NodeID: "nLa", NodeName: "may-la", Login: "la@example.com"},
		"100.64.0.20": {NodeID: "nCu", NodeName: "iphone-8", Login: "chu@example.com"},
		"100.64.0.21": {NodeID: "nCuTag", NodeName: "samsung-cu", Tags: []string{"tag:camera"}},
		"100.64.0.22": {NodeID: "nTagLa", NodeName: "may-in", Tags: []string{"tag:printer"}},
	}, webrtc.NewAPI())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h.Handler()
}

func goi(h http.Handler, tu, method, path, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://camera.example.ts.net"+path, strings.NewReader(body))
	r.RemoteAddr = tu
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func muonMa(t *testing.T, w *httptest.ResponseRecorder, ma int, viec string) {
	t.Helper()
	if w.Code != ma {
		t.Fatalf("%s: trả %d, muốn %d (%s)", viec, w.Code, ma, strings.TrimSpace(w.Body.String()))
	}
}

func dangKy(t *testing.T, h http.Handler, tu, ten string) string {
	t.Helper()
	w := goi(h, tu, "POST", "/api/cameras/register", `{"name":"`+ten+`"}`)
	muonMa(t, w, http.StatusAccepted, "xin làm camera")
	var c Camera
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil || c.ID == "" {
		t.Fatalf("đăng ký phải trả mã camera, nhận %q (%v)", w.Body.String(), err)
	}
	if c.Approved {
		t.Fatal("máy mới xin làm camera phải chờ duyệt, không được tự duyệt")
	}
	return c.ID
}

func duyet(t *testing.T, h http.Handler, id string) {
	t.Helper()
	muonMa(t, goi(h, chu, "POST", "/api/cameras/"+id+"/approve", ""), http.StatusOK, "chủ duyệt camera")
}

func anh(t *testing.T) string {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 32, 32)), nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func danhSachSuKien(t *testing.T, h http.Handler, tu string) []Event {
	t.Helper()
	w := goi(h, tu, "GET", "/api/events", "")
	muonMa(t, w, http.StatusOK, "xem danh sách sự kiện")
	var evs []Event
	if err := json.Unmarshal(w.Body.Bytes(), &evs); err != nil {
		t.Fatal(err)
	}
	return evs
}

func TestKhongKhaiChuThiTramKhongChay(t *testing.T) {
	if _, err := New(DefaultConfig(), danhBa{}, webrtc.NewAPI()); err == nil {
		t.Fatal("cấu hình mặc định chưa có chủ mà trạm vẫn chạy")
	}
}

func TestNguoiKhongCoTenKhongVaoDuocGi(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	for _, tu := range []string{nguoiLa, khongRoAi, mayTagLa, "dia-chi-hong"} {
		for _, d := range [][2]string{
			{"GET", "/"}, {"GET", "/api/cameras"}, {"GET", "/api/events"},
			{"POST", "/api/cameras/register"}, {"POST", "/api/publish"}, {"POST", "/api/events"},
		} {
			muonMa(t, goi(h, tu, d[0], d[1], "{}"), http.StatusForbidden, tu+" "+d[0]+" "+d[1])
		}
	}
}

func TestNguoiXemChiDuocXem(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	id := dangKy(t, h, mayCu, "Cửa trước")
	muonMa(t, goi(h, nguoiNha, "GET", "/api/cameras", ""), http.StatusOK, "người xem mở danh sách")
	muonMa(t, goi(h, nguoiNha, "POST", "/api/cameras/"+id+"/approve", ""), http.StatusForbidden, "người xem duyệt camera")
	muonMa(t, goi(h, nguoiNha, "DELETE", "/api/cameras/"+id, ""), http.StatusForbidden, "người xem gỡ camera")
	muonMa(t, goi(h, nguoiNha, "POST", "/api/cameras/register", `{"name":"x"}`), http.StatusForbidden, "người xem xin làm camera")
}

func TestCameraPhaiDuocDuyetMoiPhatDuocHinh(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	for _, tu := range []string{mayCu, mayCuTag} {
		id := dangKy(t, h, tu, "Bếp")
		muonMa(t, goi(h, tu, "POST", "/api/publish", "khong-phai-sdp"), http.StatusForbidden, "phát hình khi chưa duyệt")
		duyet(t, h, id)
		// 400 nghĩa là đã qua cửa quyền và chỉ bị chê nội dung.
		muonMa(t, goi(h, tu, "POST", "/api/publish", "khong-phai-sdp"), http.StatusBadRequest, "phát hình sau khi duyệt")
	}
}

// Điện thoại cũ hay bị để ngoài sân, dễ mất. Nó đăng nhập bằng tài khoản của chủ
// nhưng người nhặt được không được dùng nó để xem các camera khác.
func TestMayDaLamCameraKhongXemDuocCameraKhac(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	khac := dangKy(t, h, mayCuTag, "Phòng ngủ")
	duyet(t, h, khac)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	for _, d := range [][2]string{
		{"GET", "/api/cameras"}, {"GET", "/api/events"},
		{"POST", "/api/cameras/" + khac + "/watch"}, {"DELETE", "/api/cameras/" + khac},
		{"POST", "/api/cameras/" + khac + "/approve"},
	} {
		muonMa(t, goi(h, mayCu, d[0], d[1], ""), http.StatusForbidden, "máy camera gọi "+d[0]+" "+d[1])
	}
}

func TestChuKhongTuDuyetChinhMayDangCam(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	id := dangKy(t, h, chu, "Bấm nhầm")
	muonMa(t, goi(h, chu, "POST", "/api/cameras/"+id+"/approve", ""), http.StatusConflict, "tự duyệt máy đang cầm")
	muonMa(t, goi(h, chu, "GET", "/api/cameras", ""), http.StatusOK, "chủ vẫn phải xem được")
}

func TestGoCameraThiMatQuyenPhat(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	id := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, id)
	muonMa(t, goi(h, chu, "DELETE", "/api/cameras/"+id, ""), http.StatusNoContent, "chủ gỡ camera")
	muonMa(t, goi(h, mayCu, "POST", "/api/publish", "khong-phai-sdp"), http.StatusForbidden, "phát hình sau khi bị gỡ")
}

func TestKhoiDongLaiVanNhoCameraDaDuyet(t *testing.T) {
	cfg := cauHinh(t)
	h := dungTram(t, cfg)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	h = dungTram(t, cfg)
	muonMa(t, goi(h, mayCu, "POST", "/api/publish", "khong-phai-sdp"), http.StatusBadRequest, "phát hình sau khi trạm khởi động lại")
}

func TestSuKienGanDungMayGuiVaGioCuaTram(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	id := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, id)
	khac := dangKy(t, h, mayCuTag, "Bếp")
	duyet(t, h, khac)
	truoc := time.Now().Add(-time.Second)
	// Máy cũ hay sai giờ, và không được mạo danh camera khác.
	w := goi(h, mayCu, "POST", "/api/events?camera_id="+khac+"&at=2001-01-01T00:00:00Z", anh(t), "Content-Type", "image/jpeg")
	muonMa(t, w, http.StatusCreated, "gửi sự kiện")
	evs := danhSachSuKien(t, h, nguoiNha)
	if len(evs) != 1 || evs[0].CameraID != id || evs[0].At.Before(truoc) || evs[0].At.After(time.Now().Add(time.Second)) {
		t.Fatalf("sự kiện phải mang mã %s và giờ của trạm, nhận %+v", id, evs)
	}
	s := goi(h, nguoiNha, "GET", "/api/events/"+evs[0].ID+"/snapshot", "")
	muonMa(t, s, http.StatusOK, "xem ảnh sự kiện")
	if s.Header().Get("Content-Type") != "image/jpeg" || s.Body.String() != anh(t) {
		t.Fatal("ảnh trả về không đúng ảnh đã gửi")
	}
}

func TestSuKienChiNhanAnhJPEGVuaPhai(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	muonMa(t, goi(h, mayCu, "POST", "/api/events", "<script>", "Content-Type", "image/jpeg"), http.StatusBadRequest, "nội dung không phải ảnh")
	to := anh(t) + strings.Repeat("x", 3<<20)
	muonMa(t, goi(h, mayCu, "POST", "/api/events", to, "Content-Type", "image/jpeg"), http.StatusRequestEntityTooLarge, "ảnh hơn 2 MB")
	if evs := danhSachSuKien(t, h, chu); len(evs) != 0 {
		t.Fatalf("ảnh bị từ chối mà vẫn sinh sự kiện: %+v", evs)
	}
}

// Quyền đi theo thiết bị nên trang web lạ mở trên máy của chủ cũng mang quyền của chủ.
func TestTrangWebLaKhongMuonDuocQuyenCuaChu(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	id := dangKy(t, h, mayCu, "Sân")
	muonMa(t, goi(h, chu, "POST", "/api/cameras/"+id+"/approve", "", "Origin", "https://trang-la.example", "Sec-Fetch-Site", "cross-site"),
		http.StatusForbidden, "duyệt camera từ trang web lạ")
	muonMa(t, goi(h, mayCu, "POST", "/api/publish", "khong-phai-sdp"), http.StatusForbidden, "camera vẫn phải chưa được duyệt")
}
