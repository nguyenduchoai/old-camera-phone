package retention

import (
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func seg(path string, age time.Duration, gb int64) Segment {
	return Segment{Path: path, Start: now.Add(-age), Bytes: gb << 30}
}

func TestMacDinhXoaDoanQuaBayNgay(t *testing.T) {
	got := ToDelete([]Segment{seg("moi", time.Hour, 1), seg("cu", 8*24*time.Hour, 1)}, now, DefaultLimits())
	if !slices.Equal(got, []string{"cu"}) {
		t.Fatalf("xoá %v, muốn [cu]", got)
	}
}

func TestVuotDungLuongThiXoaCuNhatTruocVaDungLaiKhiDu(t *testing.T) {
	// 60 GB, trần 50 GB: chỉ cần bỏ một đoạn 20 GB cũ nhất, dù danh sách đưa vào lộn xộn.
	in := []Segment{seg("b", 2*time.Hour, 20), seg("a", 3*time.Hour, 20), seg("c", time.Hour, 20)}
	if got := ToDelete(in, now, DefaultLimits()); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("xoá %v, muốn [a]", got)
	}
}

func TestKhongBaoGioXoaDoanDangGhi(t *testing.T) {
	w := seg("dang-ghi", 9*24*time.Hour, 60)
	w.Writing = true
	got := ToDelete([]Segment{w, seg("xong", time.Hour, 1)}, now, DefaultLimits())
	if !slices.Equal(got, []string{"xong"}) {
		t.Fatalf("xoá %v, muốn [xong]: phải nhả chỗ từ đoạn đã xong, không đụng đoạn đang ghi", got)
	}
}
