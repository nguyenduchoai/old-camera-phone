package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io/fs"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// Máy có NPU nhận người giúp máy yếu. Máy yếu vẫn tự canh chuyển động, tự ghi sự kiện và tự báo;
// nó chỉ gửi một ảnh nhỏ sang hỏi "có người không" và nhận lại một con số từ 0 tới 1.
//
//	máy giúp:       h.SetPersonFinder(f), h.Help("http://100.x.y.z", true), h.Helping("http://100.x.y.z")
//	máy được giúp:  h.AskHelper(jpeg), h.DropHelper(), LocalDriver.Helped(tên máy giúp; rỗng là không còn)
//
//	PUT, DELETE /api/helper   chủ nhận giúp hoặc thôi giúp máy đang được gọi tới
//	POST /api/person          chủ gửi JPEG, nhận {"score":0.61}; 503 là không giúp được lúc này

const (
	ipFold = "100.64.0.10"
	ipSan  = "100.64.0.20"
	ipHai  = "100.64.0.23" // một máy khoẻ khác của chủ
	ipKhac = "100.64.0.99" // không phải app Host
)

// ---- mạng Tailscale thu nhỏ ----

// mangRieng nối các máy theo địa chỉ Tailscale của chúng. Địa chỉ nào không có máy thì gọi không được, như mạng thật.
type mangRieng struct {
	mu  sync.Mutex
	noi map[string]string
}

func (m *mangRieng) gan(ip string, h http.Handler) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = r.Header.Get("X-Thu-Tu") + ":40000"
		r.Header.Del("X-Thu-Tu")
		h.ServeHTTP(w, r)
	}))
	m.mu.Lock()
	m.noi[ip+":80"] = srv.Listener.Addr().String()
	m.mu.Unlock()
	return srv
}

type goiTu struct {
	ip string
	tp *http.Transport
}

func (g goiTu) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Thu-Tu", g.ip)
	return g.tp.RoundTrip(r)
}

func (g goiTu) CloseIdleConnections() { g.tp.CloseIdleConnections() }

func (m *mangRieng) client(t *testing.T, ip string) *http.Client {
	tp := &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		m.mu.Lock()
		den, ok := m.noi[addr]
		m.mu.Unlock()
		if !ok {
			return nil, errors.New("không có máy nào ở " + addr)
		}
		return new(net.Dialer).DialContext(ctx, "tcp", den)
	}}
	t.Cleanup(tp.CloseIdleConnections)
	return &http.Client{Transport: goiTu{ip, tp}}
}

type mayNho struct {
	t    *testing.T
	ip   string
	mang *mangRieng
	cfg  Config
	tram *Hub
	h    http.Handler
	tat  func()

	hoi atomic.Int64 // số lần máy này bị hỏi có người không

	mu  sync.Mutex
	giu []string // những tên máy giúp mà app được báo
}

func moMayNho(t *testing.T, mang *mangRieng, ip string) *mayNho {
	t.Helper()
	m := &mayNho{t: t, ip: ip, mang: mang, cfg: cauHinh(t), tat: func() {}}
	m.cfg.Client = mang.client(t, ip)
	m.mo()
	t.Cleanup(func() { m.tat() })
	return m
}

func (m *mayNho) mo() {
	m.t.Helper()
	tram, err := New(m.cfg, danhBa{
		ipFold:        {NodeID: "nFold", NodeName: "fold-4", Login: "chu@example.com"},
		ipSan:         {NodeID: "nSan", NodeName: "san", Login: "chu@example.com"},
		ipHai:         {NodeID: "nHai", NodeName: "may-hai", Login: "chu@example.com"},
		"100.64.0.11": {NodeID: "nNha", Login: "nha@example.com"},
		"100.64.0.12": {NodeID: "nLa", Login: "la@example.com"},
		"100.64.0.21": {NodeID: "nCuTag", Tags: []string{"tag:camera"}},
	}, webrtc.NewAPI())
	if err != nil {
		m.t.Fatal(err)
	}
	if _, err := tram.OpenLocalCamera(m.ip, 0, LocalDriver{Keyframe: func() {}, Control: func(string, any) error { return nil }, Helped: func(ten string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.giu = append(m.giu, ten)
	}}); err != nil {
		m.t.Fatal(err)
	}
	m.tram, m.h = tram, tram.Handler()
	srv := m.mang.gan(m.ip, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/person" {
			m.hoi.Add(1)
		}
		m.h.ServeHTTP(w, r)
	}))
	m.tat = sync.OnceFunc(func() { srv.CloseClientConnections(); srv.Close(); tram.Close() })
}

func (m *mayNho) url() string { return "http://" + m.ip }

func (m *mayNho) duocBao() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.giu)
}

// aiGiup đòi app biết đúng máy nào đang giúp.
func (m *mayNho) aiGiup(ten, viec string) {
	m.t.Helper()
	cho(m.t, viec+": app biết máy giúp là "+ten, 5*time.Second, func() bool {
		ds := m.duocBao()
		return len(ds) > 0 && ds[len(ds)-1] == ten
	})
}

func (m *mayNho) luonThay(diem float64) {
	m.tram.SetPersonFinder(func([]byte) (float64, error) { return diem, nil })
}

func (m *mayNho) muonDiem(diem float64, viec string) {
	m.t.Helper()
	if d, err := m.tram.AskHelper([]byte(anhCo(m.t, 480, 270))); err != nil || d != diem {
		m.t.Fatalf("%s: nhận điểm %v (%v), muốn %v", viec, d, err, diem)
	}
}

func (m *mayNho) muonHong(viec string) {
	m.t.Helper()
	if d, err := m.tram.AskHelper([]byte(anhCo(m.t, 480, 270))); err == nil {
		m.t.Fatalf("%s: vẫn nhận điểm %v, muốn báo là không hỏi được", viec, d)
	}
}

func giup(t *testing.T, may, kia *mayNho, bat bool) {
	t.Helper()
	if err := may.tram.Help(kia.url(), bat); err != nil {
		t.Fatalf("%s giúp %s (%v): %v", may.ip, kia.ip, bat, err)
	}
}

func dangGiup(t *testing.T, may, kia *mayNho, muon bool) {
	t.Helper()
	if co, err := may.tram.Helping(kia.url()); err != nil || co != muon {
		t.Fatalf("%s đang giúp %s: %v (%v), muốn %v", may.ip, kia.ip, co, err, muon)
	}
}

func anhCo(t *testing.T, rong, cao int) string {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, rong, cao)), nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// anhNang là ảnh hợp lệ nhưng nặng hơn 200 KB.
func anhNang(t *testing.T) string {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 640, 640))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range im.Pix {
		im.Pix[i] = byte(r.Uint32())
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: 95}); err != nil || b.Len() <= 200<<10 {
		t.Fatalf("ảnh thử nặng %d byte (%v)", b.Len(), err)
	}
	return b.String()
}

func haiMay(t *testing.T) (fold, san *mayNho) {
	t.Helper()
	mang := &mangRieng{noi: map[string]string{}}
	return moMayNho(t, mang, ipFold), moMayNho(t, mang, ipSan)
}

// ---- bật, hỏi, tắt ----

func TestBamMotLanTrenMayGiupLaMayKiaHoiDuoc(t *testing.T) {
	fold, san := haiMay(t)
	var nhan atomic.Pointer[[]byte]
	fold.tram.SetPersonFinder(func(b []byte) (float64, error) { b = bytes.Clone(b); nhan.Store(&b); return 0.61, nil })

	san.muonHong("chưa ai giúp")
	dangGiup(t, fold, san, false)
	giup(t, fold, san, true)
	san.aiGiup("fold-4", "vừa bật")
	dangGiup(t, fold, san, true)

	anh := []byte(anhCo(t, 480, 270))
	if d, err := san.tram.AskHelper(anh); err != nil || d != 0.61 {
		t.Fatalf("hỏi máy giúp: %v, %v", d, err)
	}
	if b := nhan.Load(); b == nil || !bytes.Equal(*b, anh) {
		t.Fatal("ảnh tới máy giúp không giống ảnh đã gửi")
	}

	giup(t, fold, san, false)
	san.aiGiup("", "vừa tắt")
	dangGiup(t, fold, san, false)
	truoc := fold.hoi.Load()
	san.muonHong("đã thôi giúp")
	if fold.hoi.Load() != truoc {
		t.Fatal("đã thôi giúp mà ảnh vẫn được gửi sang")
	}
}

// Không thấy ai cũng là một câu trả lời, không phải là hỏng.
func TestDiemKhongVaMotLaTraLoiThat(t *testing.T) {
	fold, san := haiMay(t)
	giup(t, fold, san, true)
	for _, d := range []float64{0, 1} {
		fold.luonThay(d)
		san.muonDiem(d, "điểm ở hai đầu")
	}
}

func TestKhoiDongLaiVanNhoMayGiup(t *testing.T) {
	fold, san := haiMay(t)
	fold.luonThay(0.7)
	giup(t, fold, san, true)
	san.tat()
	san.mu.Lock()
	san.giu = nil
	san.mu.Unlock()
	san.mo()
	san.aiGiup("fold-4", "mở lại app")
	san.muonDiem(0.7, "mở lại app")
}

func TestMayDuocGiupTuBoDuoc(t *testing.T) {
	fold, san := haiMay(t)
	fold.luonThay(0.7)
	giup(t, fold, san, true)
	if err := san.tram.DropHelper(); err != nil {
		t.Fatal(err)
	}
	san.aiGiup("", "tự bỏ")
	dangGiup(t, fold, san, false)
	san.muonHong("đã tự bỏ")
}

func TestMayGiupSauThayMayTruoc(t *testing.T) {
	fold, san := haiMay(t)
	hai := moMayNho(t, fold.mang, ipHai)
	fold.luonThay(0.1)
	hai.luonThay(0.9)
	giup(t, fold, san, true)
	giup(t, hai, san, true)
	san.aiGiup("may-hai", "đổi máy giúp")
	dangGiup(t, fold, san, false)
	dangGiup(t, hai, san, true)
	san.muonDiem(0.9, "đổi máy giúp")
}

// ---- máy giúp trục trặc: phải biết ngay để còn tự nhận ----

func TestMayGiupTrucTracThiBaoHong(t *testing.T) {
	fold, san := haiMay(t)
	fold.luonThay(0.7)
	giup(t, fold, san, true)
	san.muonDiem(0.7, "lúc đầu")

	fold.tram.SetPersonFinder(nil)
	san.muonHong("máy giúp đang nóng hoặc đã tắt nhận người")
	fold.tram.SetPersonFinder(func([]byte) (float64, error) { return 0.9, errors.New("NPU từ chối") })
	san.muonHong("mô hình lỗi")
	for _, d := range []float64{-0.1, 1.1} {
		fold.luonThay(d)
		san.muonHong("điểm vô nghĩa")
	}
	fold.luonThay(0.7)
	san.muonDiem(0.7, "khoẻ lại")
	fold.tat()
	san.muonHong("máy giúp tắt hẳn")
}

func TestMayGiupTraBayThiCoiNhuKhongTraLoi(t *testing.T) {
	fold, san := haiMay(t)
	fold.luonThay(0.7)
	giup(t, fold, san, true)
	var lac atomic.Int64
	fold.mang.gan(ipKhac, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { lac.Add(1); w.Write([]byte(`{"score":0.9}`)) }))

	var tra atomic.Pointer[http.HandlerFunc]
	fold.mang.gan(ipFold, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*tra.Load())(w, r) }))
	san.cfg.Client.CloseIdleConnections()
	noi := func(ma int, s string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(ma); w.Write([]byte(s)) }
	}
	for viec, f := range map[string]http.HandlerFunc{
		"không phải JSON":      noi(200, "<html>"),
		"rỗng":                 noi(200, ""),
		"thiếu điểm":           noi(200, `{}`),
		"điểm null":            noi(200, `{"score":null}`),
		"điểm là chữ":          noi(200, `{"score":"0.9"}`),
		"điểm quá 1":           noi(200, `{"score":61}`),
		"điểm âm":              noi(200, `{"score":-1}`),
		"mã lỗi kèm điểm":      noi(500, `{"score":0.9}`),
		"câu trả lời khổng lồ": noi(200, `{"score":0.9,"x":"`+strings.Repeat("a", 4<<20)+`"}`),
		"đẩy sang máy khác": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://"+ipKhac+"/api/person", http.StatusTemporaryRedirect)
		},
	} {
		tra.Store(&f)
		san.muonHong(viec)
	}
	if lac.Load() != 0 {
		t.Fatal("ảnh trong nhà bị đẩy sang máy khác")
	}
	tot := noi(200, `{"score":0.9}`)
	tra.Store(&tot)
	san.muonDiem(0.9, "trả lời đúng") // nếu không thì các ca trên đỏ vì lý do khác
}

// Máy yếu canh 4 khung mỗi giây. Chờ lâu hơn nửa giây là lỡ khung sau.
func TestMayGiupKhongTraLoiThiKhongCho(t *testing.T) {
	fold, san := haiMay(t)
	tha := make(chan struct{})
	t.Cleanup(sync.OnceFunc(func() { close(tha) }))
	fold.tram.SetPersonFinder(func([]byte) (float64, error) { <-tha; return 0.9, nil })
	giup(t, fold, san, true)
	for range 2 {
		luc := time.Now()
		san.muonHong("máy giúp treo")
		if mat := time.Since(luc); mat > 700*time.Millisecond {
			t.Fatalf("chờ mất %s", mat)
		}
	}
}

func TestBatGiupMotNoiKhongPhaiAppHostThiBaoLoi(t *testing.T) {
	fold, _ := haiMay(t)
	var lac atomic.Int64
	fold.mang.gan("100.64.0.98", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { lac.Add(1) }))
	var tra atomic.Pointer[http.HandlerFunc]
	fold.mang.gan(ipKhac, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*tra.Load())(w, r) }))
	for viec, f := range map[string]http.HandlerFunc{
		"app Host bản cũ": http.NotFound,
		"máy kia từ chối": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "không", http.StatusForbidden) },
		"đẩy sang máy khác": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://100.64.0.98"+r.URL.Path, http.StatusTemporaryRedirect)
		},
	} {
		tra.Store(&f)
		if fold.tram.Help("http://"+ipKhac, true) == nil {
			t.Errorf("%s: bật giúp mà không báo lỗi", viec)
		}
		if co, err := fold.tram.Helping("http://" + ipKhac); co || err == nil {
			t.Errorf("%s: hỏi có đang giúp không thì nhận %v, %v; muốn báo lỗi", viec, co, err)
		}
	}
	if fold.tram.Help("http://100.64.0.97", true) == nil {
		t.Error("không có máy nào ở đó mà không báo lỗi")
	}
	if lac.Load() != 0 {
		t.Error("yêu cầu của chủ bị đẩy sang máy khác")
	}
}

// ---- quyền ----

func TestChiChuDuocNhanGiupHoacThoiGiup(t *testing.T) {
	fold, san := haiMay(t)
	fold.luonThay(0.7)
	giup(t, fold, san, true)
	dangKy(t, san.h, mayCuTag, "Máy web")
	duyet(t, san.h, "nCuTag")
	for ten, tu := range map[string]string{"người chỉ được xem": nguoiNha, "người lạ": nguoiLa, "camera đã duyệt": mayCuTag, "không rõ ai": khongRoAi} {
		muonMa(t, goi(san.h, tu, "PUT", "/api/helper", ""), http.StatusForbidden, ten+" nhận giúp")
		muonMa(t, goi(san.h, tu, "DELETE", "/api/helper", ""), http.StatusForbidden, ten+" bỏ máy giúp")
	}
	muonMa(t, goi(san.h, ipHai+":5000", "PUT", "/api/helper", "", "Origin", "https://trang-la.example", "Sec-Fetch-Site", "cross-site"), http.StatusForbidden, "trang web lạ mở trên máy của chủ")
	dangGiup(t, fold, san, true)
	san.muonDiem(0.7, "sau khi người khác thử phá")
}

// Địa chỉ nhận ảnh phải là chính máy đang gọi. Nghe theo nội dung gửi tới thì ảnh trong nhà có thể bị chỉ đi nơi khác.
func TestDiaChiMayGiupLayTuKetNoi(t *testing.T) {
	fold, san := haiMay(t)
	fold.luonThay(0.7)
	var lac atomic.Int64
	fold.mang.gan(ipKhac, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { lac.Add(1); w.Write([]byte(`{"score":0.9}`)) }))
	khac := "http://" + ipKhac
	goi(san.h, ipFold+":5000", "PUT", "/api/helper?url="+khac, `{"url":"`+khac+`","address":"`+ipKhac+`"}`, "X-Forwarded-For", ipKhac, "Content-Type", "application/json")
	san.tram.AskHelper([]byte(anhCo(t, 480, 270)))
	if lac.Load() != 0 {
		t.Fatal("ảnh bị gửi tới địa chỉ ghi trong yêu cầu")
	}
	giup(t, fold, san, true)
	san.muonDiem(0.7, "bật đúng cách")
}

func TestChiMayCuaChuDuocHoi(t *testing.T) {
	fold, _ := haiMay(t)
	var chay atomic.Int64
	fold.tram.SetPersonFinder(func([]byte) (float64, error) { chay.Add(1); return 0.7, nil })
	dangKy(t, fold.h, mayCuTag, "Máy web")
	duyet(t, fold.h, "nCuTag")
	a := anhCo(t, 480, 270)
	for ten, tu := range map[string]string{"người chỉ được xem": nguoiNha, "người lạ": nguoiLa, "camera đã duyệt": mayCuTag, "không rõ ai": khongRoAi} {
		muonMa(t, goi(fold.h, tu, "POST", "/api/person", a), http.StatusForbidden, ten)
	}
	muonMa(t, goi(fold.h, ipSan+":5000", "POST", "/api/person", a, "Origin", "https://trang-la.example", "Sec-Fetch-Site", "cross-site"), http.StatusForbidden, "trang web lạ")
	if chay.Load() != 0 {
		t.Fatal("mô hình đã chạy cho người không có quyền")
	}
	w := goi(fold.h, ipSan+":5000", "POST", "/api/person", a)
	muonMa(t, w, http.StatusOK, "máy của chủ")
	var tra struct{ Score *float64 }
	if err := json.Unmarshal(w.Body.Bytes(), &tra); err != nil || tra.Score == nil || *tra.Score != 0.7 {
		t.Fatalf("trả %q (%v)", w.Body.String(), err)
	}
}

// ---- giữ cho máy giúp khoẻ ----

func TestAnhLaThiKhongDuaVaoMoHinh(t *testing.T) {
	fold, _ := haiMay(t)
	var chay atomic.Int64
	fold.tram.SetPersonFinder(func([]byte) (float64, error) { chay.Add(1); return 0.7, nil })
	for _, c := range []struct {
		viec, anh string
		ma        int
	}{
		{"rỗng", "", 400},
		{"không phải ảnh", "xin chào", 400},
		{"quá rộng", anhCo(t, 8000, 8), 400},
		{"quá cao", anhCo(t, 8, 8000), 400},
		{"quá nặng", anhNang(t), 413},
	} {
		muonMa(t, goi(fold.h, ipSan+":5000", "POST", "/api/person", c.anh), c.ma, c.viec)
	}
	if chay.Load() != 0 {
		t.Fatal("ảnh hỏng hoặc quá lớn vẫn được đưa vào mô hình")
	}
	muonMa(t, goi(fold.h, ipSan+":5000", "POST", "/api/person", anhCo(t, 640, 480)), http.StatusOK, "ảnh vừa đúng mức")
}

// Một máy hỏi dồn không được chiếm hết lượt của máy khác.
func TestMoiMayChiMotAnhDangCho(t *testing.T) {
	fold, _ := haiMay(t)
	vao, tha := make(chan struct{}, 10), make(chan struct{})
	mo := sync.OnceFunc(func() { close(tha) })
	defer mo()
	fold.tram.SetPersonFinder(func([]byte) (float64, error) { vao <- struct{}{}; <-tha; return 0.7, nil })
	a := anhCo(t, 480, 270)
	xong := make(chan int, 2)
	hoi := func(tu string) { xong <- goi(fold.h, tu+":5000", "POST", "/api/person", a).Code }
	batDau := func(ai string) {
		t.Helper()
		select {
		case <-vao:
		case <-time.After(5 * time.Second):
			t.Fatal(ai + " không được nhận")
		}
	}
	go hoi(ipSan)
	batDau("ảnh đầu")
	lan2 := make(chan int, 1)
	go func() { lan2 <- goi(fold.h, ipSan+":6000", "POST", "/api/person", a).Code }()
	select {
	case ma := <-lan2:
		if ma != http.StatusServiceUnavailable {
			t.Fatalf("ảnh thứ hai của cùng máy: %d, muốn 503", ma)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ảnh thứ hai của cùng máy phải xếp hàng, muốn từ chối ngay")
	}
	go hoi(ipHai)
	batDau("máy khác")
	mo()
	for range 2 {
		if ma := <-xong; ma != http.StatusOK {
			t.Fatalf("ảnh đang chờ: %d", ma)
		}
	}
	muonMa(t, goi(fold.h, ipSan+":5000", "POST", "/api/person", a), http.StatusOK, "xong ảnh trước thì hỏi tiếp được")
}

// Máy giúp không giữ lại hình của máy khác, và không ghi sự kiện thay máy đó.
func TestMayGiupKhongGiuLaiAnh(t *testing.T) {
	fold, san := haiMay(t)
	fold.luonThay(0.9)
	giup(t, fold, san, true)
	tep := func() (ds []string) {
		filepath.WalkDir(fold.cfg.DataDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				ds = append(ds, p)
			}
			return nil
		})
		return ds
	}
	truoc := tep()
	for range 5 {
		san.muonDiem(0.9, "hỏi")
	}
	if sau := tep(); !slices.Equal(truoc, sau) {
		t.Fatalf("máy giúp có thêm tệp: %v, trước đó %v", sau, truoc)
	}
	if n := len(danhSachSuKien(t, fold.h, chu)) + len(danhSachSuKien(t, san.h, chu)); n != 0 {
		t.Fatalf("mới hỏi mà đã có %d sự kiện", n)
	}
}
