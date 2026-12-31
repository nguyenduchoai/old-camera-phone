package hub

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Lấy một đoạn hình thành một tệp MP4 duy nhất, để cất ở điện thoại khác: mất máy camera thì hình vẫn còn.
//
//	GET /api/clip?camera=<mã>&from=<giờ>&to=<giờ>   chủ và người được xem
//
// Tệp mở đầu bằng khung đầy đủ gần nhất trước from, nên có thể dài hơn khoảng hỏi ở đầu
// (camera gửi khung đầy đủ cách nhau nhiều nhất chừng 10 giây).
// to nằm ở tương lai thì trạm gửi phần đã có ngay rồi gửi tiếp từng giây tới lúc đủ: nếu máy camera bị giật
// mất giữa chừng, phần đã gửi vẫn nằm trên điện thoại và vẫn phát được.

// mayDanhSo là camera trong app Host. Khung nào cũng mang số riêng, nên biết chắc từng khung trong tệp được quay lúc nào.
type mayDanhSo struct {
	c    *LocalCamera
	xin  atomic.Bool
	het  chan struct{}
	xong chan struct{}

	mu   sync.Mutex
	hinh []khung
	i    int
	doi  bool // vừa đổi cỡ, phải khai báo lại
	nghi bool
	gui  []khungGui
}

type khungGui struct {
	nal []byte
	luc time.Time
}

func quayDanhSo(t *testing.T, tram *Hub, goc int) *mayDanhSo {
	t.Helper()
	m := &mayDanhSo{hinh: docHinh(t, "160x120"), doi: true, het: make(chan struct{}), xong: make(chan struct{})}
	c, err := tram.OpenLocalCamera("Sân", goc, LocalDriver{Keyframe: func() { m.xin.Store(true) }, Control: func(string, any) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	m.c = c
	go func() {
		defer close(m.xong)
		tick := time.NewTicker(nhip)
		defer tick.Stop()
		dau := time.Now()
		for so := uint32(0); ; so++ {
			select {
			case <-m.het:
				return
			case <-tick.C:
			}
			m.mu.Lock()
			if m.nghi {
				m.mu.Unlock()
				continue
			}
			if m.xin.Swap(false) || m.doi {
				m.i = 0
			}
			if m.doi {
				khaiBao, _, _ := bytes.Cut(m.hinh[0].goi, append([]byte{0, 0, 0, 1}, m.hinh[0].hinh...))
				c.WriteFrame(khaiBao, time.Since(dau))
				m.doi = false
			}
			// Số nằm sau phần hình, bit cao luôn bật để không thành dấu ngắt giữa các NAL.
			nal := binary.BigEndian.AppendUint32(bytes.Clone(m.hinh[m.i%len(m.hinh)].hinh), 0x80808080|so&0x7f|so<<1&0x7f00|so<<2&0x7f0000)
			m.i++
			luc := time.Now()
			m.gui = append(m.gui, khungGui{nal, luc})
			m.mu.Unlock()
			c.WriteFrame(append([]byte{0, 0, 0, 1}, nal...), luc.Sub(dau))
		}
	}()
	t.Cleanup(m.chet)
	return m
}

func (m *mayDanhSo) sua(f func()) { m.mu.Lock(); defer m.mu.Unlock(); f() }

// chet: máy camera mất điện hoặc bị lấy đi, trạm nằm ở máy khác vẫn sống.
func (m *mayDanhSo) chet() {
	m.sua(func() {
		select {
		case <-m.het:
		default:
			close(m.het)
		}
	})
	<-m.xong
	m.c.Close()
}

// khoang trả giờ quay của khung đầu và khung cuối trong tệp, sau khi đòi tệp mở đầu bằng khung đầy đủ
// và các khung là một khúc liền: không mất, không lặp, không lẫn hình của ai khác.
func (m *mayDanhSo) khoang(t *testing.T, f tepMP4, viec string) (dau, cuoi time.Time) {
	t.Helper()
	if len(f.hinh) == 0 || f.hinh[0][0]&31 != 5 {
		t.Fatalf("%s: tệp %d khung không mở đầu bằng khung đầy đủ, xem sẽ vỡ hình", viec, len(f.hinh))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.gui {
		if !bytes.Equal(m.gui[k].nal, f.hinh[0]) {
			continue
		}
		for i, nal := range f.hinh {
			if k+i >= len(m.gui) || !bytes.Equal(m.gui[k+i].nal, nal) {
				t.Fatalf("%s: khung thứ %d trong tệp không phải khung quay kế tiếp: mất, lặp hoặc hỏng", viec, i)
			}
		}
		return m.gui[k].luc, m.gui[k+len(f.hinh)-1].luc
	}
	t.Fatalf("%s: khung đầu tệp không phải của camera này", viec)
	return
}

const lech = 250 * time.Millisecond // giờ trạm nhận khung trễ hơn giờ quay một chút

// phaiPhu đòi tệp chứa trọn khoảng hỏi, và không kéo dài quá mức cần.
func (m *mayDanhSo) phaiPhu(t *testing.T, f tepMP4, tu, den time.Time, viec string) {
	t.Helper()
	dau, cuoi := m.khoang(t, f, viec)
	if dau.After(tu.Add(lech)) || cuoi.Before(den.Add(-lech)) {
		t.Fatalf("%s: tệp từ %s tới %s, thiếu so với khoảng hỏi %s tới %s", viec, gioNgan(dau), gioNgan(cuoi), gioNgan(tu), gioNgan(den))
	}
	if cuoi.After(den.Add(2 * time.Second)) {
		t.Fatalf("%s: tệp kéo tới %s, thừa quá 2 giây sau %s", viec, gioNgan(cuoi), gioNgan(den))
	}
}

func gioNgan(t time.Time) string { return t.Format("05.000") }

func hoiDoan(cam string, tu, den time.Time) string {
	return "/api/clip?" + url.Values{"camera": {cam}, "from": {tu.Format(time.RFC3339Nano)}, "to": {den.Format(time.RFC3339Nano)}}.Encode()
}

func layDoan(t *testing.T, h http.Handler, tu string, duong, viec string) (tepMP4, *httptest.ResponseRecorder) {
	t.Helper()
	w := goi(h, tu, "GET", duong, "")
	muonMa(t, w, http.StatusOK, viec)
	if ct := w.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("%s: kiểu tệp %q, muốn video/mp4", viec, ct)
	}
	return docMP4(t, w.Body.Bytes()), w
}

// dangTai là một lượt tải qua máy chủ HTTP thật, đọc được phần đã về trong lúc trạm còn đang gửi.
type dangTai struct {
	het  chan struct{} // đóng khi hết đường, dù trọn vẹn hay đứt
	cat  func()        // máy xem bỏ đi
	mu   sync.Mutex
	ve   []byte
	loi  error // nil: trạm kết thúc tệp đàng hoàng
	xong time.Time
}

func (d *dangTai) daVe() []byte { d.mu.Lock(); defer d.mu.Unlock(); return bytes.Clone(d.ve) }

func taiDan(t *testing.T, h http.Handler, tu, duong string) *dangTai {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = tu
		h.ServeHTTP(w, r)
	}))
	srv.Config.ReadTimeout = hanDocThat
	srv.Start()
	dong := sync.OnceFunc(func() { srv.CloseClientConnections(); go srv.Close() })
	c := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 3 * time.Second}}
	resp, err := c.Get(srv.URL + duong)
	if err != nil {
		dong()
		t.Fatalf("xin đoạn đang xảy ra: %v (trạm phải gửi ngay phần đã có, không đợi đủ)", err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		dong()
		t.Fatalf("xin đoạn đang xảy ra: trả %d %s", resp.StatusCode, b)
	}
	d := &dangTai{het: make(chan struct{})}
	d.cat = sync.OnceFunc(func() { resp.Body.Close(); dong() })
	t.Cleanup(d.cat)
	go func() {
		defer close(d.het)
		b := make([]byte, 32<<10)
		for {
			n, err := resp.Body.Read(b)
			d.mu.Lock()
			d.ve = append(d.ve, b[:n]...)
			if err != nil {
				if err != io.EOF {
					d.loi = err
				}
				d.xong = time.Now()
				d.mu.Unlock()
				return
			}
			d.mu.Unlock()
		}
	}()
	return d
}

func (d *dangTai) phaiHet(t *testing.T, han time.Duration, viec string) {
	t.Helper()
	select {
	case <-d.het:
	case <-time.After(han):
		t.Fatalf("%s: sau %s trạm vẫn giữ đường tải", viec, han)
	}
}

type manh struct {
	so       uint32
	luc, dai uint64 // tính theo nhịp đồng hồ 90 kHz
}

func docManh(b []byte) (ds []manh) {
	for _, moof := range hop(b)["moof"] {
		traf := hop(hop(moof)["traf"][0])
		m := manh{so: binary.BigEndian.Uint32(hop(moof)["mfhd"][0][4:]), luc: binary.BigEndian.Uint64(traf["tfdt"][0][4:])}
		trun := traf["trun"][0]
		for n, p := int(binary.BigEndian.Uint32(trun[4:])), 12; n > 0; n, p = n-1, p+12 {
			m.dai += uint64(binary.BigEndian.Uint32(trun[p:]))
		}
		ds = append(ds, m)
	}
	return ds
}

// phatDuoc cắt bỏ khối cuối còn dở, như app sẽ làm khi đường tải đứt.
func phatDuoc(b []byte) []byte {
	tron := 0
	for p := 0; p+8 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[p:]))
		if n < 8 || p+n > len(b) {
			break
		}
		if ten := string(b[p+4 : p+8]); ten == "mdat" || ten == "moov" {
			tron = p + n
		}
		p += n
	}
	return b[:tron]
}

// ---- tiêu chí ----

func TestLayMotDoanVatQuaNhieuTepGhi(t *testing.T) {
	h, _, tram := tramGhi(t, motGiay)
	duyet(t, h, dangKy(t, h, mayCu, "Bếp"))
	khac := moMayQuay(t, h, mayCu, "320x240") // camera khác ghi cùng lúc không được lẫn vào
	m := quayDanhSo(t, tram, 90)
	moc := time.Now()
	time.Sleep(6 * time.Second)
	m.chet()
	khac.tat()
	if ds := choGhiXong(t, h); len(ds) < 6 {
		t.Fatalf("test cần nhiều tệp ghi, chỉ có %d", len(ds))
	}
	tu, den := moc.Add(2300*time.Millisecond), moc.Add(4600*time.Millisecond)
	f, w := layDoan(t, h, nguoiNha, hoiDoan(LocalCameraID, tu, den), "người nhà lấy đoạn")
	m.phaiPhu(t, f, tu, den, "đoạn giữa")
	dau, cuoi := m.khoang(t, f, "đoạn giữa")
	if dau.Before(tu.Add(-1500 * time.Millisecond)) {
		t.Fatalf("tệp bắt đầu sớm %s, trong khi khung đầy đủ có mỗi giây", tu.Sub(dau))
	}
	if that := cuoi.Sub(dau).Seconds() + nhip.Seconds(); f.giay < that-0.3 || f.giay > that+0.3 {
		t.Fatalf("tệp dài %.2f giây, hình trong đó dài %.2f giây", f.giay, that)
	}
	if !bytes.Contains(w.Body.Bytes(), turned(90, 160, 120)) || f.rong != 160 {
		t.Fatal("tệp phải giữ cỡ hình và góc xoay của máy camera, nếu không mở ra bị nằm ngang")
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("Content-Disposition %q: trình duyệt phải tải về chứ không mở ra xem", cd)
	}
}

// Tệp ghi thường dài một phút: hỏi vài giây ở giữa thì không được gửi luôn tới cuối tệp.
func TestDoanNamGiuaMotTepGhiThiDungDungLuc(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	m := quayDanhSo(t, tram, 0)
	moc := time.Now()
	time.Sleep(7 * time.Second)
	m.chet()
	if ds := choGhiXong(t, h); len(ds) != 1 {
		t.Fatalf("test cần một tệp ghi, có %d", len(ds))
	}
	tu, den := moc.Add(time.Second), moc.Add(2500*time.Millisecond)
	f, _ := layDoan(t, h, chu, hoiDoan(LocalCameraID, tu, den), "lấy đoạn giữa tệp")
	m.phaiPhu(t, f, tu, den, "đoạn giữa tệp")
}

// Tệp là MP4 phân mảnh: giờ của các mảnh phải nối nhau, nếu không trình phát sẽ nhảy lùi hoặc đứng ở chỗ sang tệp.
func TestGioTrongTepChayLienTuKhong(t *testing.T) {
	h, _, tram := tramGhi(t, motGiay)
	m := quayDanhSo(t, tram, 0)
	moc := time.Now()
	time.Sleep(4 * time.Second)
	m.chet()
	choGhiXong(t, h)
	_, w := layDoan(t, h, chu, hoiDoan(LocalCameraID, moc.Add(1500*time.Millisecond), moc.Add(3*time.Second)), "lấy đoạn")
	ds := docManh(w.Body.Bytes())
	if n := len(hop(w.Body.Bytes())["moov"]); n != 1 || len(ds) < 2 {
		t.Fatalf("muốn một phần đầu và vài mảnh, có %d và %d", n, len(ds))
	}
	muon, truoc := uint64(0), uint32(0)
	for i, m := range ds {
		if m.so <= truoc {
			t.Fatalf("mảnh %d mang số %d, phải lớn hơn mảnh trước (%d)", i, m.so, truoc)
		}
		if m.luc != muon {
			t.Fatalf("mảnh %d bắt đầu ở %.2f giây, muốn %.2f", i, float64(m.luc)/clockRate, float64(muon)/clockRate)
		}
		truoc, muon = m.so, m.luc+m.dai
	}
}

func TestDoanDangXayRaDuocGuiTungGiay(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(2500 * time.Millisecond)
	m.xin.Store(true) // có người vào xem thì camera gửi thêm một khung đầy đủ
	time.Sleep(2500 * time.Millisecond)
	luc := time.Now()
	tu, den := luc.Add(-time.Second), luc.Add(5*time.Second)
	d := taiDan(t, h, nguoiNha, hoiDoan(LocalCameraID, tu, den))
	// Bị giật mất máy ở giây thứ 3 thì điện thoại đã phải có hình tới khoảng giây thứ 1, và phát được.
	time.Sleep(3 * time.Second)
	_, cuoi := m.khoang(t, docMP4(t, phatDuoc(d.daVe())), "phần về được sau 3 giây")
	if cuoi.Before(luc.Add(time.Second)) {
		t.Fatalf("sau 3 giây mới có hình tới %s kể từ lúc hỏi: trạm giữ lại quá lâu", cuoi.Sub(luc))
	}
	select {
	case <-d.het:
		t.Fatal("trạm đóng tệp khi chưa tới giờ kết thúc")
	default:
	}
	d.phaiHet(t, 5*time.Second, "đã quá giờ kết thúc")
	if d.loi != nil {
		t.Fatalf("tệp đủ mà đường tải kết thúc bằng lỗi: %v", d.loi)
	}
	f := docMP4(t, d.daVe())
	m.phaiPhu(t, f, tu, den, "tải xong")
	// Có khung đầy đủ ở 1,5 giây trước lúc hỏi mà lại gửi từ đầu đoạn ghi thì phần cần nhất phải xếp hàng sau phần thừa.
	if dau, _ := m.khoang(t, f, "tải xong"); dau.Before(tu.Add(-2 * time.Second)) {
		t.Fatalf("tệp bắt đầu sớm %s so với lúc hỏi, muốn từ khung đầy đủ gần nhất", tu.Sub(dau))
	}
}

func TestDoanDangXayRaVanLienKhiSangTepGhiMoi(t *testing.T) {
	h, _, tram := tramGhi(t, motGiay)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(1500 * time.Millisecond)
	tu, den := time.Now().Add(-500*time.Millisecond), time.Now().Add(4*time.Second)
	d := taiDan(t, h, chu, hoiDoan(LocalCameraID, tu, den))
	d.phaiHet(t, 8*time.Second, "đã quá giờ kết thúc")
	m.phaiPhu(t, docMP4(t, d.daVe()), tu, den, "qua nhiều tệp ghi")
}

func TestCameraChetGiuaChungThiKetThucTepSom(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(2 * time.Second)
	luc := time.Now()
	d := taiDan(t, h, chu, hoiDoan(LocalCameraID, luc.Add(-time.Second), luc.Add(time.Minute)))
	time.Sleep(2 * time.Second)
	chet := time.Now()
	m.chet()
	d.phaiHet(t, 12*time.Second, "camera chết, không còn gì để gửi")
	if d.loi != nil {
		t.Fatalf("phải kết thúc đàng hoàng để điện thoại biết là đã lấy hết, nhận lỗi %v", d.loi)
	}
	m.phaiPhu(t, docMP4(t, d.daVe()), luc.Add(-time.Second), chet, "mọi hình trước lúc chết")
}

func TestQuaChoTamDungThiGioKhongLech(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	m := quayDanhSo(t, tram, 0)
	moc := time.Now()
	time.Sleep(2 * time.Second)
	m.sua(func() { m.nghi = true })
	time.Sleep(4 * time.Second)
	m.sua(func() { m.nghi, m.doi = false, true }) // bộ nén mở lại thì bắt đầu bằng khung đầy đủ
	time.Sleep(2 * time.Second)
	m.chet()
	if ds := choGhiXong(t, h); len(ds) != 2 {
		t.Fatalf("test cần 2 đoạn ghi, có %d", len(ds))
	}
	f, w := layDoan(t, h, chu, hoiDoan(LocalCameraID, moc.Add(500*time.Millisecond), moc.Add(9*time.Second)), "đoạn có chỗ nghỉ")
	dau, cuoi := m.khoang(t, f, "đoạn có chỗ nghỉ")
	// Chỗ nghỉ thì hình đứng yên đúng bấy lâu: dồn lại là mất dấu khoảng thời gian không quay.
	dai := 0.0
	for _, m := range docManh(w.Body.Bytes()) {
		dai = float64(m.luc+m.dai) / clockRate
	}
	if that := cuoi.Sub(dau).Seconds(); that < 7 || dai < that-0.5 || dai > that+0.5 {
		t.Fatalf("tệp dài %.1f giây, ngoài đời %.1f giây", dai, that)
	}
}

// Một tệp MP4 chỉ mang được một cỡ hình và một góc xoay.
func TestDoiHinhGiuaChungThiChiLayPhanCungKieu(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(2500 * time.Millisecond)
	doiCo := time.Now()
	to := docHinh(t, "320x240")
	m.sua(func() { m.hinh, m.doi = to, true })
	time.Sleep(2500 * time.Millisecond)
	doiGoc := time.Now()
	if err := m.c.SetRotation(90); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond)
	het := time.Now()
	m.chet()
	if ds := choGhiXong(t, h); len(ds) != 3 {
		t.Fatalf("test cần 3 đoạn ghi, có %d", len(ds))
	}
	for _, ca := range []struct {
		viec    string
		tu, den time.Time
		rong    int
		goc     []byte
	}{
		{"đầu", doiCo.Add(-1500 * time.Millisecond), doiCo, 160, turned(0, 160, 120)},
		{"sau khi đổi cỡ", doiCo.Add(800 * time.Millisecond), doiGoc, 320, turned(0, 320, 240)},
		{"sau khi xoay máy", doiGoc.Add(800 * time.Millisecond), het, 320, turned(90, 320, 240)},
	} {
		f, w := layDoan(t, h, chu, hoiDoan(LocalCameraID, ca.tu, het), ca.viec)
		if f.rong != ca.rong || !bytes.Contains(w.Body.Bytes(), ca.goc) {
			t.Fatalf("%s: tệp rộng %d, muốn %d và đúng góc xoay", ca.viec, f.rong, ca.rong)
		}
		dau, cuoi := m.khoang(t, f, ca.viec)
		if dau.After(ca.tu.Add(lech)) || cuoi.Before(ca.den.Add(-lech)) || cuoi.After(ca.den.Add(1200*time.Millisecond)) {
			t.Fatalf("%s: tệp từ %s tới %s, muốn từ %s tới khoảng %s", ca.viec, gioNgan(dau), gioNgan(cuoi), gioNgan(ca.tu), gioNgan(ca.den))
		}
	}
}

// Tệp ghi lúc mất điện có mảnh cuối dở dang; đoạn lấy ra không được mang theo phần hỏng đó.
func TestLayDoanTuTepGhiBiCatNgang(t *testing.T) {
	h, cfg, tram := tramGhi(t, nil)
	m := quayDanhSo(t, tram, 0)
	moc := time.Now()
	time.Sleep(4 * time.Second)
	sau := cfg
	sau.DataDir = t.TempDir()
	if err := os.CopyFS(sau.DataDir, os.DirFS(cfg.DataDir)); err != nil {
		t.Fatal(err)
	}
	m.chet()
	choGhiXong(t, h)
	tep, _ := filepath.Glob(filepath.Join(sau.DataDir, "recordings", "*.mp4"))
	if len(tep) != 1 {
		t.Fatalf("trên đĩa có %v, muốn một tệp", tep)
	}
	b, err := os.ReadFile(tep[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tep[0], b[:len(b)-20], 0o600); err != nil {
		t.Fatal(err)
	}
	f, w := layDoan(t, dungTram(t, sau), chu, hoiDoan(LocalCameraID, moc.Add(200*time.Millisecond), moc.Add(10*time.Second)), "sau mất điện")
	if tron := phatDuoc(w.Body.Bytes()); len(tron) != w.Body.Len() {
		t.Fatalf("tệp lấy ra còn %d byte dở dang ở cuối", w.Body.Len()-len(tron))
	}
	if dau, cuoi := m.khoang(t, f, "sau mất điện"); cuoi.Sub(dau) < 1500*time.Millisecond {
		t.Fatalf("chỉ cứu được %s hình trong khoảng 3 giây", cuoi.Sub(dau))
	}
}

func TestChiNguoiDuocXemMoiLayDoan(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	duyet(t, h, dangKy(t, h, mayCu, "Bếp"))
	m := quayDanhSo(t, tram, 0)
	moc := time.Now()
	time.Sleep(2 * time.Second)
	m.chet()
	choGhiXong(t, h)
	duong := hoiDoan(LocalCameraID, moc, moc.Add(2*time.Second))
	for _, tu := range []string{chu, nguoiNha} {
		layDoan(t, h, tu, duong, tu+" lấy đoạn")
	}
	for _, tu := range []string{mayCu, nguoiLa, khongRoAi} {
		muonMa(t, goi(h, tu, "GET", duong, ""), http.StatusForbidden, tu+" lấy đoạn")
	}
}

func TestHoiSaiHoacKhongCoHinh(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	m := quayDanhSo(t, tram, 0)
	moc := time.Now()
	time.Sleep(2 * time.Second)
	m.chet()
	choGhiXong(t, h)
	gio := func(d time.Duration) string { return url.QueryEscape(moc.Add(d).Format(time.RFC3339Nano)) }
	for q, muon := range map[string]int{
		"":                           400,
		"camera=host":                400,
		"camera=host&from=" + gio(0): 400,
		"camera=host&to=" + gio(0):   400,
		"from=" + gio(0) + "&to=" + gio(time.Second):                                  400,
		"camera=host&from=hom-qua&to=" + gio(time.Second):                             400,
		"camera=host&from=" + gio(time.Second) + "&to=" + gio(time.Second):            400,
		"camera=host&from=" + gio(time.Second) + "&to=" + gio(0):                      400,
		"camera=host&from=" + gio(0) + "&to=" + gio(5*time.Minute+time.Second):        400, // dài quá thì chiếm hết đường mạng của camera
		"camera=host&from=" + gio(0) + "&to=" + gio(5*time.Minute):                    200,
		"camera=host&from=" + gio(-time.Hour) + "&to=" + gio(-time.Hour+time.Minute):  404,
		"camera=la&from=" + gio(0) + "&to=" + gio(time.Second):                        404,
		"camera=..%2fhost&from=" + gio(0) + "&to=" + gio(time.Second):                 404,
		"camera=host&from=" + gio(time.Hour) + "&to=" + gio(time.Hour+20*time.Second): 404, // giờ máy xem chạy nhanh: không giữ đường cả tiếng
	} {
		luc := time.Now()
		w := goi(h, chu, "GET", "/api/clip?"+q, "")
		if w.Code != muon {
			t.Errorf("%s: trả %d, muốn %d", q, w.Code, muon)
		} else if muon != 200 && (time.Since(luc) > time.Second || strings.TrimSpace(w.Body.String()) == "" || strings.Contains(w.Body.String(), "page not found")) {
			t.Errorf("%s: phải trả lời ngay kèm lý do, nhận %q sau %s", q, w.Body, time.Since(luc))
		}
	}
}

func TestXoaKhachDangTaiThiCatNgay(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	quayDanhSo(t, tram, 0)
	ma, _ := layMa(t, h)
	dungMa(h, nguoiLa, ma)
	time.Sleep(2 * time.Second)
	duong := hoiDoan(LocalCameraID, time.Now().Add(-time.Second), time.Now().Add(time.Minute))
	khach, nha := taiDan(t, h, nguoiLa, duong), taiDan(t, h, nguoiNha, duong)
	muonMa(t, goi(h, chu, "DELETE", "/api/guests/la@example.com", ""), 204, "xoá khách")
	khach.phaiHet(t, 2*time.Second, "khách bị xoá")
	n := len(nha.daVe())
	cho(t, "người nhà vẫn nhận tiếp", 5*time.Second, func() bool { return len(nha.daVe()) > n })
}

func TestTatTramHoacMayXemBoDiThiKhongTreo(t *testing.T) {
	h, _, tram := tramGhi(t, nil)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(2 * time.Second)
	duong := hoiDoan(LocalCameraID, time.Now().Add(-time.Second), time.Now().Add(time.Minute))

	// Máy xem mất mạng: yêu cầu phải tự kết thúc, không thì mỗi lần rớt mạng để lại một việc chạy ngầm.
	xong := make(chan struct{})
	boDi := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { defer close(xong); h.ServeHTTP(w, r) })
	d := taiDan(t, boDi, chu, duong)
	time.Sleep(300 * time.Millisecond)
	d.cat()
	select {
	case <-xong:
	case <-time.After(4 * time.Second):
		t.Fatal("máy xem đã bỏ đi mà trạm vẫn giữ việc")
	}

	d = taiDan(t, h, chu, duong)
	time.Sleep(300 * time.Millisecond)
	tat := make(chan struct{})
	go func() { tram.Close(); close(tat) }()
	d.phaiHet(t, 3*time.Second, "tắt trạm")
	select {
	case <-tat:
	case <-time.After(5 * time.Second):
		t.Fatal("trạm treo khi tắt vì còn người tải")
	}
	m.khoang(t, docMP4(t, phatDuoc(d.daVe())), "phần đã về trước khi tắt")
}

// Chép hình cho điện thoại không được làm rơi khung của tệp đang ghi.
func TestNhieuMayTaiCungLucVanGhiDu(t *testing.T) {
	h, _, tram := tramGhi(t, motGiay)
	m := quayDanhSo(t, tram, 0)
	time.Sleep(1500 * time.Millisecond)
	tu, den := time.Now().Add(-500*time.Millisecond), time.Now().Add(3*time.Second)
	var ds []*dangTai
	for range 5 {
		ds = append(ds, taiDan(t, h, nguoiNha, hoiDoan(LocalCameraID, tu, den)))
	}
	for i, d := range ds {
		d.phaiHet(t, 8*time.Second, fmt.Sprintf("máy %d", i))
		m.phaiPhu(t, docMP4(t, d.daVe()), tu, den, fmt.Sprintf("máy %d", i))
	}
	m.chet()
	var ca tepMP4
	for _, r := range choGhiXong(t, h) {
		ca.hinh = append(ca.hinh, taiDoan(t, h, r).hinh...)
	}
	m.khoang(t, ca, "các tệp ghi của trạm")
}
