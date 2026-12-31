package hub

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Chủ đặt độ nhạy và những ô không cần canh cho từng camera:
//
//	PUT /api/cameras/{id}/motion  {"sensitivity":"low|medium|high","lens":"front|back","ignore":[0,1,17]}
//	→ 200 {"applied":true}        điện thoại đã nhận; false là đã lưu nhưng điện thoại chưa dùng
//
// Khung hình chia 16 cột, 9 hàng; ô số = hàng × 16 + cột, đếm từ góc trên bên trái của hình chưa xoay.
// lens là ống kính lúc vẽ vùng: cùng một ô ở ống kính kia là chỗ khác hẳn.
//
// Trạm giữ thiết lập và đưa xuống điện thoại bằng lệnh "motion" trên kênh lệnh sẵn có. Mỗi lần nối, điện
// thoại bắt đầu từ mặc định (vừa, canh cả khung), nên trạm chỉ gửi khi thiết lập khác mặc định.

type vungCanh struct {
	Sensitivity string `json:"sensitivity"`
	Lens        string `json:"lens"`
	Ignore      []int  `json:"ignore"`
}

const vungSan = `{"sensitivity":"high","lens":"back","ignore":[0,1,17,143]}`

func datVung(h http.Handler, tu, id, body string, header ...string) (ma int, daNhan bool, noi string) {
	w := goi(h, tu, "PUT", "/api/cameras/"+id+"/motion", body, header...)
	var ra struct {
		Applied *bool `json:"applied"`
	}
	if w.Code == http.StatusOK && (json.Unmarshal(w.Body.Bytes(), &ra) != nil || ra.Applied == nil) {
		return w.Code, false, "thiếu applied: " + w.Body.String()
	}
	return w.Code, ra.Applied != nil && *ra.Applied, w.Body.String()
}

func phaiDatDuoc(t *testing.T, h http.Handler, id, body string, muonNhan bool, viec string) {
	t.Helper()
	ma, nhan, noi := datVung(h, chu, id, body)
	if ma != http.StatusOK || strings.HasPrefix(noi, "thiếu") {
		t.Fatalf("%s: mã %d, %s", viec, ma, noi)
	}
	if nhan != muonNhan {
		t.Fatalf("%s: applied = %v, muốn %v", viec, nhan, muonNhan)
	}
}

// xemVung đọc thiết lập đúng như trang xem nhận được.
func xemVung(t *testing.T, h http.Handler, tu, id string) vungCanh {
	t.Helper()
	w := goi(h, tu, "GET", "/api/cameras", "")
	muonMa(t, w, http.StatusOK, "xem danh sách camera")
	var ds []struct {
		ID     string    `json:"id"`
		Motion *vungCanh `json:"motion"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ds); err != nil {
		t.Fatal(err)
	}
	for _, c := range ds {
		if c.ID != id {
			continue
		}
		if c.Motion == nil {
			t.Fatalf("camera %s không kèm thiết lập canh: %s", id, w.Body)
		}
		if c.Motion.Ignore == nil { // trang xem duyệt mảng này, null là trang hỏng
			t.Fatalf("ignore phải là mảng, kể cả khi rỗng: %s", w.Body)
		}
		return *c.Motion
	}
	t.Fatalf("không thấy camera %s", id)
	return vungCanh{}
}

func docVung(t *testing.T, s string) (v vungCanh) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func muonVung(t *testing.T, co vungCanh, muon, viec string) {
	t.Helper()
	if !reflect.DeepEqual(co, docVung(t, muon)) {
		t.Fatalf("%s: có %+v, muốn %s", viec, co, muon)
	}
}

func muonMacDinh(t *testing.T, co vungCanh, viec string) {
	t.Helper()
	if co.Sensitivity != "medium" || len(co.Ignore) != 0 {
		t.Fatalf("%s: có %+v, muốn độ nhạy vừa và canh cả khung", viec, co)
	}
}

// lenhVung chờ lệnh motion kế tiếp tới điện thoại.
func (m *mayGia) lenhVung(t *testing.T, muon, viec string) {
	t.Helper()
	select {
	case l := <-m.lenh:
		b, _ := json.Marshal(l["value"])
		if l["action"] != "motion" || l["id"] == nil || l["id"] == "" {
			t.Fatalf("%s: điện thoại nhận %v", viec, l)
		}
		muonVung(t, docVung(t, string(b)), muon, viec)
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: điện thoại không nhận được thiết lập", viec)
	}
}

func TestChuaDatThiCanhCaKhung(t *testing.T) {
	cfg := cauHinh(t)
	// Tệp do bản 0.4 ghi, chưa biết tới vùng canh.
	if err := os.WriteFile(filepath.Join(cfg.DataDir, "cameras.json"), []byte(`[{"id":"nCu","name":"Sân","approved":true,"live":false}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := dungTram(t, cfg)
	muonMacDinh(t, xemVung(t, h, chu, "nCu"), "camera có từ bản cũ")
	muonMacDinh(t, xemVung(t, h, chu, dangKy(t, h, mayCuTag, "Bếp")), "camera mới")
	phaiDatDuoc(t, h, "nCu", `{"sensitivity":"low"}`, false, "chỉ đổi độ nhạy")
	if v := xemVung(t, h, chu, "nCu"); v.Sensitivity != "low" || len(v.Ignore) != 0 {
		t.Fatalf("chỉ đổi độ nhạy mà thành %+v", v)
	}
}

func TestDatVungThiDungMayNhanNgay(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san, bep := dangKy(t, h, mayCu, "Sân"), dangKy(t, h, mayCuTag, "Bếp")
	duyet(t, h, san)
	duyet(t, h, bep)
	maySan, mayBep := moMay(t, h, mayCu, dongY), moMay(t, h, mayCuTag, dongY)
	phaiDatDuoc(t, h, san, vungSan, true, "đặt vùng cho sân")
	maySan.lenhVung(t, vungSan, "máy ở sân")
	muonVung(t, xemVung(t, h, nguoiNha, san), vungSan, "người nhà xem")
	mayBep.khongNhanGi(t, "thiết lập của sân")
	muonMacDinh(t, xemVung(t, h, chu, bep), "camera bếp")

	// Bỏ hết vùng: máy đang nối vẫn phải được báo, không thì nó giữ mãi vùng cũ.
	const nhuCu = `{"sensitivity":"medium","lens":"back","ignore":[]}`
	phaiDatDuoc(t, h, san, nhuCu, true, "trở về mặc định")
	maySan.lenhVung(t, nhuCu, "máy ở sân khi bỏ hết vùng")
}

func TestChiChuDuocDatVung(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san, bep := dangKy(t, h, mayCu, "Sân"), dangKy(t, h, mayCuTag, "Bếp")
	duyet(t, h, san)
	duyet(t, h, bep)
	may := moMay(t, h, mayCu, dongY)
	for ten, tu := range map[string]string{
		"người nhà chỉ được xem": nguoiNha, "người lạ trong mạng": nguoiLa, "thiết bị không rõ": khongRoAi,
		"camera khác": mayCuTag, "chính camera, máy của chủ": mayCu,
	} {
		if ma, _, noi := datVung(h, tu, san, vungSan); ma != http.StatusForbidden {
			t.Fatalf("%s: mã %d, %s", ten, ma, noi)
		}
	}
	if ma, _, _ := datVung(h, chu, san, vungSan, "Origin", "https://trang-la.example", "Sec-Fetch-Site", "cross-site"); ma != http.StatusForbidden {
		t.Fatalf("trang web lạ mở trên máy của chủ: mã %d", ma)
	}
	may.khongNhanGi(t, "mọi yêu cầu bị từ chối")
	muonMacDinh(t, xemVung(t, h, chu, san), "sau các yêu cầu bị từ chối")
	if ma, _, _ := datVung(h, chu, "nKhongCo", vungSan); ma != http.StatusNotFound {
		t.Fatalf("camera không có thật: mã %d", ma)
	}
}

func TestVungSaiThiGiuThietLapCu(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	may := moMay(t, h, mayCu, dongY)
	phaiDatDuoc(t, h, san, vungSan, true, "đặt lần đầu")
	may.lenhVung(t, vungSan, "lần đầu")
	var het []string
	for i := range 144 {
		het = append(het, string(must(json.Marshal(i))))
	}
	for viec, body := range map[string]string{
		"rỗng": ``, "không phải JSON": `khong-phai-json`, "thiếu độ nhạy": `{"lens":"back","ignore":[]}`,
		"độ nhạy lạ":            `{"sensitivity":"max","lens":"back","ignore":[]}`,
		"ống kính lạ":           `{"sensitivity":"low","lens":"side","ignore":[3]}`,
		"có vùng mà thiếu lens": `{"sensitivity":"low","ignore":[3]}`,
		"ô âm":                  `{"sensitivity":"low","lens":"back","ignore":[-1]}`,
		"ô ngoài khung":         `{"sensitivity":"low","lens":"back","ignore":[144]}`,
		"ô lẻ":                  `{"sensitivity":"low","lens":"back","ignore":[1.5]}`,
		"trường lạ":             `{"sensitivity":"low","lens":"back","ignore":[],"url":"https://trang-la.example"}`,
		// Bỏ qua cả khung là tắt báo mà màn hình vẫn ghi "Đang theo dõi".
		"bỏ qua cả khung": `{"sensitivity":"low","lens":"back","ignore":[` + strings.Join(het, ",") + `]}`,
	} {
		if ma, _, noi := datVung(h, chu, san, body); ma != http.StatusBadRequest {
			t.Fatalf("%s: mã %d, %s", viec, ma, noi)
		}
	}
	// Đi cửa lệnh thường thì trạm không lưu, nối lại là mất: chỉ có một cửa.
	muonMa(t, dieuKhien(h, chu, san, `{"action":"motion","value":`+vungSan+`}`), http.StatusBadRequest, "đặt vùng qua cửa lệnh thường")
	may.khongNhanGi(t, "thiết lập sai")
	muonVung(t, xemVung(t, h, chu, san), vungSan, "sau các thiết lập sai")
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestMayDangTatThiNoiLaiMoiNhanVung(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	phaiDatDuoc(t, h, san, vungSan, false, "đặt lúc máy đang tắt")
	muonVung(t, xemVung(t, h, chu, san), vungSan, "đặt lúc máy đang tắt")
	moMay(t, h, mayCu, dongY).lenhVung(t, vungSan, "máy vừa nối")
	// Trang camera bị tải lại thì mất hết những gì đang nhớ.
	moMay(t, h, mayCu, dongY).lenhVung(t, vungSan, "máy nối lại lần nữa")
}

func TestMayKhongNhanVungThiNoiThat(t *testing.T) {
	const hanCho = 300 * time.Millisecond
	for ten, traLoi := range map[string]func(*mayGia, map[string]any){
		"trang bản cũ không hiểu lệnh": func(m *mayGia, l map[string]any) {
			m.gui(map[string]any{"type": "reply", "id": l["id"], "ok": false, "error": "commands[action] is not a function"})
		},
		"máy không trả lời": func(*mayGia, map[string]any) {},
	} {
		t.Run(ten, func(t *testing.T) {
			h := tramDieuKhien(t, hanCho)
			san := dangKy(t, h, mayCu, "Sân")
			duyet(t, h, san)
			moMay(t, h, mayCu, traLoi)
			luc := time.Now()
			phaiDatDuoc(t, h, san, vungSan, false, ten)
			if lau := time.Since(luc); lau > hanCho+2*time.Second {
				t.Fatalf("chờ tới %s", lau)
			}
			muonVung(t, xemVung(t, h, chu, san), vungSan, "vẫn phải lưu")
		})
	}
}

// App Host mở lại camera của mình mỗi lần chạy, bằng một bản ghi mới tinh.
func TestTatMoAppHostVanGiuVung(t *testing.T) {
	cfg := cauHinh(t)
	nhan := make(chan string, 10)
	mo := func(ten string) (http.Handler, *Hub) {
		tram, err := New(cfg, danhBa{"100.64.0.10": {NodeID: "nChu", Login: "chu@example.com"}}, rtcTaiCho())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tram.Close() })
		if _, err := tram.OpenLocalCamera(ten, 90, LocalDriver{Keyframe: func() {}, Control: func(viec string, v any) error {
			nhan <- viec + " " + string(must(json.Marshal(v))) // app Host nhận value ở dạng JSON
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		return tram.Handler(), tram
	}
	mayNhan := func(viec string) {
		t.Helper()
		select {
		case s := <-nhan:
			gia, ok := strings.CutPrefix(s, "motion ")
			if !ok {
				t.Fatalf("%s: app nhận %q", viec, s)
			}
			muonVung(t, docVung(t, gia), vungSan, viec)
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: app không nhận được thiết lập", viec)
		}
	}
	h, tram := mo("Fold 4")
	phaiDatDuoc(t, h, LocalCameraID, vungSan, true, "đặt vùng cho camera của Host")
	mayNhan("lúc đặt")
	tram.Close()
	h, _ = mo("Phòng khách") // chủ đổi tên camera
	mayNhan("sau khi mở lại app")
	muonVung(t, xemVung(t, h, chu, LocalCameraID), vungSan, "sau khi mở lại app")
	if c := motCamera(t, h, chu, LocalCameraID); c.Name != "Phòng khách" || c.Rotation != 90 {
		t.Fatalf("tên hoặc góc xoay không theo app: %+v", c)
	}
}

func TestDangKyLaiGiuVungConGoRoiThiBo(t *testing.T) {
	cfg := cauHinh(t)
	h := dungTram(t, cfg)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	phaiDatDuoc(t, h, san, vungSan, false, "đặt vùng")
	// Trang camera xin đăng ký lại mỗi lần bấm bắt đầu; máy đã duyệt thì trạm trả 200.
	muonMa(t, goi(h, mayCu, "POST", "/api/cameras/register", `{"name":"Sân sau"}`), http.StatusOK, "đăng ký lại")
	muonVung(t, xemVung(t, h, chu, san), vungSan, "sau khi đăng ký lại")
	h = dungTram(t, cfg)
	muonVung(t, xemVung(t, h, chu, san), vungSan, "sau khi trạm khởi động lại")
	// Gỡ rồi thì máy có thể được đem đặt chỗ khác: giữ vùng cũ là bỏ sót ở chỗ mới.
	muonMa(t, goi(h, chu, "DELETE", "/api/cameras/"+san, ""), http.StatusNoContent, "gỡ camera")
	dangKy(t, h, mayCu, "Cổng")
	muonMacDinh(t, xemVung(t, h, chu, san), "camera gỡ rồi thêm lại")
}

func TestChuaDatGiThiKhongGuiLenhThua(t *testing.T) {
	h := tramDieuKhien(t, 0)
	san := dangKy(t, h, mayCu, "Sân")
	duyet(t, h, san)
	may := moMay(t, h, mayCu, dongY)
	may.khongNhanGi(t, "máy vừa nối, chưa ai đặt gì")
	muonMa(t, dieuKhien(h, chu, san, `{"action":"torch","value":true}`), http.StatusOK, "bật đèn")
	if l := <-may.lenh; l["action"] != "torch" {
		t.Fatalf("điện thoại nhận %v", l)
	}
}
