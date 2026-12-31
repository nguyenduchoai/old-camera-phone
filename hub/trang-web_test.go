package hub

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMoiVaiVaoDungTrang(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	for _, tu := range []string{chu, nguoiNha} {
		w := goi(h, tu, "GET", "/", "")
		muonMa(t, w, http.StatusOK, "mở trang xem")
		if !strings.Contains(w.Body.String(), "/assets/xem.js") {
			t.Fatal("người xem phải vào trang xem")
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
			t.Fatal("trang thiếu luật chặn mã lạ")
		}
	}
	muonMa(t, goi(h, nguoiNha, "GET", "/xem-lai", ""), http.StatusOK, "người nhà mở trang xem lại")
	muonMa(t, goi(h, nguoiNha, "GET", "/camera", ""), http.StatusForbidden, "người nhà mở trang camera")
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	for _, tu := range []string{mayCu, mayCuTag} {
		w := goi(h, tu, "GET", "/", "")
		muonMa(t, w, http.StatusSeeOther, "máy camera mở trang chủ")
		if w.Header().Get("Location") != "/camera" {
			t.Fatalf("đưa tới %q, muốn /camera", w.Header().Get("Location"))
		}
		muonMa(t, goi(h, tu, "GET", "/camera", ""), http.StatusOK, "mở trang camera")
		muonMa(t, goi(h, tu, "GET", "/xem-lai", ""), http.StatusForbidden, "máy camera mở trang xem lại")
	}
}

func TestMayTuBietMinhLaAi(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	hoi := func(tu string) (me struct {
		View, Manage, Register bool
		Camera                 *Camera
	}) {
		w := goi(h, tu, "GET", "/api/me", "")
		muonMa(t, w, http.StatusOK, "hỏi máy này là ai")
		if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
			t.Fatal(err)
		}
		return me
	}
	if m := hoi(chu); !m.View || !m.Manage || m.Camera != nil {
		t.Fatalf("chủ: %+v", m)
	}
	if m := hoi(nguoiNha); !m.View || m.Manage || m.Register {
		t.Fatalf("người nhà: %+v", m)
	}
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	if m := hoi(mayCu); m.View || m.Manage || m.Camera == nil || !m.Camera.Approved {
		t.Fatalf("camera: %+v", m)
	}
}

func TestHoiSuKienTheoKhoangGio(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	duyet(t, h, dangKy(t, h, mayCu, "Sân"))
	for range 3 {
		muonMa(t, goi(h, mayCu, "POST", "/api/events", anh(t)), http.StatusCreated, "gửi sự kiện")
		time.Sleep(5 * time.Millisecond)
	}
	ds := danhSachSuKien(t, h, chu)
	dem := func(loc string) int {
		w := goi(h, nguoiNha, "GET", "/api/events?"+loc, "")
		muonMa(t, w, http.StatusOK, loc)
		var evs []Event
		if err := json.Unmarshal(w.Body.Bytes(), &evs); err != nil {
			t.Fatal(err)
		}
		return len(evs)
	}
	giua := ds[1].At.Format(time.RFC3339Nano)
	if a, b := dem("from="+giua), dem("to="+giua); a != 2 || b != 1 {
		t.Fatalf("từ sự kiện giữa trở đi có %d (muốn 2), trước nó có %d (muốn 1)", a, b)
	}
	muonMa(t, goi(h, chu, "GET", "/api/events?from=sai", ""), http.StatusBadRequest, "giờ viết sai")
}

func TestChiPhucVuTepCuaTrang(t *testing.T) {
	h := dungTram(t, cauHinh(t))
	muonMa(t, goi(h, chu, "GET", "/assets/xem.js", ""), http.StatusOK, "tệp của trang")
	for _, f := range []string{"chuyen-dong.test.mjs", "xem.html", "khong-co.js", "..%2fhub.go", ""} {
		muonMa(t, goi(h, chu, "GET", "/assets/"+f, ""), http.StatusNotFound, "tệp "+f)
	}
	muonMa(t, goi(h, nguoiLa, "GET", "/assets/xem.js", ""), http.StatusForbidden, "người lạ lấy tệp")
}
