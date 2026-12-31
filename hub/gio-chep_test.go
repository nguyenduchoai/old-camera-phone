package hub

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// Chủ chọn giờ cho máy camera tự chép vào thư viện ảnh, ví dụ chỉ ban đêm, để đỡ tốn dung lượng Google.
//
//	GalleryDriver.Wants(giờ có chuyển động) trả lời có chép không; nil là lúc nào cũng chép, như các test ở thu-vien_test.go.
//
// Trạm không biết lịch của chủ. Nó chỉ hỏi app, và phải hỏi đúng giờ có chuyển động, không phải giờ cắt đoạn.

func (g *thuVienGia) trongGio(gio func(at time.Time) bool) *GalleryDriver {
	return &GalleryDriver{Save: g.save, Wants: gio}
}

func khongBaoGio(time.Time) bool { return false }

func TestNgoaiGioThiKhongChepNhungVanGhiHinh(t *testing.T) {
	t.Parallel()
	h, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	g := &thuVienGia{t: t, oDia: cfg.DataDir}
	var hoi atomic.Int64
	tram.SetGallery(g.trongGio(func(at time.Time) bool { hoi.Store(at.UnixMilli()); return false }))
	m := quayDanhSo(t, tram, 0)
	time.Sleep(1500 * time.Millisecond)
	luc := m.chuyen(t, tram)
	time.Sleep(3 * time.Second)
	g.im(t, 0, "ngoài giờ chép")
	if n := len(g.daXin()); n != 0 {
		t.Fatalf("ngoài giờ mà trạm vẫn cắt và đưa tệp %d lần", n)
	}
	if hoi.Load() != luc.UnixMilli() {
		t.Fatalf("trạm hỏi giờ %d, muốn đúng giờ có chuyển động %d", hoi.Load(), luc.UnixMilli())
	}
	if ds := danhSachSuKien(t, h, chu); len(ds) != 1 || !ds[0].At.Equal(luc) {
		t.Fatalf("danh sách chuyển động có %v, muốn vẫn đủ một lần", ds)
	}
	w := goi(h, chu, "GET", hoiDoan(LocalCameraID, luc.Add(-time.Second), luc.Add(time.Second)), "")
	muonMa(t, w, http.StatusOK, "tải đoạn ghi ngoài giờ chép")
	m.khoang(t, docMP4(t, w.Body.Bytes()), "đoạn ghi ngoài giờ chép")
}

// Đoạn chỉ cắt được sau khi chuyển động đã qua một lúc, nên giờ cắt có thể rơi sang phía bên kia của mốc giờ.
func TestTinhTheoGioCoChuyenDong(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	g := &thuVienGia{t: t, oDia: cfg.DataDir}
	m := quayDanhSo(t, tram, 0)
	tu := time.Now().Add(1500 * time.Millisecond)
	den := tu.Add(6 * time.Second)
	tram.SetGallery(g.trongGio(func(at time.Time) bool { return !at.Before(tu) && at.Before(den) }))

	time.Sleep(time.Until(tu.Add(-300 * time.Millisecond)))
	m.chuyen(t, tram) // tới lúc cắt thì đã vào giờ
	time.Sleep(time.Until(den.Add(-300 * time.Millisecond)))
	trong := m.chuyen(t, tram) // tới lúc cắt thì đã hết giờ
	time.Sleep(time.Until(den.Add(300 * time.Millisecond)))
	m.chuyen(t, tram)
	time.Sleep(2 * time.Second)
	muonLuc(t, g.cho(t, 1, 6*time.Second, "ba chuyển động quanh giờ chép"), "ba chuyển động quanh giờ chép", trong)
}

// Vào giờ mà chép bù cả ngày thì đặt giờ cũng như không.
func TestVaoGioThiKhongChepBu(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	g := &thuVienGia{t: t, oDia: cfg.DataDir}
	tram.SetGallery(g.trongGio(khongBaoGio))
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	m.chuyen(t, tram)
	time.Sleep(500 * time.Millisecond)
	tram.SetGallery(g.cua()) // chủ đổi lại thành lúc nào cũng chép
	time.Sleep(4 * time.Second)
	g.im(t, 0, "chuyển động trước lúc đổi giờ")
	trong := m.chuyen(t, tram)
	muonLuc(t, g.cho(t, 1, 6*time.Second, "chuyển động sau lúc đổi giờ"), "sau lúc đổi giờ", trong)

	tram.SetGallery(g.trongGio(khongBaoGio))
	m.chuyen(t, tram)
	time.Sleep(500 * time.Millisecond)
	m.chet()
	tram.Close()
	g = batThuVien(t, moLai(t, cfg), cfg)
	time.Sleep(4 * time.Second)
	g.im(t, 0, "chuyển động ngoài giờ, sau khi mở lại app")
}

// Đoạn đã nhận chép thì phải chép cho xong: hình lúc trong giờ là hình chủ đã muốn giữ.
func TestDoiGioChiTinhChoChuyenDongSauDo(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(1500*time.Millisecond))
	g := batThuVien(t, tram, cfg)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	mot := m.chuyen(t, tram)
	time.Sleep(500 * time.Millisecond)
	tram.SetGallery(g.trongGio(khongBaoGio))
	m.chuyen(t, tram)
	time.Sleep(2 * time.Second)
	muonLuc(t, g.cho(t, 1, 6*time.Second, "đổi giờ lúc đoạn đang đợi"), "đổi giờ lúc đoạn đang đợi", mot)

	tram.SetGallery(g.cua())
	hai := m.chuyen(t, tram)
	time.Sleep(500 * time.Millisecond)
	m.chet()
	tram.Close()
	sau := moLai(t, cfg)
	g = &thuVienGia{t: t, oDia: cfg.DataDir}
	sau.SetGallery(g.trongGio(khongBaoGio))
	muonLuc(t, g.cho(t, 1, 8*time.Second, "mở lại app lúc đã hết giờ"), "mở lại app lúc đã hết giờ", hai)
}
