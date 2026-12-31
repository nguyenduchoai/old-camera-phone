package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Xem và chạm màn hình của điện thoại chạy Host. Vào được màn hình là vào được tin nhắn, mã OTP và
// mọi app trên máy, nên chặt hơn xem camera: chỉ chủ, và phải bật sẵn ngay trên điện thoại.
//
//	GET  /api/screen        {"on":true}                       điện thoại đã cho phép chưa
//	POST /api/screen/frame  → một ảnh JPEG; người xem cứ xin ảnh kế tiếp khi đã nhận xong ảnh trước
//	POST /api/screen/input  {"action":"tap","x":0.5,"y":0.25}
//	GET  /man-hinh          trang điều khiển
//
// Xin ảnh là POST: bộ chặn trang web lạ không xét GET.

const chamGiua = `{"action":"tap","x":0.5,"y":0.5}`

// manHinhGia đóng vai app trên điện thoại. Cửa thật (Android) huỷ thao tác đang làm dở và từ chối
// lần chụp chen ngang, nên bản giả coi hai việc cùng loại chồng nhau là lỗi.
type manHinhGia struct {
	t *testing.T

	mu       sync.Mutex
	viec     []string // thứ tự mọi thứ tới điện thoại: "chup", "bao:<ai>", "cham"
	nhan     []ScreenInput
	dangChup bool
	dangCham bool
	loi      error
	anh      []byte

	ketChup, ketCham chan struct{} // khác nil: việc đứng lại tới khi kênh đóng
	vaoChup, vaoCham chan struct{} // có tín hiệu mỗi khi việc bắt đầu
}

func batManHinh(t *testing.T, tram *Hub) *manHinhGia {
	m := &manHinhGia{t: t, anh: []byte("\xff\xd8anh-man-hinh\xff\xd9"), vaoChup: make(chan struct{}, 100), vaoCham: make(chan struct{}, 100)}
	tram.SetScreen(&ScreenDriver{Capture: m.chup, Input: m.cham, Watching: m.bao})
	return m
}

func (m *manHinhGia) chup() ([]byte, error) {
	m.mu.Lock()
	if m.dangChup {
		m.t.Error("hai lần chụp chồng nhau")
	}
	m.dangChup = true
	m.viec = append(m.viec, "chup")
	ket := m.ketChup
	m.mu.Unlock()
	m.vaoChup <- struct{}{}
	if ket != nil {
		<-ket
	} else {
		time.Sleep(20 * time.Millisecond) // đủ lâu để hai yêu cầu cùng lúc có dịp chồng nhau
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dangChup = false
	return m.anh, m.loi
}

func (m *manHinhGia) cham(v ScreenInput) error {
	m.mu.Lock()
	if m.dangCham {
		m.t.Error("hai thao tác chồng nhau")
	}
	m.dangCham = true
	m.viec = append(m.viec, "cham")
	m.nhan = append(m.nhan, v)
	ket := m.ketCham
	m.mu.Unlock()
	m.vaoCham <- struct{}{}
	if ket != nil {
		<-ket
	} else {
		time.Sleep(20 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dangCham = false
	return m.loi
}

func (m *manHinhGia) bao(ai string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.viec = append(m.viec, "bao:"+ai)
}

func (m *manHinhGia) cacViec() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.viec)
}
func (m *manHinhGia) daCham() []ScreenInput {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.nhan)
}

func (m *manHinhGia) chuaCoGi(t *testing.T, viec string) {
	t.Helper()
	time.Sleep(100 * time.Millisecond)
	if v := m.cacViec(); len(v) > 0 {
		t.Fatalf("%s: vẫn tới điện thoại: %v", viec, v)
	}
}

func vaoViec(t *testing.T, c chan struct{}, viec string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: sau 3 giây chưa tới điện thoại", viec)
	}
}

// tramManHinh giữ nguyên mặc định của app; doi để đổi riêng thứ một test cần.
func tramManHinh(t *testing.T, doi func(*Config)) (http.Handler, *Hub) {
	t.Helper()
	cfg := cauHinh(t)
	if doi != nil {
		doi(&cfg)
	}
	tram, err := New(cfg, danhBa{
		"100.64.0.10": {NodeID: "nChu", Login: "chu@example.com"},
		"100.64.0.11": {NodeID: "nNha", Login: "nha@example.com"},
		"100.64.0.12": {NodeID: "nLa", Login: "la@example.com"},
		"100.64.0.20": {NodeID: "nCu", Login: "chu@example.com"},
		"100.64.0.21": {NodeID: "nCuTag", Tags: []string{"tag:camera"}},
	}, rtcTaiCho())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tram.Close() })
	return tram.Handler(), tram
}

func xinAnh(h http.Handler, tu string, header ...string) *httptest.ResponseRecorder {
	return goi(h, tu, "POST", "/api/screen/frame", "", header...)
}

func thaoTac(h http.Handler, tu, body string, header ...string) *httptest.ResponseRecorder {
	return goi(h, tu, "POST", "/api/screen/input", body, header...)
}

// trongHan để trạm hỏng mà giữ yêu cầu mãi thì bộ test đỏ chứ không treo.
func trongHan(t *testing.T, viec string, f func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	xong := make(chan *httptest.ResponseRecorder, 1)
	go func() { xong <- f() }()
	select {
	case w := <-xong:
		return w
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: sau 3 giây trạm chưa trả lời", viec)
		return nil
	}
}

func dangBat(t *testing.T, h http.Handler) bool {
	t.Helper()
	w := goi(h, chu, "GET", "/api/screen", "")
	muonMa(t, w, http.StatusOK, "hỏi màn hình đã bật chưa")
	var v struct {
		On *bool `json:"on"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.On == nil {
		t.Fatalf("trả lời %q, muốn {\"on\":…}", w.Body.String())
	}
	return *v.On
}

func TestManHinhMacDinhTatVaKhongBatDuocTuXa(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	if _, err := tram.OpenLocalCamera("Fold 4", 0, LocalDriver{Keyframe: func() {}, Control: func(a string, _ any) error {
		t.Errorf("lệnh %q tới được điện thoại", a)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if dangBat(t, h) {
		t.Fatal("chưa ai bật trên điện thoại mà trạm nói đã bật")
	}
	muonMa(t, xinAnh(h, chu), http.StatusConflict, "chủ xem khi chưa bật")
	muonMa(t, thaoTac(h, chu, chamGiua), http.StatusConflict, "chủ chạm khi chưa bật")
	muonMa(t, dieuKhien(h, chu, LocalCameraID, `{"action":"screen","value":true}`), http.StatusBadRequest, "bật qua kênh lệnh camera")
	for _, method := range []string{"POST", "PUT", "PATCH"} {
		if w := goi(h, chu, method, "/api/screen", `{"on":true}`); w.Code < 400 {
			t.Fatalf("%s /api/screen trả %d: không được có đường bật từ xa", method, w.Code)
		}
	}
	if dangBat(t, h) {
		t.Fatal("đã bật được từ xa")
	}
	batManHinh(t, tram)
	if !dangBat(t, h) {
		t.Fatal("đã bật trên điện thoại mà trạm nói chưa")
	}
}

func TestChiChuDuocXemVaChamManHinh(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	duyet(t, h, dangKy(t, h, mayCuTag, "Bếp"))
	ma, _ := layMa(t, h)
	if got := dungMa(h, nguoiLa, ma); got != http.StatusOK {
		t.Fatalf("khách dùng mã mời: trả %d", got)
	}
	muonMa(t, goi(h, nguoiLa, "GET", "/api/cameras", ""), http.StatusOK, "khách xem camera")
	m := batManHinh(t, tram)
	for ten, tu := range map[string]string{
		"người nhà chỉ được xem camera": nguoiNha,
		"khách được mời xem camera":     nguoiLa,
		"thiết bị không rõ":             khongRoAi,
		"camera gắn tag":                mayCuTag,
		"camera dùng tài khoản của chủ": mayCu,
	} {
		muonMa(t, xinAnh(h, tu), http.StatusForbidden, ten+" xem màn hình")
		muonMa(t, thaoTac(h, tu, chamGiua), http.StatusForbidden, ten+" chạm màn hình")
		muonMa(t, goi(h, tu, "GET", "/api/screen", ""), http.StatusForbidden, ten+" hỏi màn hình")
		muonMa(t, goi(h, tu, "GET", "/man-hinh", ""), http.StatusForbidden, ten+" mở trang điều khiển")
	}
	la := []string{"Origin", "https://trang-la.example", "Sec-Fetch-Site", "cross-site"}
	muonMa(t, xinAnh(h, chu, la...), http.StatusForbidden, "trang web lạ trên máy của chủ xin ảnh")
	muonMa(t, thaoTac(h, chu, chamGiua, la...), http.StatusForbidden, "trang web lạ trên máy của chủ chạm")
	for _, duong := range []string{"/api/screen/frame", "/api/screen/input"} {
		if w := goi(h, chu, "GET", duong, ""); w.Code < 400 {
			t.Fatalf("GET %s trả %d: trang web lạ gọi được bằng thẻ ảnh", duong, w.Code)
		}
	}
	m.chuaCoGi(t, "mọi yêu cầu bị từ chối")

	muonMa(t, goi(h, chu, "GET", "/man-hinh", ""), http.StatusOK, "chủ mở trang điều khiển")
	muonMa(t, xinAnh(h, chu), http.StatusOK, "chủ xem")
	muonMa(t, thaoTac(h, chu, chamGiua), http.StatusOK, "chủ chạm")
}

// Máy của chủ bị đổi vai thành camera thì mất quyền ngay ở lần xin kế tiếp.
func TestMatQuyenThiAnhKeTiepBiChan(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	m := batManHinh(t, tram)
	id := dangKy(t, h, mayCu, "Sân")
	muonMa(t, xinAnh(h, mayCu), http.StatusOK, "còn là máy của chủ")
	duyet(t, h, id)
	truoc := len(m.cacViec())
	muonMa(t, xinAnh(h, mayCu), http.StatusForbidden, "đã thành camera")
	muonMa(t, thaoTac(h, mayCu, chamGiua), http.StatusForbidden, "đã thành camera, chạm")
	if v := m.cacViec(); len(v) != truoc {
		t.Fatalf("vẫn tới điện thoại: %v", v[truoc:])
	}
}

func TestChuThayDungAnhVaChiChupKhiCoNguoiXin(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	m := batManHinh(t, tram)
	m.chuaCoGi(t, "bật nhưng chưa ai xem")
	w := xinAnh(h, chu)
	muonMa(t, w, http.StatusOK, "chủ xin ảnh")
	if !bytes.Equal(w.Body.Bytes(), m.anh) || w.Header().Get("Content-Type") != "image/jpeg" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("nhận %q kiểu %q, lưu tạm %q", w.Body.String(), w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
	}
	time.Sleep(200 * time.Millisecond)
	so := 0
	for _, v := range m.cacViec() {
		if v == "chup" {
			so++
		}
	}
	if so != 1 {
		t.Fatalf("xin một ảnh mà điện thoại chụp %d lần", so)
	}
}

func TestThaoTacToiDungDienThoai(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	m := batManHinh(t, tram)
	chuDai := strings.Repeat("ệ", 500)
	var muon []ScreenInput
	for _, c := range []struct {
		body string
		v    ScreenInput
	}{
		{chamGiua, ScreenInput{Action: "tap", X: 0.5, Y: 0.5}},
		{`{"action":"tap","x":0,"y":1}`, ScreenInput{Action: "tap", Y: 1}}, // sát góc vẫn chạm được
		{`{"action":"hold","x":0.1,"y":0.2}`, ScreenInput{Action: "hold", X: 0.1, Y: 0.2}},
		{`{"action":"swipe","x":0.5,"y":0.9,"x2":0.5,"y2":0.1,"ms":300}`, ScreenInput{Action: "swipe", X: 0.5, Y: 0.9, X2: 0.5, Y2: 0.1, MS: 300}},
		{`{"action":"key","key":"back"}`, ScreenInput{Action: "key", Key: "back"}},
		{`{"action":"key","key":"home"}`, ScreenInput{Action: "key", Key: "home"}},
		{`{"action":"key","key":"recents"}`, ScreenInput{Action: "key", Key: "recents"}},
		{`{"action":"key","key":"enter"}`, ScreenInput{Action: "key", Key: "enter"}},
		{`{"action":"key","key":"delete"}`, ScreenInput{Action: "key", Key: "delete"}},
		{`{"action":"key","key":"wake"}`, ScreenInput{Action: "key", Key: "wake"}},
		{`{"action":"key","key":"lock"}`, ScreenInput{Action: "key", Key: "lock"}},
		{`{"action":"text","text":"Xin chào 😀"}`, ScreenInput{Action: "text", Text: "Xin chào 😀"}},
		{`{"action":"text","text":"` + chuDai + `"}`, ScreenInput{Action: "text", Text: chuDai}},
	} {
		muonMa(t, thaoTac(h, chu, c.body), http.StatusOK, c.body)
		muon = append(muon, c.v)
	}
	if co := m.daCham(); !slices.Equal(co, muon) {
		t.Fatalf("điện thoại nhận\n%+v\nmuốn\n%+v", co, muon)
	}
}

func TestThaoTacKhongHopLeKhongToiDienThoai(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	m := batManHinh(t, tram)
	for _, body := range []string{
		``, `{}`, `khong-phai-json`, `[]`, chamGiua + chamGiua,
		`{"action":"install","text":"https://trang-la.example/a.apk"}`,
		`{"action":"tap"}`, `{"action":"tap","x":0.5}`, `{"action":"tap","x":"0.5","y":0.5}`, `{"action":"tap","x":null,"y":0.5}`,
		`{"action":"tap","x":-0.01,"y":0.5}`, `{"action":"tap","x":0.5,"y":1.01}`,
		`{"action":"tap","x":0.5,"y":0.5,"text":"thừa"}`, `{"action":"tap","x":0.5,"y":0.5,"la":1}`,
		`{"action":"swipe","x":0.5,"y":0.5}`, `{"action":"swipe","x":0.5,"y":0.5,"x2":0.5,"y2":0.5}`,
		`{"action":"swipe","x":0,"y":0,"x2":2,"y2":1,"ms":300}`,
		`{"action":"swipe","x":0,"y":0,"x2":1,"y2":1,"ms":0}`, `{"action":"swipe","x":0,"y":0,"x2":1,"y2":1,"ms":60000}`,
		`{"action":"key"}`, `{"action":"key","key":"power"}`, `{"action":"key","key":"BACK"}`,
		`{"action":"text"}`, `{"action":"text","text":""}`, `{"action":"text","text":"a\u0000b"}`, `{"action":"text","text":"a\u001bb"}`,
		`{"action":"text","text":"` + strings.Repeat("ệ", 501) + `"}`,
	} {
		muonMa(t, thaoTac(h, chu, body), http.StatusBadRequest, "thao tác "+body)
	}
	m.chuaCoGi(t, "thao tác không hợp lệ")
}

func TestDienThoaiTuChoiThiChuThayLyDo(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	m := batManHinh(t, tram)
	m.loi = errors.New("app đang mở không cho chụp màn hình")
	for viec, w := range map[string]*httptest.ResponseRecorder{"xem": xinAnh(h, chu), "chạm": thaoTac(h, chu, chamGiua)} {
		muonMa(t, w, http.StatusUnprocessableEntity, viec)
		if !strings.Contains(w.Body.String(), "app đang mở không cho chụp màn hình") {
			t.Fatalf("%s: chủ phải thấy lý do, nhận %q", viec, w.Body.String())
		}
	}
}

// Điện thoại đứng máy rồi chạy lại: cú chạm đã báo hết giờ mà lúc đó mới thực hiện thì sẽ trúng
// một màn hình khác hẳn màn hình chủ đã thấy.
func TestThaoTacHetGioThiKhongLamMuon(t *testing.T) {
	h, tram := tramManHinh(t, func(c *Config) { c.ControlTimeout = 300 * time.Millisecond })
	m := batManHinh(t, tram)
	tha := make(chan struct{})
	m.ketCham = tha
	dau := make(chan *httptest.ResponseRecorder, 1)
	go func() { dau <- thaoTac(h, chu, `{"action":"key","key":"home"}`) }()
	vaoViec(t, m.vaoCham, "thao tác đầu")
	cham := func() *httptest.ResponseRecorder { return thaoTac(h, chu, chamGiua) }
	muonMa(t, trongHan(t, "thao tác đang chờ", cham), http.StatusGatewayTimeout, "thao tác đang chờ")
	muonMa(t, trongHan(t, "thao tác bị kẹt", func() *httptest.ResponseRecorder { return <-dau }), http.StatusGatewayTimeout, "thao tác bị kẹt")
	m.mu.Lock()
	m.ketCham = nil
	m.mu.Unlock()
	close(tha)
	time.Sleep(400 * time.Millisecond)
	if co := m.daCham(); len(co) != 1 {
		t.Fatalf("điện thoại chạy lại thì làm luôn thao tác đã hết giờ: %+v", co)
	}
	muonMa(t, thaoTac(h, chu, `{"action":"key","key":"back"}`), http.StatusOK, "thao tác mới sau khi điện thoại chạy lại")
}

func TestChupBiKetThiBaoHetGioRoiXemLaiDuoc(t *testing.T) {
	h, tram := tramManHinh(t, func(c *Config) { c.ControlTimeout = 300 * time.Millisecond })
	m := batManHinh(t, tram)
	tha := make(chan struct{})
	m.ketChup = tha
	xin := func() *httptest.ResponseRecorder { return xinAnh(h, chu) }
	muonMa(t, trongHan(t, "chụp kẹt", xin), http.StatusGatewayTimeout, "điện thoại không chụp xong")
	muonMa(t, trongHan(t, "xin tiếp", xin), http.StatusGatewayTimeout, "xin tiếp khi lần chụp trước còn kẹt") // bản giả báo lỗi nếu chụp chồng
	muonMa(t, trongHan(t, "chạm", func() *httptest.ResponseRecorder { return thaoTac(h, chu, chamGiua) }), http.StatusOK, "chụp kẹt vẫn chạm được")
	m.mu.Lock()
	m.ketChup = nil
	m.mu.Unlock()
	close(tha)
	cho(t, "xem lại được", 3*time.Second, func() bool { return xinAnh(h, chu).Code == http.StatusOK })
}

func TestHaiMayCuaChuCungVaoThiKhongChongViec(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	batManHinh(t, tram)
	dangKy(t, h, mayCu, "Sân") // chưa duyệt làm camera nên vẫn là máy của chủ
	var wg sync.WaitGroup
	for _, tu := range []string{chu, mayCu, chu, mayCu} {
		wg.Go(func() {
			for range 5 {
				if c := xinAnh(h, tu).Code; c != http.StatusOK {
					t.Errorf("%s xem: trả %d", tu, c)
				}
			}
		})
		wg.Go(func() {
			for range 5 {
				if c := thaoTac(h, tu, chamGiua).Code; c != http.StatusOK {
					t.Errorf("%s chạm: trả %d", tu, c)
				}
			}
		})
	}
	wg.Wait()
}

func TestTatTrenDienThoaiThiDungNgay(t *testing.T) {
	h, tram := tramManHinh(t, nil)
	m := batManHinh(t, tram)
	thaChup, thaCham := make(chan struct{}), make(chan struct{})
	m.ketChup, m.ketCham = thaChup, thaCham
	anh, xepHang := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() { anh <- xinAnh(h, chu) }()
	go thaoTac(h, chu, `{"action":"key","key":"home"}`)
	vaoViec(t, m.vaoChup, "chụp")
	vaoViec(t, m.vaoCham, "thao tác đầu")
	go func() { xepHang <- thaoTac(h, chu, chamGiua) }() // đang xếp hàng sau thao tác đầu
	time.Sleep(100 * time.Millisecond)

	tram.SetScreen(nil)
	close(thaChup)
	close(thaCham)
	if w := trongHan(t, "ảnh đang chụp dở", func() *httptest.ResponseRecorder { return <-anh }); w.Code != http.StatusConflict || bytes.Contains(w.Body.Bytes(), m.anh) {
		t.Fatalf("ảnh chụp dở lúc tắt: trả %d, muốn 409 và không kèm ảnh", w.Code)
	}
	muonMa(t, trongHan(t, "thao tác xếp hàng", func() *httptest.ResponseRecorder { return <-xepHang }), http.StatusConflict, "thao tác đang xếp hàng lúc tắt")
	if co := m.daCham(); len(co) != 1 {
		t.Fatalf("đã tắt mà vẫn làm thao tác đang xếp hàng: %+v", co)
	}
	muonMa(t, xinAnh(h, chu), http.StatusConflict, "xem sau khi tắt")
	muonMa(t, thaoTac(h, chu, chamGiua), http.StatusConflict, "chạm sau khi tắt")
	if dangBat(t, h) {
		t.Fatal("đã tắt mà trạm nói còn bật")
	}
}

// Không ai được vào màn hình trong im lặng: điện thoại hiện tên người vào trước khi ảnh đầu tiên rời máy.
func TestDienThoaiBaoCoNguoiDangVao(t *testing.T) {
	const nghi = 400 * time.Millisecond
	for ten, vao := range map[string]func(http.Handler) int{
		"xem":               func(h http.Handler) int { return xinAnh(h, chu).Code },
		"chạm mà không xem": func(h http.Handler) int { return thaoTac(h, chu, chamGiua).Code },
	} {
		t.Run(ten, func(t *testing.T) {
			h, tram := tramManHinh(t, func(c *Config) { c.ScreenIdle = nghi })
			m := batManHinh(t, tram)
			muonMa(t, xinAnh(h, nguoiNha), http.StatusForbidden, "người nhà")
			m.chuaCoGi(t, "người không có quyền")
			for luc := time.Now(); time.Since(luc) < 2*nghi; time.Sleep(nghi / 10) {
				if c := vao(h); c != http.StatusOK {
					t.Fatalf("trả %d", c)
				}
			}
			v := m.cacViec()
			if v[0] != "bao:chu@example.com" {
				t.Fatalf("việc đầu tiên trên điện thoại là %q, muốn báo ai đang vào", v[0])
			}
			for _, x := range v[1:] {
				if strings.HasPrefix(x, "bao:") {
					t.Fatalf("vẫn đang vào mà điện thoại báo lại %q", x)
				}
			}
			cho(t, "thôi báo khi không còn ai", 3*time.Second, func() bool { v := m.cacViec(); return v[len(v)-1] == "bao:" })
			if c := vao(h); c != http.StatusOK {
				t.Fatalf("vào lại: trả %d", c)
			}
			if v := m.cacViec(); v[len(v)-2] != "bao:chu@example.com" {
				t.Fatalf("vào lại mà không báo: %v", v[len(v)-3:])
			}
		})
	}
}

func TestChuGoVaoKhongNamTrongNhatKy(t *testing.T) {
	var nhatKy bytes.Buffer
	log.SetOutput(&nhatKy)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	h, tram := tramManHinh(t, func(c *Config) { c.ControlTimeout = 200 * time.Millisecond })
	m := batManHinh(t, tram)
	const biMat = "mat-khau-thu-nghiem"
	go_ := func(viec string, muon int) {
		t.Helper()
		w := trongHan(t, viec, func() *httptest.ResponseRecorder { return thaoTac(h, chu, `{"action":"text","text":"`+biMat+`"}`) })
		muonMa(t, w, muon, viec)
		if strings.Contains(w.Body.String(), biMat) {
			t.Fatalf("%s: chữ đã gõ nằm trong câu trả lời", viec)
		}
	}
	go_("gõ được", http.StatusOK)
	m.mu.Lock()
	m.loi = errors.New("không có ô nào đang gõ")
	m.mu.Unlock()
	go_("điện thoại từ chối", http.StatusUnprocessableEntity)
	tha := make(chan struct{})
	t.Cleanup(func() { close(tha) })
	m.mu.Lock()
	m.ketCham = tha
	m.mu.Unlock()
	go_("điện thoại kẹt", http.StatusGatewayTimeout)
	tram.SetScreen(nil)
	go_("đã tắt", http.StatusConflict)
	if strings.Contains(nhatKy.String(), biMat) {
		t.Fatal("chữ đã gõ nằm trong nhật ký của trạm")
	}
}
