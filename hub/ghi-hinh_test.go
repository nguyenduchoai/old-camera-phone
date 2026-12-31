package hub

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/h264reader"
	"old-camera-phone/retention"
)

// ---- điện thoại giả gửi hình H.264 thật ----

const nhip = 50 * time.Millisecond // 20 khung mỗi giây

type khung struct {
	goi  []byte // cả khung để gửi, gồm SPS/PPS nếu là khung đầy đủ
	hinh []byte // riêng phần hình, để đối chiếu với tệp đã ghi
}

func docHinh(t *testing.T, co string) (ds []khung) {
	t.Helper()
	f, err := os.Open("testdata/hinh-" + co + ".h264")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := h264reader.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var goi []byte
	for {
		n, err := r.NextNAL()
		if errors.Is(err, io.EOF) {
			return ds
		}
		if err != nil {
			t.Fatal(err)
		}
		goi = append(append(goi, 0, 0, 0, 1), n.Data...)
		if n.UnitType == h264reader.NalUnitTypeCodedSliceNonIdr || n.UnitType == h264reader.NalUnitTypeCodedSliceIdr {
			ds = append(ds, khung{goi, bytes.Clone(n.Data)})
			goi = nil
		}
	}
}

// mayQuay chỉ gửi khung đầy đủ khi được xin, đúng như trình duyệt thật.
type mayQuay struct {
	pc *webrtc.PeerConnection

	mu     sync.Mutex
	hinh   []khung
	i      int
	nghi   bool
	daGui  [][]byte
	daXong bool
}

func moMayQuay(t *testing.T, h http.Handler, tu, co string) *mayQuay {
	t.Helper()
	pc, err := rtcTaiCho().NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	m := &mayQuay{pc: pc, hinh: docHinh(t, co)}
	track, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "cam")
	dongGoi := rtp.NewPacketizerWithOptions(1200, &codecs.H264Payloader{}, rtp.NewRandomSequencer(), 90000)
	sender, err := pc.AddTrack(track)
	if err != nil {
		t.Fatal(err)
	}
	noi := make(chan struct{})
	var once sync.Once
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		if st == webrtc.PeerConnectionStateConnected {
			once.Do(func() { close(noi) })
		}
	})
	o, _ := pc.CreateOffer(nil)
	g := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(o); err != nil {
		t.Fatal(err)
	}
	<-g
	w := goi(h, tu, "POST", "/api/publish", pc.LocalDescription().SDP)
	muonMa(t, w, http.StatusCreated, "phát hình")
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: w.Body.String()}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-noi:
	case <-time.After(10 * time.Second):
		t.Fatal("máy quay không nối được với trạm")
	}
	go func() {
		for {
			ps, _, err := sender.ReadRTCP()
			if err != nil {
				return
			}
			for _, p := range ps {
				if _, ok := p.(*rtcp.PictureLossIndication); ok {
					m.mu.Lock()
					m.i = 0
					m.mu.Unlock()
				}
			}
		}
	}()
	go func() {
		tick := time.NewTicker(nhip)
		defer tick.Stop()
		var cho time.Duration // thời gian đã nghỉ, để giờ trong gói hình nhảy đúng như máy thật
		for range tick.C {
			m.mu.Lock()
			if m.daXong {
				m.mu.Unlock()
				return
			}
			if m.nghi {
				cho += nhip
				m.mu.Unlock()
				continue
			}
			k := m.hinh[m.i%len(m.hinh)]
			m.i++
			m.daGui = append(m.daGui, k.hinh)
			m.mu.Unlock()
			dongGoi.SkipSamples(uint32(cho.Seconds() * 90000))
			cho = 0
			for _, p := range dongGoi.Packetize(k.goi, uint32(nhip.Seconds()*90000)) {
				track.WriteRTP(p)
			}
		}
	}()
	t.Cleanup(m.tat)
	return m
}

func (m *mayQuay) sua(f func()) { m.mu.Lock(); defer m.mu.Unlock(); f() }
func (m *mayQuay) tat() {
	m.sua(func() { m.daXong = true })
	m.pc.Close()
}

// ---- đọc tệp MP4 độc lập với mã ghi của trạm ----

type tepMP4 struct {
	rong, cao int
	giay      float64
	hinh      [][]byte
}

func hop(b []byte) map[string][][]byte {
	m := map[string][][]byte{}
	for len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b))
		if n < 8 || n > len(b) {
			break
		}
		m[string(b[4:8])] = append(m[string(b[4:8])], b[8:n])
		b = b[n:]
	}
	return m
}

func docMP4(t *testing.T, b []byte) (f tepMP4) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("tệp ghi hình không phải MP4 hợp lệ: %v", r)
		}
	}()
	u32 := func(b []byte) int { return int(binary.BigEndian.Uint32(b)) }
	goc := hop(b)
	if goc["ftyp"] == nil || goc["moov"] == nil {
		t.Fatalf("tệp %d byte thiếu phần đầu của MP4", len(b))
	}
	mdia := hop(hop(hop(goc["moov"][0])["trak"][0])["mdia"][0])
	nhipDongHo := u32(mdia["mdhd"][0][12:])
	mo := hop(hop(hop(mdia["minf"][0])["stbl"][0])["stsd"][0][8:])["avc1"][0]
	f.rong, f.cao = int(binary.BigEndian.Uint16(mo[24:])), int(binary.BigEndian.Uint16(mo[26:]))
	tong := 0
	for i, moof := range goc["moof"] {
		trun := hop(hop(moof)["traf"][0])["trun"][0]
		co := u32(trun)
		if co&0x300 != 0x300 {
			t.Fatal("mỗi khung phải ghi rõ độ dài và cỡ")
		}
		n, p := u32(trun[4:]), 8
		for _, bit := range []int{0x1, 0x4} {
			if co&bit != 0 {
				p += 4
			}
		}
		data := goc["mdat"][i]
		for range n {
			tong += u32(trun[p:])
			size := u32(trun[p+4:])
			p += 8
			for _, bit := range []int{0x400, 0x800} {
				if co&bit != 0 {
					p += 4
				}
			}
			for s := data[:size]; len(s) > 4; s = s[4+u32(s):] {
				if loai := s[4] & 31; loai == 1 || loai == 5 {
					f.hinh = append(f.hinh, bytes.Clone(s[4:4+u32(s)]))
				}
			}
			data = data[size:]
		}
	}
	f.giay = float64(tong) / float64(nhipDongHo)
	return f
}

// ---- hỏi trạm ----

func dsDoan(t *testing.T, h http.Handler, tu, loc string) []Recording {
	t.Helper()
	w := goi(h, tu, "GET", "/api/recordings"+loc, "")
	muonMa(t, w, http.StatusOK, "xem danh sách đoạn đã ghi")
	var ds []Recording
	if err := json.Unmarshal(w.Body.Bytes(), &ds); err != nil {
		t.Fatal(err)
	}
	return ds
}

func taiDoan(t *testing.T, h http.Handler, d Recording) tepMP4 {
	t.Helper()
	w := goi(h, chu, "GET", "/api/recordings/"+d.ID, "")
	muonMa(t, w, http.StatusOK, "xem đoạn "+d.ID)
	if ct := w.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("kiểu tệp %q, muốn video/mp4", ct)
	}
	return docMP4(t, w.Body.Bytes())
}

func choGhiXong(t *testing.T, h http.Handler) (ds []Recording) {
	t.Helper()
	cho(t, "mọi đoạn đã ghi xong", 10*time.Second, func() bool {
		ds = dsDoan(t, h, chu, "")
		return !slices.ContainsFunc(ds, func(d Recording) bool { return d.Writing })
	})
	return ds
}

// lienMach đòi hình trong các đoạn, nối lại, là một khúc liền của hình đã gửi: không mất, không lặp.
func (m *mayQuay) lienMach(t *testing.T, tep []tepMP4) {
	t.Helper()
	var ghi [][]byte
	for i, f := range tep {
		if len(f.hinh) == 0 || f.hinh[0][0]&31 != 5 {
			t.Fatalf("đoạn %d không mở đầu bằng khung đầy đủ, xem sẽ vỡ hình", i)
		}
		ghi = append(ghi, f.hinh...)
	}
	m.mu.Lock()
	gui := slices.Clone(m.daGui)
	m.mu.Unlock()
	for k := 0; k+len(ghi) <= len(gui); k++ {
		if slices.EqualFunc(gui[k:k+len(ghi)], ghi, bytes.Equal) {
			return
		}
	}
	t.Fatalf("%d khung đã ghi không phải một khúc liền của %d khung đã gửi: có khung mất, lặp hoặc hỏng", len(ghi), len(gui))
}

func tramGhi(t *testing.T, sua func(*Config)) (http.Handler, Config, *Hub) {
	t.Helper()
	cfg := cauHinh(t)
	if sua != nil {
		sua(&cfg)
	}
	h, err := New(cfg, danhBa{
		"100.64.0.10": {NodeID: "nChu", Login: "chu@example.com"},
		"100.64.0.11": {NodeID: "nNha", Login: "nha@example.com"},
		"100.64.0.12": {NodeID: "nLa", Login: "la@example.com"},
		"100.64.0.20": {NodeID: "nCu", Login: "chu@example.com"},
		"100.64.0.21": {NodeID: "nCuTag", Tags: []string{"tag:camera"}},
	}, rtcTaiCho())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h.Handler(), cfg, h
}

func motGiay(c *Config) { c.SegmentLength = time.Second }

// datTep đặt sẵn một đoạn trên đĩa như thể trạm đã ghi từ trước. Tệp thưa nên 20 GB không chiếm chỗ thật.
func datTep(t *testing.T, cfg Config, cam string, tu time.Time, dai time.Duration, byteCount int64) string {
	t.Helper()
	dir := filepath.Join(cfg.DataDir, "recordings")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("%d_%s", tu.UnixMilli(), cam)
	p := filepath.Join(dir, id+".mp4")
	if err := errors.Join(os.WriteFile(p, nil, 0o600), os.Truncate(p, byteCount), os.Chtimes(p, tu.Add(dai), tu.Add(dai))); err != nil {
		t.Fatal(err)
	}
	return id
}

func maDoan(ds []Recording) (ids []string) {
	for _, d := range ds {
		ids = append(ids, d.ID)
	}
	return ids
}

// ---- tiêu chí ----

func TestMacDinhGhiTungPhutGiuBayNgayNamMuoiGB(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.SegmentLength != time.Minute || cfg.CleanEvery != time.Minute || cfg.Keep != (retention.Limits{MaxBytes: 50 << 30, MaxAge: 7 * 24 * time.Hour}) {
		t.Fatalf("mặc định sai: đoạn %s, dọn mỗi %s, giữ %+v", cfg.SegmentLength, cfg.CleanEvery, cfg.Keep)
	}
	// Mức giữ bằng 0 nghĩa là xoá sạch: phải báo lỗi ngay lúc khởi động, không được im lặng chạy.
	for ten, sua := range map[string]func(*Config){
		"dung lượng 0":  func(c *Config) { c.Keep.MaxBytes = 0 },
		"số ngày 0":     func(c *Config) { c.Keep.MaxAge = 0 },
		"độ dài đoạn 0": func(c *Config) { c.SegmentLength = 0 },
		"nhịp dọn 0":    func(c *Config) { c.CleanEvery = 0 },
	} {
		c := cauHinh(t)
		sua(&c)
		if h, err := New(c, danhBa{}, rtcTaiCho()); err == nil {
			h.Close()
			t.Errorf("%s: trạm vẫn chạy", ten)
		}
	}
}

func TestTuGhiHinhKeCaKhiKhongAiXem(t *testing.T) {
	h, _, _ := tramGhi(t, nil)
	id := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, id)
	luc := time.Now()
	m := moMayQuay(t, h, mayCu, "160x120")
	time.Sleep(3 * time.Second)

	ds := dsDoan(t, h, chu, "")
	if len(ds) != 1 || !ds[0].Writing || ds[0].CameraID != id {
		t.Fatalf("đang quay phải có đúng một đoạn đang ghi của camera này, nhận %+v", ds)
	}
	if f := taiDoan(t, h, ds[0]); f.giay < 0.5 {
		t.Fatalf("đoạn đang ghi phải xem được phần đã có, mới thấy %.1f giây", f.giay)
	}
	m.tat()
	ds = choGhiXong(t, h)
	if len(ds) != 1 {
		t.Fatalf("có %d đoạn, muốn 1", len(ds))
	}
	f := taiDoan(t, h, ds[0])
	m.lienMach(t, []tepMP4{f})
	if f.rong != 160 || f.cao != 120 {
		t.Fatalf("cỡ hình %dx%d, muốn 160x120", f.rong, f.cao)
	}
	if muon := float64(len(f.hinh)) * nhip.Seconds(); f.giay < 2 || math.Abs(f.giay-muon) > 0.2 {
		t.Fatalf("đoạn dài %.2f giây cho %d khung, muốn khoảng %.2f", f.giay, len(f.hinh), muon)
	}
	if math.Abs(ds[0].Seconds-f.giay) > 1 || ds[0].Start.Before(luc.Add(-time.Second)) || ds[0].Start.After(luc.Add(3*time.Second)) {
		t.Fatalf("giờ hoặc độ dài báo sai: %+v, tệp dài %.2f giây, bắt đầu quay lúc %s", ds[0], f.giay, luc)
	}
}

func TestSangDoanMoiKhongMatKhungNao(t *testing.T) {
	h, _, _ := tramGhi(t, motGiay)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	m := moMayQuay(t, h, mayCu, "160x120")
	time.Sleep(5 * time.Second)
	m.tat()
	ds := choGhiXong(t, h)
	if len(ds) < 3 {
		t.Fatalf("5 giây hình, mỗi đoạn 1 giây, mà chỉ có %d đoạn", len(ds))
	}
	var tep []tepMP4
	for i, d := range ds {
		tep = append(tep, taiDoan(t, h, d))
		if i > 0 && !ds[i-1].Start.Before(d.Start) {
			t.Fatal("danh sách phải xếp cũ trước, mới sau")
		}
	}
	m.lienMach(t, tep)
}

func TestDoiCoHinhThiSangDoanMoi(t *testing.T) {
	h, _, _ := tramGhi(t, nil)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	m := moMayQuay(t, h, mayCu, "160x120")
	time.Sleep(2500 * time.Millisecond)
	to := docHinh(t, "320x240") // chủ đổi chất lượng giữa chừng
	m.sua(func() { m.hinh, m.i = to, 0 })
	time.Sleep(2500 * time.Millisecond)
	m.tat()
	ds := choGhiXong(t, h)
	if len(ds) != 2 {
		t.Fatalf("có %d đoạn, muốn 2: một tệp không chứa được hai cỡ hình", len(ds))
	}
	a, b := taiDoan(t, h, ds[0]), taiDoan(t, h, ds[1])
	if a.rong != 160 || b.rong != 320 {
		t.Fatalf("bề rộng %d rồi %d, muốn 160 rồi 320", a.rong, b.rong)
	}
	m.lienMach(t, []tepMP4{a, b})
}

func TestTamDungThiKhongGhiVaGioKhongLech(t *testing.T) {
	h, _, _ := tramGhi(t, nil)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	m := moMayQuay(t, h, mayCu, "160x120")
	time.Sleep(2 * time.Second)
	m.sua(func() { m.nghi = true })
	time.Sleep(7 * time.Second)
	if ds := choGhiXong(t, h); len(ds) != 1 {
		t.Fatalf("tạm dừng xong có %d đoạn, muốn 1", len(ds))
	}
	m.sua(func() { m.nghi = false })
	time.Sleep(2 * time.Second)
	m.tat()
	ds := choGhiXong(t, h)
	if len(ds) != 2 {
		t.Fatalf("quay tiếp phải sang đoạn mới, có %d đoạn", len(ds))
	}
	if f := taiDoan(t, h, ds[0]); f.giay > 3 {
		t.Fatalf("đoạn trước dài %.1f giây: đã tính cả lúc tạm dừng", f.giay)
	}
	if cach := ds[1].Start.Sub(ds[0].Start); cach < 8*time.Second || cach > 11*time.Second {
		t.Fatalf("đoạn sau bắt đầu cách đoạn trước %s, muốn khoảng 9 giây", cach)
	}
}

func TestDoanDuoiMotGiayThiBo(t *testing.T) {
	h, cfg, _ := tramGhi(t, nil)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	m := moMayQuay(t, h, mayCu, "160x120")
	time.Sleep(500 * time.Millisecond) // iPhone không mở nổi tệp quá ngắn
	m.tat()
	if ds := choGhiXong(t, h); len(ds) != 0 {
		t.Fatalf("còn đoạn quá ngắn: %+v", ds)
	}
	if con, err := filepath.Glob(filepath.Join(cfg.DataDir, "recordings", "*")); err != nil || len(con) != 0 {
		t.Fatalf("tệp rác còn trên đĩa: %v (%v)", con, err)
	}
}

func TestGoCameraThiNgungGhiNhungHinhCuVanCon(t *testing.T) {
	h, _, _ := tramGhi(t, nil)
	id := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, id)
	moMayQuay(t, h, mayCu, "160x120")
	time.Sleep(2500 * time.Millisecond)
	muonMa(t, goi(h, chu, "DELETE", "/api/cameras/"+id, ""), http.StatusNoContent, "gỡ camera")
	ds := choGhiXong(t, h)
	if len(ds) != 1 || ds[0].CameraID != id {
		t.Fatalf("gỡ camera xong phải còn đúng đoạn đã ghi, nhận %+v", ds)
	}
	taiDoan(t, h, ds[0])
}

func TestChiNguoiDuocXemMoiXemLai(t *testing.T) {
	cfg := cauHinh(t)
	id := datTep(t, cfg, "nCu", time.Now().Add(-time.Hour), time.Minute, 1000)
	h := dungTram(t, cfg)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	duyet(t, h, dangKy(t, h, mayCuTag, "Bếp"))
	for _, tu := range []string{chu, nguoiNha} {
		if ds := dsDoan(t, h, tu, ""); !slices.Equal(maDoan(ds), []string{id}) {
			t.Fatalf("%s thấy %+v", tu, ds)
		}
		w := goi(h, tu, "GET", "/api/recordings/"+id, "", "Range", "bytes=100-199")
		muonMa(t, w, http.StatusPartialContent, "tua tới giữa đoạn")
		if w.Body.Len() != 100 {
			t.Fatalf("xin 100 byte, nhận %d", w.Body.Len())
		}
	}
	// Máy camera không xem lại được gì, kể cả hình của chính nó: mất máy là mất hết hình cũ.
	for _, tu := range []string{mayCu, mayCuTag, nguoiLa, khongRoAi} {
		muonMa(t, goi(h, tu, "GET", "/api/recordings", ""), http.StatusForbidden, tu+" xem danh sách")
		muonMa(t, goi(h, tu, "GET", "/api/recordings/"+id, ""), http.StatusForbidden, tu+" xem đoạn")
	}
	for _, xau := range []string{"khong-co", "..%2f..%2fcameras.json", "..%2fcameras", id + ".mp4", id + "%00"} {
		muonMa(t, goi(h, chu, "GET", "/api/recordings/"+xau, ""), http.StatusNotFound, "mã "+xau)
	}
}

func TestLocTheoCameraVaKhoangGio(t *testing.T) {
	cfg := cauHinh(t)
	moc := time.Now().Add(-5 * time.Hour).Truncate(time.Second)
	a := datTep(t, cfg, "nCu", moc, time.Minute, 10)
	b := datTep(t, cfg, "nCu", moc.Add(time.Hour), time.Minute, 10)
	c := datTep(t, cfg, "nCuTag", moc.Add(time.Hour), time.Minute, 10)
	h := dungTram(t, cfg)
	gio := func(d time.Duration) string { return url.QueryEscape(moc.Add(d).Format(time.RFC3339)) }
	for loc, muon := range map[string][]string{
		"?camera=nCu":    {a, b},
		"?camera=nCuTag": {c},
		"?camera=la":     nil,
		"?camera=nCu&from=" + gio(30*time.Minute):                                {b},
		"?camera=nCu&to=" + gio(30*time.Minute):                                  {a},
		"?camera=nCu&from=" + gio(30*time.Second) + "&to=" + gio(40*time.Second): {a}, // đoạn vắt ngang khoảng hỏi vẫn tính
	} {
		if got := maDoan(dsDoan(t, h, chu, loc)); !slices.Equal(got, muon) {
			t.Errorf("%s: nhận %v, muốn %v", loc, got, muon)
		}
	}
	muonMa(t, goi(h, chu, "GET", "/api/recordings?from=hom-qua", ""), http.StatusBadRequest, "giờ viết sai")
}

func TestMatDienThiPhanDaGhiVanXemDuoc(t *testing.T) {
	h, cfg, tram := tramGhi(t, nil)
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	m := moMayQuay(t, h, mayCu, "160x120")
	time.Sleep(4 * time.Second)
	// Chép thư mục ngay lúc đang ghi: đúng thứ còn lại trên đĩa nếu mất điện lúc này.
	sau := cfg
	sau.DataDir = t.TempDir()
	if err := os.CopyFS(sau.DataDir, os.DirFS(cfg.DataDir)); err != nil {
		t.Fatal(err)
	}
	m.tat()
	tram.Close()
	tep, _ := filepath.Glob(filepath.Join(sau.DataDir, "recordings", "*.mp4"))
	if len(tep) != 1 {
		t.Fatalf("trên đĩa có %v, muốn một đoạn đang ghi", tep)
	}
	b, err := os.ReadFile(tep[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tep[0], append(b, 0, 0, 0x40, 0, 'm', 'o', 'o', 'f', 1, 2, 3), 0o600); err != nil { // khúc cuối ghi dở
		t.Fatal(err)
	}
	h2 := dungTram(t, sau)
	ds := dsDoan(t, h2, chu, "")
	if len(ds) != 1 || ds[0].Writing {
		t.Fatalf("khởi động lại phải thấy một đoạn đã xong, nhận %+v", ds)
	}
	f := taiDoan(t, h2, ds[0])
	m.lienMach(t, []tepMP4{f})
	if f.giay < 1.5 {
		t.Fatalf("quay 4 giây mà chỉ còn %.1f giây: mất nhiều hơn vài giây cuối", f.giay)
	}
}

func TestKhoiDongLaTuXoaDoanQuaHanVaQuaDungLuong(t *testing.T) {
	cfg := cauHinh(t) // mức mặc định: 7 ngày, 50 GB
	nay := time.Now()
	gio := func(n int) time.Time { return nay.Add(-time.Duration(n) * time.Hour) }
	datTep(t, cfg, "nCu", gio(8*24), time.Minute, 1<<20)           // quá 7 ngày
	datTep(t, cfg, "nCuTag", gio(4), time.Minute, 20<<30)          // cũ nhất trong 60 GB, của camera khác
	b := datTep(t, cfg, "nCu", gio(3), time.Minute, 20<<30)        // 50 GB là mức chung cho mọi camera
	c := datTep(t, cfg, "nCu", gio(2), time.Minute, 20<<30)        //
	la := filepath.Join(cfg.DataDir, "recordings", "anh-cuoi.mp4") // tệp anh tự để vào
	if err := errors.Join(os.WriteFile(la, []byte("x"), 0o600), os.Chtimes(la, gio(9999), gio(9999))); err != nil {
		t.Fatal(err)
	}
	h := dungTram(t, cfg)
	cho(t, "chỉ còn hai đoạn mới nhất", 5*time.Second, func() bool {
		return slices.Equal(maDoan(dsDoan(t, h, chu, "")), []string{b, c})
	})
	tep, _ := filepath.Glob(filepath.Join(cfg.DataDir, "recordings", "*"))
	var con []string
	for _, p := range tep {
		con = append(con, strings.TrimSuffix(filepath.Base(p), ".mp4"))
	}
	if !slices.Equal(con, []string{b, c, "anh-cuoi"}) {
		t.Fatalf("trên đĩa còn %v, muốn hai đoạn mới nhất và tệp lạ không bị đụng tới", con)
	}
}

func TestDangGhiVanTuXoaDoanCu(t *testing.T) {
	const tran = 40 << 10
	h, cfg, _ := tramGhi(t, func(c *Config) {
		motGiay(c)
		c.CleanEvery = 100 * time.Millisecond
		c.Keep.MaxBytes = tran
	})
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	m := moMayQuay(t, h, mayCu, "160x120")
	var dau Recording
	cho(t, "đoạn đầu tiên", 5*time.Second, func() bool {
		ds := dsDoan(t, h, chu, "")
		if len(ds) > 0 {
			dau = ds[0]
		}
		return len(ds) > 0
	})
	cho(t, "đoạn đầu tiên bị xoá để nhường chỗ", 25*time.Second, func() bool {
		return !slices.Contains(maDoan(dsDoan(t, h, chu, "")), dau.ID)
	})
	muonMa(t, goi(h, chu, "GET", "/api/recordings/"+dau.ID, ""), http.StatusNotFound, "xem đoạn đã xoá")
	m.tat()
	choGhiXong(t, h)
	var tong int64
	cho(t, "tổng dung lượng về dưới mức", 3*time.Second, func() bool {
		tong = 0
		tep, _ := filepath.Glob(filepath.Join(cfg.DataDir, "recordings", "*"))
		for _, p := range tep {
			if st, err := os.Stat(p); err == nil {
				tong += st.Size()
			}
		}
		return tong > 0 && tong <= tran
	})
}

func TestKhongGhiDuocThiVanXemTrucTiepVaTuGhiLai(t *testing.T) {
	h, cfg, _ := tramGhi(t, motGiay)
	id := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, id)
	dir := filepath.Join(cfg.DataDir, "recordings")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	moMayQuay(t, h, mayCu, "160x120")
	time.Sleep(7 * time.Second)
	if !motCamera(t, h, chu, id).Live {
		t.Fatal("ổ đĩa hỏng làm mất luôn hình trực tiếp")
	}
	if ds := dsDoan(t, h, chu, ""); len(ds) != 0 {
		t.Fatalf("không ghi được mà vẫn báo có đoạn: %+v", ds)
	}
	os.Chmod(dir, 0o700)
	cho(t, "tự ghi lại khi ổ đĩa dùng được", 15*time.Second, func() bool { return len(dsDoan(t, h, chu, "")) > 0 })
}
