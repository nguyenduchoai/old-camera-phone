package hub

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// Mã mời cho người dùng tài khoản Tailscale KHÁC tài khoản của chủ. Máy cùng tài khoản không cần mã.
// Mã nằm trong mã QR nên coi như ai chụp được màn hình cũng có: phải hết hạn nhanh, dùng một lần,
// và chỉ mở quyền xem.

func layMa(t *testing.T, h http.Handler) (ma string, giay int) {
	t.Helper()
	w := goi(h, chu, "POST", "/api/invites", "")
	muonMa(t, w, 200, "chủ tạo mã mời")
	var v struct {
		Code    string `json:"code"`
		Seconds int    `json:"seconds"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v.Code, v.Seconds
}

func dungMa(h http.Handler, tu, ma string) int {
	return goi(h, tu, "POST", "/api/join", `{"code":"`+ma+`"}`).Code
}

func TestMaMoiMacDinhNamPhutVaKhoDoan(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	a, giay := layMa(t, h)
	b, _ := layMa(t, h)
	if giay != 300 {
		t.Fatalf("mã sống %d giây, muốn 300", giay)
	}
	if len(a) < 20 || a == b {
		t.Fatalf("mã phải dài từ 20 ký tự và mỗi lần một khác")
	}
}

func TestChiChuTaoDuocMaMoi(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	for ten, tu := range map[string]string{"người xem": nguoiNha, "người lạ": nguoiLa, "máy camera": mayCuTag, "không rõ ai": khongRoAi} {
		muonMa(t, goi(h, tu, "POST", "/api/invites", ""), 403, ten+" tạo mã")
	}
	muonMa(t, goi(h, chu, "POST", "/api/invites", "", "Origin", "https://trang-la.example", "Sec-Fetch-Site", "cross-site"), 403, "trang web lạ mượn quyền chủ")
}

func TestDungMaThiXemDuocNhungChiXem(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	muonMa(t, goi(h, nguoiLa, "GET", "/api/cameras", ""), 403, "chưa dùng mã")
	ma, _ := layMa(t, h)
	if got := dungMa(h, nguoiLa, ma); got != 200 {
		t.Fatalf("dùng mã đúng: trả %d", got)
	}
	muonMa(t, goi(h, nguoiLa, "GET", "/api/cameras", ""), 200, "xem sau khi dùng mã")
	muonMa(t, goi(h, nguoiLa, "POST", "/api/invites", ""), 403, "khách tự mời thêm người")
	muonMa(t, goi(h, nguoiLa, "POST", "/api/cameras/x/control", `{"action":"torch","value":true}`), 403, "khách điều khiển camera")
	muonMa(t, goi(h, nguoiLa, "GET", "/api/guests", ""), 403, "khách xem danh sách khách")
}

func TestMaMoiChiDungMotLan(t *testing.T) {
	cfg := cauHinh(t)
	cfg.Viewers = nil // để "người nhà" cũng thành người chưa có quyền
	h := dungTram(t, cfg)
	ma, _ := layMa(t, h)
	if got := dungMa(h, nguoiLa, ma); got != 200 {
		t.Fatalf("lần đầu: trả %d", got)
	}
	if got := dungMa(h, nguoiNha, ma); got != 403 {
		t.Fatalf("người thứ hai dùng lại mã: trả %d, muốn 403", got)
	}
	muonMa(t, goi(h, nguoiNha, "GET", "/api/cameras", ""), 403, "người thứ hai vẫn không xem được")
}

func TestMaMoiHetHan(t *testing.T) {
	cfg := cauHinh(t)
	cfg.InviteLife = 30 * time.Millisecond
	h := dungTram(t, cfg)
	ma, _ := layMa(t, h)
	time.Sleep(60 * time.Millisecond)
	if got := dungMa(h, nguoiLa, ma); got != 403 {
		t.Fatalf("mã hết hạn: trả %d, muốn 403", got)
	}
}

func TestTaoMaMoiThiMaCuHetDung(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	cu, _ := layMa(t, h)
	moi, _ := layMa(t, h)
	if got := dungMa(h, nguoiLa, cu); got != 403 {
		t.Fatalf("mã cũ: trả %d, muốn 403", got)
	}
	if got := dungMa(h, nguoiLa, moi); got != 200 {
		t.Fatalf("mã mới: trả %d, muốn 200", got)
	}
}

func TestDoanSaiNamLanThiHuyMa(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	ma, _ := layMa(t, h)
	for range 5 {
		if got := dungMa(h, nguoiLa, "sai-sai-sai-sai-sai-sai"); got != 403 {
			t.Fatalf("mã sai: trả %d, muốn 403", got)
		}
	}
	if got := dungMa(h, nguoiLa, ma); got != 403 {
		t.Fatalf("mã đúng sau 5 lần sai: trả %d, muốn 403", got)
	}
}

func TestMaDungCungKhongChoMayKhongRoChuVao(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	ma, _ := layMa(t, h)
	for ten, tu := range map[string]string{"Tailscale không biết là ai": khongRoAi, "thiết bị gắn tag, không có người dùng": mayTagLa} {
		if got := dungMa(h, tu, ma); got != 403 {
			t.Fatalf("%s: trả %d, muốn 403", ten, got)
		}
	}
	if got := dungMa(h, nguoiLa, ma); got != 200 {
		t.Fatalf("các lần bị từ chối trên không được làm mất mã: trả %d", got)
	}
}

func TestChuXemVaXoaKhach(t *testing.T) {
	cfg := cauHinh(t)
	h := dungTram(t, cfg)
	ma, _ := layMa(t, h)
	dungMa(h, nguoiLa, ma)

	h = dungTram(t, cfg) // khởi động lại vẫn nhớ khách
	muonMa(t, goi(h, nguoiLa, "GET", "/api/cameras", ""), 200, "khách sau khi trạm khởi động lại")
	w := goi(h, chu, "GET", "/api/guests", "")
	muonMa(t, w, 200, "chủ xem danh sách khách")
	var ds []string
	if err := json.Unmarshal(w.Body.Bytes(), &ds); err != nil || len(ds) != 1 || ds[0] != "la@example.com" {
		t.Fatalf("danh sách khách: %s (%v)", w.Body, err)
	}
	muonMa(t, goi(h, nguoiNha, "DELETE", "/api/guests/la@example.com", ""), 403, "người xem xoá khách")
	muonMa(t, goi(h, chu, "DELETE", "/api/guests/la@example.com", ""), 204, "chủ xoá khách")
	muonMa(t, goi(h, nguoiLa, "GET", "/api/cameras", ""), 403, "khách đã bị xoá")

	h = dungTram(t, cfg)
	muonMa(t, goi(h, nguoiLa, "GET", "/api/cameras", ""), 403, "khách đã xoá, sau khi khởi động lại")
}
