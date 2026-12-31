package hub

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Máy camera tự chép đoạn có chuyển động vào thư viện ảnh của chính nó, để Google Photos trên máy đó đưa lên mạng.
// Trạm lo chọn lúc và cắt đoạn; app Android lo cất tệp vào thư viện ảnh.
//
//	SetGallery(&GalleryDriver{Save}) bật, gọi lại mỗi lần mở app; SetGallery(nil) là chủ tắt hẳn.
//	Save(tệp, tên camera, giờ có chuyển động) phải chép xong rồi mới trả về, vì trạm xoá tệp ngay sau đó.
//
// Các test này chủ yếu ngồi chờ hình nên chạy song song, không thì cả bộ thêm ba phút.
//
// Mỗi đoạn từ 5 giây trước tới GalleryAfter sau lúc có chuyển động. Save báo lỗi thì GalleryRetry sau thử lại.

type doanChep struct {
	camera string
	at     time.Time
	tep    []byte
	duong  string
}

// thuVienGia đóng vai app Android. Cửa thật mở tệp bằng bộ đọc MP4 của máy và chép từng đoạn một,
// nên bản giả coi tệp không đọc được hay hai lần chép chồng nhau là lỗi.
type thuVienGia struct {
	t      *testing.T
	oDia   string // app Android chỉ ghi được trong thư mục của nó, không có thư mục tạm chung
	mu     sync.Mutex
	xin    []doanChep // mọi lần trạm đưa tệp
	nhan   []doanChep // những lần đã chép xong
	dang   bool
	tuChoi func(d doanChep) bool
	ket    chan struct{} // khác nil: đứng lại tới khi kênh đóng
}

func batThuVien(t *testing.T, tram *Hub, cfg Config) *thuVienGia {
	g := &thuVienGia{t: t, oDia: cfg.DataDir}
	tram.SetGallery(g.cua())
	return g
}

func (g *thuVienGia) cua() *GalleryDriver { return &GalleryDriver{Save: g.save} }

func (g *thuVienGia) save(tep, camera string, at time.Time) error {
	b, err := os.ReadFile(tep)
	if err != nil {
		g.t.Errorf("trạm đưa tệp không mở được: %v", err)
		return err
	}
	if trong, err := filepath.Rel(g.oDia, tep); err != nil || strings.HasPrefix(trong, "..") {
		g.t.Errorf("tệp tạm nằm ngoài thư mục của app: %s", tep)
	}
	d := doanChep{camera, at, b, tep}
	g.mu.Lock()
	if g.dang {
		g.t.Error("hai đoạn chép chồng nhau")
	}
	g.dang = true
	g.xin = append(g.xin, d)
	ket, tuChoi := g.ket, g.tuChoi != nil && g.tuChoi(d)
	g.mu.Unlock()
	if ket != nil {
		<-ket
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dang = false
	if tuChoi {
		return errors.New("thư viện ảnh không nhận tệp")
	}
	g.nhan = append(g.nhan, d)
	return nil
}

func (g *thuVienGia) daXin() []doanChep { g.mu.Lock(); defer g.mu.Unlock(); return slices.Clone(g.xin) }
func (g *thuVienGia) daChep() []doanChep {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.nhan)
}

// cho đợi đủ n đoạn, rồi đợi thêm chút nữa để chắc không có đoạn thừa.
func (g *thuVienGia) cho(t *testing.T, n int, toiDa time.Duration, viec string) []doanChep {
	t.Helper()
	cho(t, viec, toiDa, func() bool { return len(g.daChep()) >= n })
	g.im(t, n, viec)
	return g.daChep()
}

func (g *thuVienGia) im(t *testing.T, n int, viec string) {
	t.Helper()
	time.Sleep(2 * time.Second)
	if co := len(g.daChep()); co != n {
		t.Fatalf("%s: thư viện có %d đoạn, muốn %d", viec, co, n)
	}
}

// chuyen báo một chuyển động như app Host làm, trả giờ trạm đã ghi cho sự kiện đó.
func (m *mayDanhSo) chuyen(t *testing.T, tram *Hub) time.Time {
	t.Helper()
	if err := m.c.Motion([]byte(anh(t))); err != nil {
		t.Fatal(err)
	}
	return danhSachSuKien(t, tram.Handler(), chu)[0].At
}

func chepNhanh(sau time.Duration) func(*Config) {
	return func(c *Config) { c.SegmentLength, c.GalleryAfter, c.GalleryRetry = time.Second, sau, time.Second }
}

func moLai(t *testing.T, cfg Config) *Hub {
	t.Helper()
	_, _, tram := tramGhi(t, func(c *Config) { *c = cfg })
	return tram
}

func muonLuc(t *testing.T, ds []doanChep, viec string, muon ...time.Time) {
	t.Helper()
	var co []string
	for _, d := range ds {
		co = append(co, gioNgan(d.at))
	}
	var can []string
	for _, l := range muon {
		can = append(can, gioNgan(l))
	}
	slices.Sort(co)
	slices.Sort(can)
	if !slices.Equal(co, can) {
		t.Fatalf("%s: đã chép các đoạn lúc %v, muốn %v", viec, co, can)
	}
}

// ---- tiêu chí ----

// Giữ nguyên mọi giá trị mặc định của app.
func TestCoChuyenDongThiDoanHinhVaoThuVien(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, nil)
	g := batThuVien(t, tram, cfg)
	m := quayDanhSo(t, tram, 90)
	time.Sleep(6 * time.Second)
	m.xin.Store(true) // có khung đầy đủ ngay trước chuyển động, đoạn vẫn phải lùi lại đủ 5 giây
	time.Sleep(time.Second)
	luc := m.chuyen(t, tram)
	d := g.cho(t, 1, 28*time.Second, "đoạn đầu tiên")[0]
	if d.camera != "Sân" || !d.at.Equal(luc) {
		t.Fatalf("đoạn mang tên %q lúc %s, muốn \"Sân\" lúc %s", d.camera, d.at, luc)
	}
	m.phaiPhu(t, docMP4(t, d.tep), luc.Add(-5*time.Second), luc.Add(20*time.Second), "đoạn trong thư viện")
	if !bytes.Contains(d.tep, turned(90, 160, 120)) {
		t.Fatal("đoạn phải giữ góc xoay của máy camera, nếu không mở ra bị nằm ngang")
	}
}

// Trạm đang giữ cả tuần hình: vừa bật mà chép hết lên Google là đầy tài khoản của chủ.
func TestChiChepTuLucBatTroDi(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	m := quayDanhSo(t, tram, 0)
	time.Sleep(1500 * time.Millisecond)
	m.chuyen(t, tram)
	g := batThuVien(t, tram, cfg)
	g.im(t, 0, "chuyển động trước lúc bật")
	luc := m.chuyen(t, tram)
	muonLuc(t, g.cho(t, 1, 6*time.Second, "chuyển động sau lúc bật"), "sau lúc bật", luc)
}

func TestTatThiThoiVaBatLaiKhongChepBu(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(1500*time.Millisecond))
	g := batThuVien(t, tram, cfg)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	m.chuyen(t, tram) // đang đợi đủ hình thì chủ tắt
	tram.SetGallery(nil)
	time.Sleep(3 * time.Second)
	m.chuyen(t, tram)
	tram.SetGallery(g.cua())
	g.im(t, 0, "chuyển động trong lúc tắt")
	luc := m.chuyen(t, tram)
	muonLuc(t, g.cho(t, 1, 6*time.Second, "bật lại"), "bật lại", luc)

	m.chuyen(t, tram)
	m.chet()
	tram.Close()
	sau := moLai(t, cfg)
	sau.SetGallery(nil) // mở app lên thì công tắc đang tắt
	sau.SetGallery(g.cua())
	time.Sleep(3 * time.Second) // quá hạn chép của chuyển động đó
	g.im(t, 1, "tắt qua một lần mở lại app")

	m = quayDanhSo(t, sau, 0)
	time.Sleep(time.Second)
	m.chuyen(t, sau)
	sau.SetGallery(nil)
	time.Sleep(time.Second)
	m.chet()
	sau.Close()
	g = batThuVien(t, moLai(t, cfg), cfg)
	time.Sleep(3 * time.Second)
	g.im(t, 0, "tắt rồi mở lại app, bật lên")
}

// Máy hết pin hay app bị Android tắt ngang ngay sau chuyển động: mở lại là phải chép nốt, và không chép lại đoạn cũ.
func TestTatNgangRoiMoLaiThiChepNot(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(3*time.Second))
	g := batThuVien(t, tram, cfg)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	m.chuyen(t, tram)
	g.cho(t, 1, 9*time.Second, "đoạn trước lúc tắt ngang")
	luc := m.chuyen(t, tram)
	time.Sleep(2200 * time.Millisecond)
	catNgang := time.Now()
	hai := cfg
	hai.DataDir = t.TempDir()
	if err := os.CopyFS(hai.DataDir, os.DirFS(cfg.DataDir)); err != nil {
		t.Fatal(err)
	}

	tram2 := moLai(t, hai)
	g2 := batThuVien(t, tram2, hai)
	ds := g2.cho(t, 1, 8*time.Second, "mở lại sau khi tắt ngang")
	muonLuc(t, ds, "mở lại sau khi tắt ngang", luc)
	if _, cuoi := m.khoang(t, docMP4(t, ds[0].tep), "đoạn bị cắt ngang"); cuoi.Before(catNgang.Add(-1700 * time.Millisecond)) {
		t.Fatalf("đoạn dừng ở %s, trong khi hình có tới %s", gioNgan(cuoi), gioNgan(catNgang))
	}
	tram2.Close()
	batThuVien(t, moLai(t, hai), hai).im(t, 0, "mở lại lần nữa")
}

func TestThuVienTuChoiThiThuLai(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	g := batThuVien(t, tram, cfg)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	hong := m.chuyen(t, tram)
	g.mu.Lock()
	g.tuChoi = func(d doanChep) bool { return d.at.Equal(hong) }
	g.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	sau := m.chuyen(t, tram)
	muonLuc(t, g.cho(t, 1, 7*time.Second, "đoạn sau không phải đợi đoạn hỏng"), "đoạn sau", sau)
	dem := func() (n int) {
		for _, d := range g.daXin() {
			if d.at.Equal(hong) {
				n++
			}
		}
		return n
	}
	truoc := dem()
	time.Sleep(4 * time.Second)
	if n := dem() - truoc; n < 2 || n > 5 {
		t.Fatalf("bốn giây thử lại %d lần, muốn mỗi giây chừng một lần", n)
	}
	g.mu.Lock()
	g.tuChoi = nil
	g.mu.Unlock()
	muonLuc(t, g.cho(t, 2, 4*time.Second, "thư viện nhận lại"), "thư viện nhận lại", hong, sau)
}

// Đang chép một đoạn thì chuyển động mới dồn lại phía sau.
func TestNhieuChuyenDongLienTiepKhongSotDoanNao(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	g := batThuVien(t, tram, cfg)
	tha := make(chan struct{})
	thaRa := sync.OnceFunc(func() { close(tha) })
	t.Cleanup(thaRa)
	g.mu.Lock()
	g.ket = tha
	g.mu.Unlock()
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	muon := []time.Time{m.chuyen(t, tram)}
	cho(t, "bắt đầu chép", 6*time.Second, func() bool { return len(g.daXin()) == 1 })
	for range 24 {
		muon = append(muon, m.chuyen(t, tram))
		time.Sleep(20 * time.Millisecond)
	}
	thaRa()
	muonLuc(t, g.cho(t, 25, 15*time.Second, "25 chuyển động liền nhau"), "25 chuyển động liền nhau", muon...)
}

// App gọi Motion từ luồng máy ảnh: kẹt ở đây là đứng hình trực tiếp.
func TestDangChepKhongLamNghenCamera(t *testing.T) {
	t.Parallel()
	h, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	g := batThuVien(t, tram, cfg)
	tha := make(chan struct{})
	thaRa := sync.OnceFunc(func() { close(tha) })
	t.Cleanup(thaRa)
	g.mu.Lock()
	g.ket = tha
	g.mu.Unlock()
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	mot := m.chuyen(t, tram)
	cho(t, "bắt đầu chép", 6*time.Second, func() bool { return len(g.daXin()) == 1 })
	dau := time.Now()
	hai := m.chuyen(t, tram)
	if mat := time.Since(dau); mat > 500*time.Millisecond {
		t.Fatalf("báo chuyển động mất %s trong lúc đang chép", mat)
	}
	time.Sleep(3 * time.Second)
	thaRa()
	muonLuc(t, g.cho(t, 2, 6*time.Second, "chép tiếp"), "chép tiếp", mot, hai)
	m.chet()
	var ca tepMP4
	for _, r := range choGhiXong(t, h) {
		ca.hinh = append(ca.hinh, taiDoan(t, h, r).hinh...)
	}
	m.khoang(t, ca, "các tệp ghi của trạm")
}

// Trạm còn ghi cho cả camera nối từ máy khác; mất máy này là mất hình của mọi camera.
func TestCameraNoiTuMayKhacCungDuocChep(t *testing.T) {
	t.Parallel()
	h, cfg, tram := tramGhi(t, chepNhanh(2*time.Second))
	duyet(t, h, dangKy(t, h, mayCu, "Bếp"))
	g := batThuVien(t, tram, cfg)
	moMayQuay(t, h, mayCu, "320x240")
	m := quayDanhSo(t, tram, 0)
	time.Sleep(2 * time.Second)
	chuyenDong(t, h, mayCu, 1)
	m.chuyen(t, tram)
	rong := map[string]int{}
	for _, d := range g.cho(t, 2, 9*time.Second, "hai camera") {
		rong[d.camera] = docMP4(t, d.tep).rong
	}
	if rong["Bếp"] != 320 || rong["Sân"] != 160 {
		t.Fatalf("hình rộng %v, muốn Bếp 320 và Sân 160: lẫn hình của nhau", rong)
	}
}

func TestCameraNgungQuayThiChepPhanDangCo(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, func(c *Config) {
		chepNhanh(4 * time.Second)(c)
		c.SegmentLength = time.Minute // tệp ghi dưới 1 giây thì trạm bỏ, đoạn ngắn quá sẽ mất khúc cuối
	})
	g := batThuVien(t, tram, cfg)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(1500 * time.Millisecond)
	mot := m.chuyen(t, tram)
	time.Sleep(700 * time.Millisecond)
	nghi := time.Now()
	m.sua(func() { m.nghi = true })
	ds := g.cho(t, 1, 12*time.Second, "camera ngừng quay giữa chừng")
	muonLuc(t, ds, "camera ngừng quay giữa chừng", mot)
	if _, cuoi := m.khoang(t, docMP4(t, ds[0].tep), "phần đang có"); cuoi.Before(nghi.Add(-lech)) {
		t.Fatalf("đoạn dừng ở %s, trong khi hình có tới %s", gioNgan(cuoi), gioNgan(nghi))
	}
	time.Sleep(max(0, time.Until(nghi.Add(7*time.Second)))) // quá 5 giây trước chuyển động kế là không còn hình nào
	m.chuyen(t, tram)
	time.Sleep(7 * time.Second)
	m.sua(func() { m.nghi, m.doi = false, true })
	time.Sleep(1500 * time.Millisecond)
	ba := m.chuyen(t, tram)
	muonLuc(t, g.cho(t, 2, 12*time.Second, "quay lại"), "chuyển động không có hình thì bỏ qua, không chặn đoạn sau", mot, ba)
	if n := len(g.daXin()); n != 2 {
		t.Fatalf("trạm đưa tệp %d lần, muốn 2", n)
	}
}

// Mỗi đoạn vài MB: tệp tạm sót lại thì vài tuần là đầy máy.
func TestKhongDeLaiTepTam(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	g := batThuVien(t, tram, cfg)
	tha := make(chan struct{})
	thaRa := sync.OnceFunc(func() { close(tha) })
	t.Cleanup(thaRa)
	lan := 0
	g.mu.Lock()
	g.ket = tha
	g.tuChoi = func(doanChep) bool { lan++; return lan == 1 }
	g.mu.Unlock()
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	m.chuyen(t, tram)
	cho(t, "bắt đầu chép", 6*time.Second, func() bool { return len(g.daXin()) == 1 })
	hai := cfg // máy tắt ngang đúng lúc đang chép
	hai.DataDir = t.TempDir()
	if err := os.CopyFS(hai.DataDir, os.DirFS(cfg.DataDir)); err != nil {
		t.Fatal(err)
	}
	thaRa()
	g.cho(t, 1, 5*time.Second, "bị từ chối một lần rồi được nhận")
	muonSach(t, cfg, "sau khi chép xong")
	for _, d := range g.daXin() {
		if _, err := os.Stat(d.duong); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("tệp tạm %s vẫn còn", d.duong)
		}
	}

	batThuVien(t, moLai(t, hai), hai).cho(t, 1, 5*time.Second, "mở lại")
	muonSach(t, hai, "mở lại sau khi tắt ngang lúc đang chép")
}

func muonSach(t *testing.T, cfg Config, viec string) {
	t.Helper()
	filepath.WalkDir(cfg.DataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if ten := filepath.Base(filepath.Dir(p)); d.IsDir() || ten == "recordings" || ten == "events" {
			return nil
		}
		if i, err := d.Info(); err == nil && i.Size() > 10<<10 {
			t.Fatalf("%s: còn sót %s nặng %d byte", viec, p, i.Size())
		}
		return nil
	})
}

// Sổ ghi nhớ hỏng thì mất nhiều nhất vài đoạn đang chờ, không được làm camera thôi quay.
func TestSoGhiNhoHongThiCameraVanChay(t *testing.T) {
	t.Parallel()
	_, cfg, tram := tramGhi(t, chepNhanh(time.Second))
	cu, _ := filepath.Glob(filepath.Join(cfg.DataDir, "*"))
	g := batThuVien(t, tram, cfg)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(time.Second)
	m.chuyen(t, tram)
	g.cho(t, 1, 6*time.Second, "trước khi hỏng")
	m.chet()
	tram.Close()
	moi, _ := filepath.Glob(filepath.Join(cfg.DataDir, "*"))
	so := 0
	for _, p := range moi {
		if i, err := os.Stat(p); err != nil || i.IsDir() || slices.Contains(cu, p) || filepath.Base(p) == "cameras.json" {
			continue
		}
		so++
		if err := os.WriteFile(p, []byte(`{"la`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if so == 0 {
		t.Fatal("trạm không ghi nhớ gì xuống đĩa thì tắt ngang là mất đoạn đang chờ")
	}
	sau := moLai(t, cfg)
	g = batThuVien(t, sau, cfg)
	g.im(t, 0, "không chép lại đoạn cũ")
	m = quayDanhSo(t, sau, 0)
	time.Sleep(time.Second)
	luc := m.chuyen(t, sau)
	muonLuc(t, g.cho(t, 1, 6*time.Second, "sau khi hỏng"), "sau khi hỏng", luc)
}

func TestThoiGianChepPhaiLonHonKhong(t *testing.T) {
	t.Parallel()
	for ten, sua := range map[string]func(*Config){
		"GalleryAfter 0":  func(c *Config) { c.GalleryAfter = 0 },
		"GalleryAfter âm": func(c *Config) { c.GalleryAfter = -time.Second },
		"GalleryRetry 0":  func(c *Config) { c.GalleryRetry = 0 },
	} {
		cfg := cauHinh(t)
		sua(&cfg)
		if h, err := New(cfg, danhBa{}, rtcTaiCho()); err == nil {
			h.Close()
			t.Errorf("%s: trạm vẫn chạy, phải báo khai sai", ten)
		}
	}
}
