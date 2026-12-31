package hub

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Báo chuyển động về điện thoại, không qua máy chủ của ai: điện thoại mở sẵn một đường tới
// GET /api/alerts và trạm đẩy xuống khi có chuyện. Dạng text/event-stream:
//
//	id: <mã sự kiện>
//	data: {"id":…,"camera_id":…,"camera":"tên camera","at":…}
//	(dòng trống)
//
// Vừa nối xong trạm gửi một dòng "id:" không kèm data, là mốc để lần sau nối lại bằng header
// Last-Event-ID mà không sót, kể cả khi chưa có sự kiện nào. Dòng bắt đầu bằng ":" là nhịp giữ đường.

type tinBao struct {
	ID       string    `json:"id"`
	CameraID string    `json:"camera_id"`
	Camera   string    `json:"camera"`
	At       time.Time `json:"at"`
}

// duongBao đọc đường báo như app: gom từng khối, nhớ mốc cuối.
type duongBao struct {
	tin chan tinBao
	het chan struct{} // đóng khi trạm cắt đường
	cat func()        // máy xem mất mạng

	mu   sync.Mutex
	moc  []string // mọi mốc đã nhận, theo thứ tự
	nhip int
}

func (d *duongBao) cacMoc() []string { d.mu.Lock(); defer d.mu.Unlock(); return slices.Clone(d.moc) }
func (d *duongBao) mocCuoi() string  { m := d.cacMoc(); return m[len(m)-1] }
func (d *duongBao) soNhip() int      { d.mu.Lock(); defer d.mu.Unlock(); return d.nhip }

// nghe mở đường báo qua máy chủ HTTP thật, với hạn đọc như trạm thật dùng.
func nghe(t *testing.T, h http.Handler, tu, moc string, hanDoc time.Duration) *duongBao {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = tu
		h.ServeHTTP(w, r)
	}))
	srv.Config.ReadTimeout = hanDoc
	srv.Start()
	// Không chờ srv.Close: trạm hỏng mà giữ yêu cầu mãi thì bộ test phải đỏ chứ không treo.
	dong := sync.OnceFunc(func() { srv.CloseClientConnections(); go srv.Close() })
	req, _ := http.NewRequest("GET", srv.URL+"/api/alerts", nil)
	if moc != "" {
		req.Header.Set("Last-Event-ID", moc)
	}
	c := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 3 * time.Second}}
	resp, err := c.Do(req)
	if err != nil {
		dong()
		t.Fatalf("mở đường báo: %v (trạm phải trả lời ngay, không đợi tới lúc có chuyển động)", err)
	}
	if loai := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || !strings.HasPrefix(loai, "text/event-stream") {
		resp.Body.Close()
		dong()
		t.Fatalf("mở đường báo: trả %d, kiểu %q, muốn 200 text/event-stream", resp.StatusCode, loai)
	}
	d := &duongBao{tin: make(chan tinBao, 1000), het: make(chan struct{})}
	d.cat = sync.OnceFunc(func() { resp.Body.Close(); dong() })
	t.Cleanup(d.cat)
	coMoc := make(chan struct{})
	go func() {
		defer close(d.het)
		var ma, data string
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			dong := sc.Text()
			switch {
			case strings.HasPrefix(dong, ":"):
				d.mu.Lock()
				d.nhip++
				d.mu.Unlock()
			case strings.HasPrefix(dong, "id:"):
				ma = strings.TrimSpace(dong[3:])
			case strings.HasPrefix(dong, "data:"):
				data = dong[5:]
			case dong == "" && ma != "":
				d.mu.Lock()
				dau := len(d.moc) == 0
				d.moc = append(d.moc, ma)
				d.mu.Unlock()
				if data != "" {
					var x tinBao
					if err := json.Unmarshal([]byte(data), &x); err != nil || x.ID != ma {
						t.Errorf("tin báo hỏng: id %q, data %q (%v)", ma, data, err)
					}
					d.tin <- x
				}
				if dau {
					close(coMoc)
				}
				ma, data = "", ""
			}
		}
	}()
	select {
	case <-coMoc:
	case <-time.After(3 * time.Second):
		t.Fatal("nối xong 3 giây mà trạm chưa gửi mốc")
	}
	return d
}

func (d *duongBao) nhan(t *testing.T, viec string) tinBao {
	t.Helper()
	select {
	case x := <-d.tin:
		return x
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: chờ 3 giây không có tin báo", viec)
		return tinBao{}
	}
}

func (d *duongBao) imLang(t *testing.T, viec string) {
	t.Helper()
	select {
	case x := <-d.tin:
		t.Fatalf("%s: không được báo mà lại báo %+v", viec, x)
	case <-time.After(400 * time.Millisecond):
	}
}

func (d *duongBao) phaiHet(t *testing.T, viec string) {
	t.Helper()
	select {
	case <-d.het:
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: sau 3 giây đường báo vẫn mở", viec)
	}
}

const hanDocThat = 30 * time.Second // như máy chủ HTTP trong gói tram

// chuyenDong cho máy camera gửi n ảnh và trả mã các sự kiện theo thứ tự.
func chuyenDong(t *testing.T, h http.Handler, tu string, n int) (ma []string) {
	t.Helper()
	for range n {
		w := goi(h, tu, "POST", "/api/events", anh(t))
		muonMa(t, w, http.StatusCreated, "gửi chuyển động")
		var e Event
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		ma = append(ma, e.ID)
	}
	return ma
}

func (d *duongBao) nhanMa(t *testing.T, muon []string, viec string) {
	t.Helper()
	var co []string
	for range muon {
		co = append(co, d.nhan(t, viec).ID)
	}
	if !slices.Equal(co, muon) {
		t.Fatalf("%s: nhận %v, muốn %v", viec, co, muon)
	}
	d.imLang(t, viec+", sau tin cuối")
}

func TestCoChuyenDongThiBaoNgayKemTenCameraVaAnh(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	c, err := tram.OpenLocalCamera("Cửa trước", 0, LocalDriver{Keyframe: func() {}, Control: func(string, any) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	cuaChu, cuaNha := nghe(t, h, chu, "", hanDocThat), nghe(t, h, nguoiNha, "", hanDocThat)
	luc := time.Now()
	if err := c.Motion([]byte(anh(t))); err != nil { // đường app Host dùng
		t.Fatal(err)
	}
	for _, d := range []*duongBao{cuaChu, cuaNha} {
		x := d.nhan(t, "camera trong máy Host thấy chuyển động")
		if tre := time.Since(luc); tre > time.Second {
			t.Fatalf("báo trễ %s, muốn dưới 1 giây", tre)
		}
		if x.CameraID != LocalCameraID || x.Camera != "Cửa trước" || x.At.Before(luc.Add(-time.Second)) || x.At.After(time.Now()) {
			t.Fatalf("tin báo sai: %+v", x)
		}
		muonMa(t, goi(h, nguoiNha, "GET", "/api/events/"+x.ID+"/snapshot", ""), 200, "ảnh của tin báo")
	}
}

func TestMoiNoiLanDauThiKhongBaoChuyenCu(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	chuyenDong(t, h, mayCu, 3)
	for _, moc := range []string{"", "moc-la-khong-hieu"} {
		d := nghe(t, h, chu, moc, hanDocThat)
		d.imLang(t, "vừa nối với mốc "+moc)
		d.nhanMa(t, chuyenDong(t, h, mayCu, 1), "chuyển động mới")
	}
}

func TestMatMangRoiNoiLaiThiNhanDuPhanDaLo(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	d := nghe(t, h, chu, "", hanDocThat)
	d.nhanMa(t, chuyenDong(t, h, mayCu, 2), "lúc còn mạng")
	d.cat()
	d.phaiHet(t, "mất mạng")
	lo := chuyenDong(t, h, mayCu, 3)
	mocCu := d.mocCuoi()
	d = nghe(t, h, chu, mocCu, hanDocThat)
	d.nhanMa(t, lo, "phần đã lỡ, cũ trước mới sau, mỗi tin một lần")
	// Mốc phải đi theo từng tin. Nhảy ngay tới mốc mới nhất mà mạng rớt thêm lần nữa thì mất phần chưa gửi.
	if m := d.cacMoc(); !slices.Equal(m, append([]string{mocCu}, lo...)) && !slices.Equal(m, lo) {
		t.Fatalf("mốc sau khi nối lại: %v, muốn đi từ %s qua từng tin %v", m, mocCu, lo)
	}
	d.nhanMa(t, chuyenDong(t, h, mayCu, 1), "chuyển động sau khi nối lại")
}

// Đêm đầu tiên: chưa có sự kiện nào thì điện thoại mất mạng, rồi mới có người vào.
func TestMatMangTruocSuKienDauTienVanKhongSot(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	d := nghe(t, h, chu, "", hanDocThat)
	d.cat()
	lo := chuyenDong(t, h, mayCu, 1)
	nghe(t, h, chu, d.mocCuoi(), hanDocThat).nhanMa(t, lo, "sự kiện đầu tiên, xảy ra lúc mất mạng")
}

// Đi máy bay về thì chỉ cần biết những chuyện gần nhất; phần còn lại vẫn nằm trong danh sách sự kiện.
func TestLoQuaNhieuThiChiBaoHaiMuoiCaiMoiNhat(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	d := nghe(t, h, chu, "", hanDocThat)
	d.cat()
	lo := chuyenDong(t, h, mayCu, 25)
	nghe(t, h, chu, d.mocCuoi(), hanDocThat).nhanMa(t, lo[5:], "20 cái mới nhất")
}

// Tin nối tiếp nhau đúng lúc điện thoại đang nối lại: không sót, không lặp.
func TestNoiLaiDungLucDangCoChuyenDong(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	d := nghe(t, h, chu, "", hanDocThat)
	moc := d.mocCuoi()
	d.cat()
	var ma []string
	xong := make(chan struct{})
	go func() {
		defer close(xong)
		for range 15 {
			ma = append(ma, chuyenDong(t, h, mayCu, 1)...)
			time.Sleep(3 * time.Millisecond)
		}
	}()
	time.Sleep(15 * time.Millisecond)
	d = nghe(t, h, chu, moc, hanDocThat)
	<-xong
	d.nhanMa(t, ma, "15 chuyển động quanh lúc nối lại")
}

func TestAiDuocNhanBao(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	for _, tu := range []string{nguoiLa, khongRoAi, mayTagLa, mayCu} {
		muonMa(t, goi(h, tu, "GET", "/api/alerts", ""), 403, tu+" mở đường báo")
	}
	ma, _ := layMa(t, h)
	dungMa(h, nguoiLa, ma)
	d := nghe(t, h, nguoiLa, "", hanDocThat)
	d.nhanMa(t, chuyenDong(t, h, mayCu, 1), "khách đã được mời")
}

func TestXoaKhachThiThoiBaoNgay(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	ma, _ := layMa(t, h)
	dungMa(h, nguoiLa, ma)
	khach, nha := nghe(t, h, nguoiLa, "", hanDocThat), nghe(t, h, nguoiNha, "", hanDocThat)
	muonMa(t, goi(h, chu, "DELETE", "/api/guests/la@example.com", ""), 204, "xoá khách")
	khach.phaiHet(t, "khách bị xoá")
	nha.nhanMa(t, chuyenDong(t, h, mayCu, 1), "người nhà vẫn được báo")
	khach.imLang(t, "khách đã bị xoá")
}

// Máy chủ HTTP của trạm có hạn đọc 30 giây, còn đường báo phải mở cả đêm.
func TestDuongBaoSongQuaHanDocVaCoNhip(t *testing.T) {
	cfg := cauHinh(t)
	if cfg.AlertBeat <= 45*time.Second || cfg.AlertBeat > 3*time.Minute {
		t.Fatalf("nhịp mặc định %s: dưới 45 giây thì Tailscale không được nghỉ, quá 3 phút thì lâu mới biết mất đường", cfg.AlertBeat)
	}
	cfg.AlertBeat = 100 * time.Millisecond
	h := dungTram(t, cfg)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	d := nghe(t, h, chu, "", 300*time.Millisecond)
	time.Sleep(1200 * time.Millisecond)
	if n := d.soNhip(); n < 5 || n > 14 {
		t.Fatalf("1,2 giây với nhịp 0,1 giây mà nhận %d nhịp", n)
	}
	d.nhanMa(t, chuyenDong(t, h, mayCu, 1), "sau khi quá hạn đọc")
}

// mayXemKet là điện thoại rớt mạng giữa chừng: trạm ghi vào mà không ai nhận.
type mayXemKet struct {
	*httptest.ResponseRecorder
	tha chan struct{}
}

func (m mayXemKet) Write(b []byte) (int, error)       { <-m.tha; return len(b), nil }
func (m mayXemKet) WriteString(s string) (int, error) { <-m.tha; return len(s), nil }
func (m mayXemKet) Flush()                            {}

func TestMayXemKetKhongLamChamCamera(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	ket := mayXemKet{httptest.NewRecorder(), make(chan struct{})}
	xong := make(chan struct{})
	r := httptest.NewRequest("GET", "https://camera.example.ts.net/api/alerts", nil).WithContext(t.Context())
	r.RemoteAddr = nguoiNha
	go func() { defer close(xong); h.ServeHTTP(ket, r) }()
	select {
	case <-xong:
		t.Fatalf("đường báo đóng ngay, mã %d", ket.Code)
	case <-time.After(200 * time.Millisecond):
	}
	defer func() { close(ket.tha) }()

	d := nghe(t, h, chu, "", hanDocThat)
	var ma []string
	guiXong := make(chan struct{})
	go func() { defer close(guiXong); ma = chuyenDong(t, h, mayCu, 60) }()
	select {
	case <-guiXong:
	case <-time.After(5 * time.Second):
		t.Fatal("sau 5 giây camera chưa gửi xong 60 chuyển động vì một máy xem bị kẹt")
	}
	d.nhanMa(t, ma, "máy xem khác vẫn nhận đủ")
}

func TestTatTramThiDongDuongBao(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	d := nghe(t, h, chu, "", hanDocThat)
	xong := make(chan struct{})
	go func() { tram.Close(); close(xong) }()
	d.phaiHet(t, "tắt trạm")
	select {
	case <-xong:
	case <-time.After(3 * time.Second):
		t.Fatal("trạm treo khi tắt vì còn người nghe")
	}
}
