package hub

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// Màn nhiều camera trong app Host: máy nối màn hình lớn lấy hình thẳng từ các Host khác.
// Máy nào vẫn tự ghi hình của máy đó. Máy hiện hình không ghi hộ, không phát lại, không điều khiển.
//
//	h.OpenRemote("http://100.x.y.z", RemoteOut{...})
//
// Mỗi máy trong bộ test là một trạm thật, nói chuyện qua HTTP và WebRTC thật ngay trên máy chạy test.

const (
	hanCoHinh = 15 * time.Second // máy kia có lại thì chậm nhất chừng này phải tự có hình
	hanBiet   = 15 * time.Second // mất máy kia thì chậm nhất chừng này ô phải thôi ghi là đang có hình
)

// ---- máy có app Host ----

type mayHost struct {
	t       *testing.T
	ten     string
	rtc     *webrtc.API
	cfg     Config
	diaChi  string
	ai      atomic.Pointer[string] // máy này thấy người gọi tới là ai
	treo    atomic.Bool            // mạng mất im lặng: gọi vào không ai trả lời
	xin     atomic.Bool
	ngung   atomic.Bool // máy ảnh thôi gửi hình
	tram    *Hub
	h       http.Handler
	c       *LocalCamera
	dongCua func()

	mu  sync.Mutex
	gui []khungGui
	so  uint32
}

// batMay mở app Host. so là số của khung đầu tiên: mỗi máy một khoảng riêng, nên lẫn hình của nhau là biết ngay.
func batMay(t *testing.T, ten string, so uint32, rtc *webrtc.API) *mayHost {
	t.Helper()
	m := &mayHost{t: t, ten: ten, so: so, rtc: rtc, cfg: cauHinh(t), diaChi: "127.0.0.1:0", dongCua: func() {}}
	m.cfg.SegmentLength = 2 * time.Second // đủ ngắn để kịp sang đoạn mới, và trên mức 1 giây mà trạm bỏ vì quá ngắn
	m.goiLa(chu)
	m.moApp()
	t.Cleanup(m.tatApp)
	return m
}

func (m *mayHost) goiLa(ai string) { m.ai.Store(&ai) }
func (m *mayHost) url() string     { return "http://" + m.diaChi }

// moApp mở lại đúng địa chỉ và thư mục cũ, như khởi động lại điện thoại.
func (m *mayHost) moApp() {
	m.t.Helper()
	tram, err := New(m.cfg, danhBa{
		"100.64.0.10": {NodeID: "nChu", Login: "chu@example.com"},
		"100.64.0.11": {NodeID: "nNha", Login: "nha@example.com"},
		"100.64.0.12": {NodeID: "nLa", Login: "la@example.com"},
	}, m.rtc)
	if err != nil {
		m.t.Fatal(err)
	}
	c, err := tram.OpenLocalCamera(m.ten, 90, LocalDriver{Keyframe: func() { m.xin.Store(true) }, Control: func(string, any) error { return nil }})
	if err != nil {
		m.t.Fatal(err)
	}
	c.SetState(dangQuay(true))
	m.tram, m.c, m.h = tram, c, tram.Handler()

	cong, err := net.Listen("tcp", m.diaChi)
	if err != nil {
		m.t.Fatal(err)
	}
	m.diaChi = cong.Addr().String()
	h := m.h
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for m.treo.Load() && r.Context().Err() == nil {
			time.Sleep(10 * time.Millisecond)
		}
		r.RemoteAddr = *m.ai.Load()
		h.ServeHTTP(w, r)
	}))
	srv.Listener.Close()
	srv.Listener = cong
	srv.Config.ReadTimeout = hanDocThat
	srv.Start()

	het, xong := make(chan struct{}), make(chan struct{})
	go m.quay(c, het, xong)
	m.dongCua = sync.OnceFunc(func() {
		close(het)
		<-xong
		cong.Close()
		tram.Close()
		srv.CloseClientConnections()
		srv.Close()
	})
}

func (m *mayHost) tatApp() { m.dongCua() }

// quay gửi hình như bộ nén của Android: khai báo tới một lần, và chỉ có khung đầy đủ khi được xin.
func (m *mayHost) quay(c *LocalCamera, het, xong chan struct{}) {
	defer close(xong)
	hinh := docHinh(m.t, "160x120")
	khaiBao, _, _ := bytes.Cut(hinh[0].goi, append([]byte{0, 0, 0, 1}, hinh[0].hinh...))
	c.WriteFrame(khaiBao, 0)
	tick := time.NewTicker(nhip)
	defer tick.Stop()
	dau := time.Now()
	for i := 0; ; {
		select {
		case <-het:
			return
		case <-tick.C:
		}
		if m.ngung.Load() {
			continue
		}
		if m.xin.Swap(false) {
			i = 0
		}
		m.mu.Lock()
		so := m.so
		m.so++
		nal := binary.BigEndian.AppendUint32(bytes.Clone(hinh[i].hinh), 0x80808080|so&0x7f|so<<1&0x7f00|so<<2&0x7f0000)
		luc := time.Now()
		m.gui = append(m.gui, khungGui{nal, luc})
		m.mu.Unlock()
		if i++; i == len(hinh) {
			i = 1
		}
		c.WriteFrame(append([]byte{0, 0, 0, 1}, nal...), luc.Sub(dau))
	}
}

// viTri là thứ tự của một khung trong những khung máy này đã quay; -1 là khung hỏng hoặc của máy khác.
func (m *mayHost) viTri(nal []byte) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.IndexFunc(m.gui, func(g khungGui) bool { return bytes.Equal(g.nal, nal) })
}

func (m *mayHost) dangXem() int {
	m.tram.mu.Lock()
	s := m.tram.sessions[LocalCameraID]
	m.tram.mu.Unlock()
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.viewers)
}

// ghiDu đòi các đoạn máy này tự ghi nối lại thành một khúc liền dài ít nhất chừng đó, rồi tắt app.
func (m *mayHost) ghiDu(it time.Duration, viec string) {
	m.t.Helper()
	m.ngung.Store(true)
	m.c.Close()
	ds := choGhiXong(m.t, m.h)
	slices.SortFunc(ds, func(a, b Recording) int { return a.Start.Compare(b.Start) })
	truoc, n := -1, 0
	for _, d := range ds {
		if d.CameraID != LocalCameraID {
			m.t.Fatalf("%s: %s ghi cả hình của camera %q", viec, m.ten, d.CameraID)
		}
		for _, nal := range taiDoan(m.t, m.h, d).hinh {
			k := m.viTri(nal)
			if k < 0 || truoc >= 0 && k != truoc+1 {
				m.t.Fatalf("%s: %s ghi thiếu, lặp hoặc lẫn hình (khung %d tới sau khung %d)", viec, m.ten, k, truoc)
			}
			truoc = k
			n++
		}
	}
	if dai := time.Duration(n) * nhip; dai < it {
		m.t.Fatalf("%s: %s chỉ ghi được %s, muốn ít nhất %s", viec, m.ten, dai, it)
	}
}

// ---- mạng của máy nối màn hình lớn ----

// duongMang là cổng UDP duy nhất của máy, như trong app: mọi camera đều đi qua đây.
type duongMang struct {
	net.PacketConn
	dut   atomic.Bool  // mất mạng hẳn, không ai được báo
	boGoi atomic.Int64 // làm mất chừng này gói hình sắp tới
}

func (d *duongMang) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, a, err := d.PacketConn.ReadFrom(b)
		if err != nil {
			return n, a, err
		}
		// RTP mở đầu bằng hai bit 10; RTCP cũng vậy nhưng loại của nó nằm trong khoảng 64 tới 95.
		hinh := n > 12 && b[0]>>6 == 2 && (b[1]&0x7f < 64 || b[1]&0x7f > 95)
		if d.dut.Load() || hinh && d.boGoi.Load() > 0 && d.boGoi.Add(-1) >= 0 {
			continue
		}
		return n, a, nil
	}
}

func (d *duongMang) WriteTo(b []byte, a net.Addr) (int, error) {
	// 205 là lời xin gửi lại gói mất: chặn đi thì gói mất là mất thật.
	if d.dut.Load() || len(b) > 1 && b[0]>>6 == 2 && b[1] == 205 {
		return len(b), nil
	}
	return d.PacketConn.WriteTo(b, a)
}

// manLon là máy nối màn hình lớn: cũng là một app Host đang tự quay.
func manLon(t *testing.T) (*mayHost, *duongMang) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	d := &duongMang{PacketConn: conn}
	se := webrtc.SettingEngine{}
	se.SetICEUDPMux(webrtc.NewICEUDPMux(nil, d))
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	se.SetIncludeLoopbackCandidate(true)
	return batMay(t, "Fold 4", 0, webrtc.NewAPI(webrtc.WithSettingEngine(se))), d
}

// ---- một ô trên màn ----

type oHinh struct {
	t   *testing.T
	ten string
	r   *Remote

	cham atomic.Bool  // app nhận hình chậm, như lúc máy đang bận
	goi  atomic.Int64 // số lần app đang bị gọi dở

	mu     sync.Mutex
	khung  [][]byte
	tt     []RemoteState
	tin    []RemoteInfo
	dong   int
	loi    string
	daDong bool
}

func moO(t *testing.T, man, kia *mayHost) *oHinh {
	t.Helper()
	o := &oHinh{t: t, ten: kia.ten}
	nhan := func(f func()) {
		o.goi.Add(1)
		defer o.goi.Add(-1)
		if o.cham.Load() {
			time.Sleep(300 * time.Millisecond)
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.daDong {
			o.loi = "đã đóng ô mà app vẫn bị gọi"
		}
		f()
	}
	o.r = man.tram.OpenRemote(kia.url(), RemoteOut{
		Info:   func(i RemoteInfo) { nhan(func() { o.tin = append(o.tin, i) }) },
		State:  func(s RemoteState) { nhan(func() { o.tt = append(o.tt, s) }) },
		Motion: func() { nhan(func() { o.dong++ }) },
		Picture: func(b []byte, at time.Duration) {
			nhan(func() {
				if len(o.tin) == 0 && o.loi == "" {
					o.loi = "có hình trước khi biết phải xoay bao nhiêu độ"
				}
				o.khung = append(o.khung, bytes.Clone(b))
			})
		},
	})
	t.Cleanup(o.dongO)
	return o
}

func (o *oHinh) dongO() {
	o.r.Close()
	dang := o.goi.Load()
	o.mu.Lock()
	defer o.mu.Unlock()
	if dang > 0 { // app huỷ khung vẽ ngay sau Close, lúc này còn hình tới là app sập
		o.loi = "Close trả về khi app còn đang bị gọi"
	}
	o.daDong = true
}

func (o *oHinh) tinhTrang() RemoteState {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.tt) == 0 {
		return ""
	}
	return o.tt[len(o.tt)-1]
}

func (o *oHinh) tungGhi(s RemoteState) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Contains(o.tt, s)
}

func (o *oHinh) soKhung() int { o.mu.Lock(); defer o.mu.Unlock(); return len(o.khung) }
func (o *oHinh) soDong() int  { o.mu.Lock(); defer o.mu.Unlock(); return o.dong }
func (o *oHinh) tinCuoi() (i RemoteInfo) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.tin) > 0 {
		i = o.tin[len(o.tin)-1]
	}
	return i
}

func (o *oHinh) phaiLa(muon RemoteState, han time.Duration, viec string) {
	o.t.Helper()
	for het := time.Now().Add(han); o.tinhTrang() != muon; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(het) {
			o.t.Fatalf("%s: sau %s ô %s ghi %q, muốn %q", viec, han, o.ten, o.tinhTrang(), muon)
		}
	}
}

// coHinhMoi chờ thêm nửa giây hình nữa.
func (o *oHinh) coHinhMoi(han time.Duration, viec string) {
	o.t.Helper()
	n := o.soKhung()
	cho(o.t, viec, han, func() bool { return o.soKhung() >= n+10 })
	o.phaiLa(RemoteLive, 2*time.Second, viec)
}

// hinhDung đòi mọi khung đã nhận mở nén được và đúng là của máy kia: mở đầu bằng khung đầy đủ kèm khai báo,
// và hễ mất khung nào thì phải chờ tới khung đầy đủ kế tiếp, vì những khung ở giữa hiện lên sẽ vỡ hình.
// Trả về số chỗ bị mất khung.
func (o *oHinh) hinhDung(m *mayHost, viec string) (dut int) {
	o.t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.loi != "" {
		o.t.Fatalf("%s: ô %s: %s", viec, o.ten, o.loi)
	}
	if len(o.khung) == 0 {
		o.t.Fatalf("%s: ô %s không có hình nào", viec, o.ten)
	}
	truoc := -1
	for i, b := range o.khung {
		var loai []byte
		var hinh [][]byte
		eachNAL(b, func(nal []byte) {
			loai = append(loai, nal[0]&31)
			if l := nal[0] & 31; l == 1 || l == 5 {
				hinh = append(hinh, nal)
			}
		})
		if len(hinh) != 1 {
			o.t.Fatalf("%s: ô %s: lần gọi thứ %d đưa %d khung hình, muốn đúng một (khối %v)", viec, o.ten, i, len(hinh), loai)
		}
		k := m.viTri(hinh[0])
		if k < 0 {
			o.t.Fatalf("%s: ô %s: khung thứ %d bị hỏng hoặc là hình của máy khác", viec, o.ten, i)
		}
		dayDu := hinh[0][0]&31 == 5
		if dayDu && (slices.Index(loai, 7) < 0 || slices.Index(loai, 8) < 0 || slices.Index(loai, 7) > slices.Index(loai, 5)) {
			o.t.Fatalf("%s: ô %s: khung đầy đủ thiếu khai báo đứng trước, máy không mở nén được (khối %v)", viec, o.ten, loai)
		}
		if k <= truoc || k != truoc+1 && !dayDu {
			o.t.Fatalf("%s: ô %s: khung %d tới ngay sau khung %d mà không phải khung đầy đủ, hình sẽ vỡ", viec, o.ten, k, truoc)
		}
		if truoc >= 0 && k != truoc+1 {
			dut++
		}
		truoc = k
	}
	return dut
}

// ---- tiêu chí ----

func TestMayKhacLenHinhDungTenDungChieu(t *testing.T) {
	man, _ := manLon(t)
	san := batMay(t, "Sân", 100_000, rtcTaiCho())
	time.Sleep(time.Second) // máy kia quay từ trước, màn vào xem giữa chừng
	o := moO(t, man, san)
	o.coHinhMoi(3*time.Second, "vừa thêm máy là có hình")
	if i := o.tinCuoi(); i != (RemoteInfo{"Sân", 90}) {
		t.Fatalf("ô ghi %+v, muốn tên Sân và xoay 90 độ", i)
	}
	if err := san.c.SetRotation(270); err != nil {
		t.Fatal(err)
	}
	cho(t, "máy kia xoay lại thì ô xoay theo", 6*time.Second, func() bool { return o.tinCuoi().Rotation == 270 })

	// Bộ mở nén trên máy này hỏng giữa chừng thì phải xin được khung đầy đủ để làm lại.
	san.xin.Store(false)
	o.r.RequestKeyframe()
	dem := func() (n int) {
		o.mu.Lock()
		defer o.mu.Unlock()
		for _, b := range o.khung {
			eachNAL(b, func(nal []byte) {
				if nal[0]&31 == 5 {
					n++
				}
			})
		}
		return n
	}
	n := dem()
	cho(t, "xin thì có khung đầy đủ mới", 3*time.Second, func() bool { return dem() > n })
	o.hinhDung(san, "xem bình thường")
}

// Lời hứa chính của cách làm này: bật tắt màn lớn, kể cả tắt ngang, không đụng tới việc ghi hình ở máy nào.
func TestMayNaoVanTuGhiHinhMayDo(t *testing.T) {
	man, _ := manLon(t)
	san := batMay(t, "Sân", 100_000, rtcTaiCho())
	time.Sleep(time.Second)
	o := moO(t, man, san)
	o.coHinhMoi(5*time.Second, "xem lần đầu")
	o.dongO()
	o = moO(t, man, san)
	o.coHinhMoi(5*time.Second, "xem lần hai")
	time.Sleep(time.Second)

	// Người nhà được xem Fold 4 không vì thế mà thấy luôn những máy Fold 4 đang hiện.
	if w := goi(man.h, nguoiNha, "GET", "/api/cameras", ""); w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte("Sân")) {
		t.Fatalf("máy hiện hình phát lại camera của máy khác: %d %s", w.Code, w.Body)
	}
	if w := goi(man.h, chu, "GET", "/api/events", ""); w.Code != 200 {
		t.Fatalf("danh sách sự kiện: %d", w.Code)
	}
	man.ghiDu(2*time.Second, "vừa quay vừa hiện máy khác")
	man.tatApp()
	time.Sleep(1500 * time.Millisecond)
	san.ghiDu(4*time.Second, "màn lớn bật, tắt, rồi mất hẳn")
}

func TestNhieuMayCungLucKhongLanHinhNhau(t *testing.T) {
	man, _ := manLon(t)
	var may []*mayHost
	var o []*oHinh
	for i, ten := range []string{"Sân", "Cổng", "Kho", "Bếp"} {
		may = append(may, batMay(t, ten, uint32(i+1)*100_000, rtcTaiCho()))
	}
	for _, m := range may {
		o = append(o, moO(t, man, m))
	}
	for i := range o {
		o[i].coHinhMoi(8*time.Second, "bốn máy cùng lên hình")
	}
	may[1].tatApp()
	o[1].phaiLa(RemoteLost, hanBiet, "tắt máy Cổng")
	for _, i := range []int{0, 2, 3} {
		o[i].coHinhMoi(3*time.Second, "máy Cổng mất thì máy khác vẫn chạy")
		o[i].hinhDung(may[i], "bốn máy")
		if o[i].tungGhi(RemoteLost) {
			t.Fatal("máy Cổng mất mà ô khác cũng ghi mất kết nối")
		}
	}
	if o[2].tinCuoi().Name != "Kho" {
		t.Fatalf("ô Kho ghi tên %q", o[2].tinCuoi().Name)
	}
}

func TestMayKiaTatRoiMoLaiThiTuCoHinh(t *testing.T) {
	man, _ := manLon(t)
	san := batMay(t, "Sân", 100_000, rtcTaiCho())
	san.tatApp()
	o := moO(t, man, san)
	o.phaiLa(RemoteLost, hanBiet, "máy kia chưa mở")
	for lan := range 2 {
		san.moApp()
		o.coHinhMoi(hanCoHinh, fmt.Sprintf("máy kia mở lại lần %d", lan+1))
		san.tatApp()
		o.phaiLa(RemoteLost, hanBiet, "máy kia tắt")
	}
	o.hinhDung(san, "tắt mở hai lần")
}

// Wi-Fi rớt thì không ai báo cho ai. Hình đứng im mà vẫn ghi là đang có hình thì nguy hiểm hơn màn đen.
func TestMatMangImLangThiKhongGhiLaDangCoHinh(t *testing.T) {
	man, mang := manLon(t)
	san := batMay(t, "Sân", 100_000, rtcTaiCho())
	o := moO(t, man, san)
	o.coHinhMoi(5*time.Second, "lúc đầu")
	san.treo.Store(true)
	mang.dut.Store(true)
	o.phaiLa(RemoteLost, hanBiet, "rớt mạng im lặng")
	time.Sleep(3 * time.Second)
	if s := o.tinhTrang(); s != RemoteLost && s != RemoteConnecting {
		t.Fatalf("vẫn mất mạng mà ô ghi %q", s)
	}
	san.treo.Store(false)
	mang.dut.Store(false)
	o.coHinhMoi(hanCoHinh, "có mạng lại")

	// Có khi chỉ đường hình chết còn máy kia vẫn trả lời là đang quay bình thường.
	mang.dut.Store(true)
	cho(t, "đường hình chết thì ô thôi ghi là đang có hình", hanBiet, func() bool { return o.tinhTrang() != RemoteLive })
	mang.dut.Store(false)
	o.coHinhMoi(hanCoHinh, "đường hình thông lại")
	o.hinhDung(san, "rớt mạng rồi có lại")
}

func TestMatGoiThiKhongHienHinhVo(t *testing.T) {
	man, mang := manLon(t)
	san := batMay(t, "Sân", 100_000, rtcTaiCho())
	o := moO(t, man, san)
	o.coHinhMoi(5*time.Second, "lúc đầu")
	for _, n := range []int64{1, 1, 2, 12} {
		truoc := o.soKhung()
		mang.boGoi.Store(n)
		cho(t, "làm mất gói", 5*time.Second, func() bool { return mang.boGoi.Load() <= 0 })
		cho(t, fmt.Sprintf("mất %d gói thì hình chạy tiếp ngay", n), 2*time.Second, func() bool { return o.soKhung() > truoc+15 })
	}
	if o.hinhDung(san, "mất gói") == 0 {
		t.Fatal("chưa làm mất được khung nào, test này không kiểm được gì")
	}
}

func TestMayKiaNgungGuiHinhThiNoiDungLyDo(t *testing.T) {
	man, _ := manLon(t)
	san := batMay(t, "Sân", 100_000, rtcTaiCho())
	o := moO(t, man, san)
	o.coHinhMoi(5*time.Second, "lúc đầu")

	san.ngung.Store(true)
	san.c.SetState(dangQuay(false))
	o.phaiLa(RemotePaused, hanBiet, "chủ tạm dừng quay")
	san.c.SetState(dangQuay(true))
	san.ngung.Store(false)
	o.coHinhMoi(hanCoHinh, "quay lại")

	san.ngung.Store(true) // máy ảnh chết mà app vẫn tưởng đang quay
	o.phaiLa(RemoteNoPicture, hanBiet, "máy ảnh không gửi hình")
	san.ngung.Store(false)
	o.coHinhMoi(hanCoHinh, "máy ảnh chạy lại")
	if o.tungGhi(RemoteLost) {
		t.Fatal("máy kia vẫn trả lời mà ô từng ghi mất kết nối")
	}
}

func TestMayKiaKhongChoXemThiNoiRo(t *testing.T) {
	man, _ := manLon(t)
	san := batMay(t, "Sân", 100_000, rtcTaiCho())
	san.goiLa(nguoiLa)
	o := moO(t, man, san)
	o.phaiLa(RemoteRefused, 5*time.Second, "chưa được mời")
	if n := o.soKhung(); n > 0 || o.tinCuoi() != (RemoteInfo{}) {
		t.Fatalf("chưa được phép mà đã có %d khung, tên %q", n, o.tinCuoi().Name)
	}

	ma, _ := layMa(t, san.h)
	if got := dungMa(san.h, nguoiLa, ma); got != 200 {
		t.Fatalf("dùng mã mời: trả %d", got)
	}
	o.coHinhMoi(hanCoHinh, "vừa được mời thì tự có hình")

	muonMa(t, goi(san.h, chu, "DELETE", "/api/guests/la@example.com", ""), 204, "thu quyền")
	o.phaiLa(RemoteRefused, hanBiet, "bị thu quyền giữa chừng")
	n := o.soKhung()
	time.Sleep(time.Second)
	if o.soKhung() != n {
		t.Fatal("bị thu quyền rồi mà vẫn nhận hình")
	}
	o.hinhDung(san, "được mời rồi bị thu")
}

func TestCoChuyenDongThiODoBiet(t *testing.T) {
	man, _ := manLon(t)
	san, kho := batMay(t, "Sân", 100_000, rtcTaiCho()), batMay(t, "Kho", 200_000, rtcTaiCho())
	dong := func(m *mayHost) {
		if err := m.c.Motion([]byte(anh(t))); err != nil {
			t.Fatal(err)
		}
	}
	dong(san) // chuyện cũ, xảy ra trước khi mở màn
	time.Sleep(20 * time.Millisecond)
	oSan, oKho := moO(t, man, san), moO(t, man, kho)
	oSan.coHinhMoi(5*time.Second, "Sân lên hình")
	oKho.coHinhMoi(5*time.Second, "Kho lên hình")
	time.Sleep(500 * time.Millisecond)
	if oSan.soDong() != 0 {
		t.Fatal("vừa mở màn đã báo chuyển động cũ")
	}
	dong(san)
	cho(t, "Sân có chuyển động thì báo ngay", 2*time.Second, func() bool { return oSan.soDong() == 1 })
	time.Sleep(20 * time.Millisecond)
	dong(san)
	cho(t, "chuyển động kế tiếp cũng báo", 2*time.Second, func() bool { return oSan.soDong() == 2 })
	if oKho.soDong() != 0 {
		t.Fatal("Sân có chuyển động mà ô Kho sáng lên")
	}

	// Chuyện xảy ra lúc mất kết nối đã nằm trong máy kia. Nối lại rồi mới phóng lớn thì chỉ thấy cảnh trống.
	san.tatApp()
	oSan.phaiLa(RemoteLost, hanBiet, "Sân tắt")
	san.moApp()
	dong(san)
	oSan.coHinhMoi(hanCoHinh, "Sân mở lại")
	time.Sleep(500 * time.Millisecond)
	dong(san)
	cho(t, "sau khi nối lại vẫn báo chuyển động mới", 3*time.Second, func() bool { return oSan.soDong() >= 3 })
	time.Sleep(300 * time.Millisecond)
	if n := oSan.soDong(); n != 3 {
		t.Fatalf("báo %d chuyển động, muốn 3: chuyển động lúc mất kết nối không được báo", n)
	}
}

func TestBoMayRaThiThoiHanLayHinh(t *testing.T) {
	man, mang := manLon(t)
	san := batMay(t, "Sân", 100_000, rtcTaiCho())
	dongNhanh := func(o *oHinh, viec string) {
		t.Helper()
		xong := make(chan struct{})
		go func() { o.dongO(); o.r.Close(); close(xong) }() // đóng hai lần cũng không sao
		select {
		case <-xong:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: đóng ô mất hơn 3 giây, app sẽ đứng", viec)
		}
	}
	o := moO(t, man, san)
	o.coHinhMoi(5*time.Second, "đang xem")
	if n := san.dangXem(); n != 1 {
		t.Fatalf("máy kia thấy %d người xem, muốn 1", n)
	}
	o.cham.Store(true)
	cho(t, "app đang bận nhận một khung", 3*time.Second, func() bool { return o.goi.Load() > 0 })
	dongNhanh(o, "đang có hình")
	cho(t, "máy kia thôi gửi hình", 3*time.Second, func() bool { return san.dangXem() == 0 })

	san.treo.Store(true)
	mang.dut.Store(true)
	treo := moO(t, man, san)
	time.Sleep(200 * time.Millisecond)
	dongNhanh(treo, "đang nối dở với máy không trả lời")
	san.treo.Store(false)
	mang.dut.Store(false)

	cuoi := moO(t, man, san)
	cuoi.coHinhMoi(hanCoHinh, "thêm lại máy vừa bỏ")
	man.tatApp()
	n := cuoi.soKhung()
	time.Sleep(500 * time.Millisecond)
	if cuoi.soKhung() != n {
		t.Fatal("tắt app rồi mà vẫn nhận hình")
	}
	cho(t, "tắt app thì máy kia cũng thôi gửi", 3*time.Second, func() bool { return san.dangXem() == 0 })
	for _, x := range []*oHinh{o, treo} {
		x.mu.Lock()
		if x.loi != "" {
			t.Error(x.loi)
		}
		x.mu.Unlock()
	}
}
