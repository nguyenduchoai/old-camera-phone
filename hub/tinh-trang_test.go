package hub

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Trạm báo trục trặc trên cùng đường GET /api/alerts với tin chuyển động, thành một khối riêng:
//
//	event: status
//	data: {"problems":[{"camera_id":…,"camera":…,"kind":…,"since":…,"battery":…,"temperature":…}]}
//	(dòng trống)
//
// Khối này là toàn bộ những gì đang trục trặc, rỗng là mọi thứ ổn. Nó không có dòng "id:": app Remote bản
// cũ bỏ qua khối thiếu id, còn mốc của tin chuyển động thì không bị xê dịch.

type khoi struct{ id, loai, data string }

// ngheTho mở đường báo và đưa ra từng khối đúng như trạm gửi.
func ngheTho(t *testing.T, h http.Handler, tu, moc string) <-chan khoi {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = tu
		h.ServeHTTP(w, r)
	}))
	dong := sync.OnceFunc(func() { srv.CloseClientConnections(); go srv.Close() })
	t.Cleanup(dong)
	req, _ := http.NewRequest("GET", srv.URL+"/api/alerts", nil)
	if moc != "" {
		req.Header.Set("Last-Event-ID", moc)
	}
	resp, err := (&http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 3 * time.Second}}).Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("mở đường báo: %v %v", resp, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	ra := make(chan khoi, 1000)
	go func() {
		defer close(ra)
		var k khoi
		for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
			ten, gia, _ := strings.Cut(sc.Text(), ":")
			gia = strings.TrimSpace(gia)
			switch {
			case ten == "id":
				k.id = gia
			case ten == "event":
				k.loai = gia
			case ten == "data":
				k.data = gia
			case sc.Text() == "" && k != khoi{}:
				ra <- k
				k = khoi{}
			}
		}
	}()
	return ra
}

func tinhTrangKe(t *testing.T, d <-chan khoi, viec string) []Problem {
	t.Helper()
	return tinhTrangTrong(t, d, 3*time.Second, viec)
}

// tinhTrangTrong chờ khối tình trạng kế tiếp trong hạn, bỏ qua tin chuyển động.
func tinhTrangTrong(t *testing.T, d <-chan khoi, han time.Duration, viec string) []Problem {
	t.Helper()
	het := time.After(han)
	for {
		select {
		case k, con := <-d:
			if !con {
				t.Fatalf("%s: đường báo bị đóng", viec)
			}
			if k.loai != "status" {
				continue
			}
			if k.id != "" {
				t.Fatalf("%s: khối tình trạng không được có id, nhận %+v", viec, k)
			}
			var v struct {
				Problems *[]Problem `json:"problems"`
			}
			if err := json.Unmarshal([]byte(k.data), &v); err != nil || v.Problems == nil {
				t.Fatalf("%s: khối tình trạng hỏng, muốn danh sách problems (rỗng cũng phải có): %q (%v)", viec, k.data, err)
			}
			return *v.Problems
		case <-het:
			t.Fatalf("%s: chờ %s trạm không gửi tình trạng", viec, han)
		}
	}
}

func khongCoTinhTrang(t *testing.T, d <-chan khoi, bao time.Duration, viec string) {
	t.Helper()
	het := time.After(bao)
	for {
		select {
		case k := <-d:
			if k.loai == "status" {
				t.Fatalf("%s: không được báo mà lại báo %s", viec, k.data)
			}
		case <-het:
			return
		}
	}
}

func loai(ds []Problem) []string {
	ra := []string{}
	for _, p := range ds {
		ra = append(ra, p.CameraID+" "+p.Kind)
	}
	slices.Sort(ra)
	return ra
}

func muonLoai(t *testing.T, ds []Problem, viec string, muon ...string) {
	t.Helper()
	slices.Sort(muon)
	if !slices.Equal(loai(ds), muon) {
		t.Fatalf("%s: đang báo %v, muốn %v", viec, loai(ds), muon)
	}
}

func moCameraMay(t *testing.T, tram *Hub, xin *atomic.Bool) *LocalCamera {
	t.Helper()
	c, err := tram.OpenLocalCamera("Cửa trước", 0, LocalDriver{Keyframe: func() { xin.Store(true) }, Control: func(string, any) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func dangQuay(quay bool) CameraState {
	return CameraState{Lens: "back", Zoom: 1, ZoomMax: 1, Quality: "medium", Capturing: quay}
}

var mayKhoe = PhoneHealth{Battery: 80, Plugged: true, Temperature: 35}

func TestVuaNoiLaBietNgayMoiThuOn(t *testing.T) {
	h, _, _ := tramGhi(t, nil)
	d := ngheTho(t, h, nguoiNha, "")
	if k := <-d; k.id == "" || k.loai != "" {
		t.Fatalf("khối đầu tiên vẫn phải là mốc của tin chuyển động, nhận %+v", k)
	}
	muonLoai(t, tinhTrangKe(t, d, "vừa nối"), "chưa có gì trục trặc")
}

func TestNongMayVaHetPinThiBaoNgay(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	var xin atomic.Bool
	c := moCameraMay(t, tram, &xin)
	quayTaiCho(t, c, &xin)
	d := ngheTho(t, h, chu, "")
	muonLoai(t, tinhTrangKe(t, d, "vừa nối"), "lúc máy khoẻ")

	luc := time.Now()
	if !c.SetHealth(PhoneHealth{Battery: 64, Temperature: 44.5, Problems: []string{ProblemHot, ProblemUnplugged}}) {
		t.Fatal("tin tình trạng đúng mà trạm không nhận")
	}
	ds := tinhTrangKe(t, d, "nóng và rút sạc")
	if tre := time.Since(luc); tre > time.Second {
		t.Fatalf("báo trễ %s, muốn dưới 1 giây", tre)
	}
	muonLoai(t, ds, "nóng và rút sạc", "host hot", "host unplugged")
	for _, p := range ds {
		if p.Camera != "Cửa trước" || p.Battery != 64 || p.Temperature != 44.5 || p.Since.Before(luc.Add(-time.Second)) || p.Since.After(time.Now()) {
			t.Fatalf("tin báo thiếu tên, pin, nhiệt độ hoặc giờ bắt đầu: %+v", p)
		}
	}

	// Nhiệt độ nhích từng chút thì không gửi lại, nếu không điện thoại xem phải thức cả đêm.
	for i := range 5 {
		c.SetHealth(PhoneHealth{Battery: 63 - i, Temperature: 44.6 + float64(i)/10, Problems: []string{ProblemUnplugged, ProblemHot}})
	}
	khongCoTinhTrang(t, d, 500*time.Millisecond, "vẫn chừng đó trục trặc")

	c.SetHealth(PhoneHealth{Battery: 60, Plugged: true, Temperature: 44, Problems: []string{ProblemHot}})
	con := tinhTrangKe(t, d, "cắm sạc lại")
	muonLoai(t, con, "cắm sạc lại", "host hot")
	nong := ds[slices.IndexFunc(ds, func(p Problem) bool { return p.Kind == ProblemHot })]
	if !con[0].Since.Equal(nong.Since) {
		t.Fatalf("máy nóng liên tục từ %s mà giờ bắt đầu bị dời tới %s", nong.Since, con[0].Since)
	}
	c.SetHealth(mayKhoe)
	muonLoai(t, tinhTrangKe(t, d, "máy nguội"), "máy nguội")
}

// Điện thoại xem mất mạng đúng lúc máy quay bị rút sạc: nối lại phải biết ngay.
func TestNoiMuonVanBietTrucTracDangCo(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	var xin atomic.Bool
	c := moCameraMay(t, tram, &xin)
	quayTaiCho(t, c, &xin)
	c.SetHealth(PhoneHealth{Battery: 15, Temperature: 30, Problems: []string{ProblemUnplugged, ProblemLowBattery}})
	muonLoai(t, tinhTrangKe(t, ngheTho(t, h, nguoiNha, "0"), "nối muộn"), "nối muộn", "host unplugged", "host low_battery")
}

func TestTinTinhTrangSaiThiBo(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	var xin atomic.Bool
	c := moCameraMay(t, tram, &xin)
	quayTaiCho(t, c, &xin)
	dung := PhoneHealth{Battery: 71, Plugged: true, Temperature: 36.5}
	if !c.SetHealth(dung) {
		t.Fatal("tin đúng mà trạm không nhận")
	}
	d := ngheTho(t, h, chu, "")
	tinhTrangKe(t, d, "vừa nối")
	for ten, sai := range map[string]PhoneHealth{
		"pin trên 100":            {Battery: 101, Temperature: 30},
		"pin âm":                  {Battery: -1, Temperature: 30},
		"nhiệt độ vô lý":          {Battery: 50, Temperature: 300},
		"trục trặc lạ":            {Battery: 50, Temperature: 30, Problems: []string{"<b>la</b>"}},
		"mất hình là trạm tự xét": {Battery: 50, Temperature: 30, Problems: []string{ProblemNoPicture}},
		"lặp":                     {Battery: 50, Temperature: 30, Problems: []string{ProblemHot, ProblemHot}},
	} {
		if c.SetHealth(sai) {
			t.Errorf("%s: trạm vẫn nhận", ten)
		}
	}
	khongCoTinhTrang(t, d, 300*time.Millisecond, "toàn tin sai")
	// Máy không cho biết nhiệt độ thì gửi 0, vẫn là tin đúng.
	if v := motCamera(t, h, nguoiNha, LocalCameraID).Health; v == nil || v.Battery != 71 || !v.Plugged || v.Temperature != 36.5 {
		t.Fatalf("danh sách camera phải giữ pin và nhiệt độ của tin đúng cuối cùng, nhận %+v", v)
	}
	if !c.SetHealth(PhoneHealth{Battery: 70, Plugged: true}) {
		t.Fatal("máy không cho biết nhiệt độ: trạm phải nhận")
	}
}

const choMatHinh = 1500 * time.Millisecond // đủ rộng để máy chạy test đang bận cũng không báo nhầm

func ngheMatHinh(c *Config) { c.PictureGrace = choMatHinh }

// hanMatHinh: trạm coi hình đã tắt khi quá liveWindow không có gói nào, rồi mới tính tới PictureGrace.
const hanMatHinh = liveWindow + choMatHinh + 4*time.Second

// quayTiep gửi hình lại sau một lúc đứt. Giờ của khung phải đi tiếp, như đồng hồ của máy ảnh thật.
func quayTiep(t *testing.T, c *LocalCamera) {
	t.Helper()
	hinh, het := docHinh(t, "160x120"), make(chan struct{})
	t.Cleanup(func() { close(het) })
	go func() {
		for i, at := 0, time.Hour; ; i, at = i+1, at+nhip {
			select {
			case <-het:
				return
			case <-time.After(nhip):
				c.WriteFrame(append([]byte{0, 0, 0, 1}, hinh[i%len(hinh)].hinh...), at)
			}
		}
	}()
}

func TestDangQuayMaMatHinhThiBaoVaCoHinhLaiThiThoi(t *testing.T) {
	h, _, tram := tramGhi(t, ngheMatHinh)
	var xin atomic.Bool
	c := moCameraMay(t, tram, &xin)
	c.SetState(dangQuay(true))
	_, dung := quayTaiCho(t, c, &xin)
	d := ngheTho(t, h, chu, "")
	muonLoai(t, tinhTrangKe(t, d, "vừa nối"), "đang có hình")
	khongCoTinhTrang(t, d, 2*choMatHinh, "hình vẫn đều")

	dung() // máy ảnh treo, hoặc app khác giành mất
	muonLoai(t, tinhTrangTrong(t, d, hanMatHinh, "máy ảnh treo"), "máy ảnh treo", "host no_picture")
	khongCoTinhTrang(t, d, time.Second, "đã báo rồi thì thôi")
	quayTiep(t, c)
	muonLoai(t, tinhTrangKe(t, d, "có hình lại"), "có hình lại")
}

// App Host bật lên nhưng không mở được máy ảnh: chưa từng có hình cũng phải báo.
func TestKhongMoDuocMayAnhThiBao(t *testing.T) {
	h, _, tram := tramGhi(t, ngheMatHinh)
	d := ngheTho(t, h, chu, "")
	muonLoai(t, tinhTrangKe(t, d, "vừa nối"), "chưa có camera")
	var xin atomic.Bool
	moCameraMay(t, tram, &xin)
	muonLoai(t, tinhTrangTrong(t, d, hanMatHinh, "không mở được máy ảnh"), "không mở được máy ảnh", "host no_picture")
}

// Người dùng tự tạm dừng, hoặc máy quá nóng nên tự dừng: đã biết lý do, không báo thêm là mất hình.
func TestTamDungQuayThiKhongBaoMatHinh(t *testing.T) {
	h, _, tram := tramGhi(t, ngheMatHinh)
	var xin atomic.Bool
	c := moCameraMay(t, tram, &xin)
	c.SetState(dangQuay(true))
	_, dung := quayTaiCho(t, c, &xin)
	d := ngheTho(t, h, chu, "")
	muonLoai(t, tinhTrangKe(t, d, "vừa nối"), "đang có hình")
	dung()
	c.SetState(dangQuay(false))
	khongCoTinhTrang(t, d, liveWindow+choMatHinh+time.Second, "đang tạm dừng")
	c.SetState(dangQuay(true)) // bật lại mà không ra hình
	muonLoai(t, tinhTrangTrong(t, d, hanMatHinh, "bật lại không ra hình"), "bật lại không ra hình", "host no_picture")
}

// Điện thoại quay bằng trình duyệt, nối vào trạm từ xa.
func TestCameraNoiTuXaRotMangThiBaoVaGoRaThiThoi(t *testing.T) {
	const choNoi = 5 * time.Second // máy nối từ xa mất vài giây bắt tay rồi mới có hình
	h, _, _ := tramGhi(t, func(c *Config) { c.PictureGrace = choNoi })
	id := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, id)
	d := ngheTho(t, h, chu, "")
	muonLoai(t, tinhTrangKe(t, d, "vừa nối"), "camera chưa nối lần nào")
	khongCoTinhTrang(t, d, choNoi+time.Second, "camera chưa nối lần nào từ lúc trạm chạy")
	m := moMayQuay(t, h, mayCu, "160x120")
	khongCoTinhTrang(t, d, choNoi+time.Second, "đang có hình")
	m.tat()
	ds := tinhTrangTrong(t, d, liveWindow+choNoi+4*time.Second, "camera rớt mạng")
	muonLoai(t, ds, "camera rớt mạng", id+" no_picture")
	if ds[0].Camera != "Sân" {
		t.Fatalf("thiếu tên camera: %+v", ds[0])
	}
	muonMa(t, goi(h, chu, "DELETE", "/api/cameras/"+id, ""), 204, "gỡ camera")
	muonLoai(t, tinhTrangKe(t, d, "gỡ camera"), "gỡ camera")
}

func TestTinhTrangKhongLamLoMocChuyenDong(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	var xin atomic.Bool
	c := moCameraMay(t, tram, &xin)
	quayTaiCho(t, c, &xin)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	d := nghe(t, h, chu, "", hanDocThat) // cách đọc của app Remote bản cũ
	moi := ngheTho(t, h, nguoiNha, "")
	tinhTrangKe(t, moi, "vừa nối")
	truoc := chuyenDong(t, h, mayCu, 1)
	c.SetHealth(PhoneHealth{Battery: 50, Temperature: 45, Problems: []string{ProblemHot}})
	muonLoai(t, tinhTrangKe(t, moi, "nóng"), "nóng", "host hot")
	d.nhanMa(t, append(truoc, chuyenDong(t, h, mayCu, 1)...), "trước và sau tin tình trạng")
	d.cat()
	lo := chuyenDong(t, h, mayCu, 2)
	nghe(t, h, chu, d.mocCuoi(), hanDocThat).nhanMa(t, lo, "nối lại sau tin tình trạng")
}

func TestMocChoMatHinhMacDinh(t *testing.T) {
	c := cauHinh(t)
	if c.PictureGrace < 15*time.Second || c.PictureGrace > 2*time.Minute {
		t.Fatalf("mặc định chờ %s: dưới 15 giây thì đổi ống kính cũng báo, quá 2 phút thì biết muộn", c.PictureGrace)
	}
	c.PictureGrace = 0
	if h, err := New(c, danhBa{}, rtcTaiCho()); err == nil {
		h.Close()
		t.Error("mức 0 phải bị từ chối")
	}
}
