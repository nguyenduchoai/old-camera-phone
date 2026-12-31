package hub

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"time"
)

// Ghi MP4 kiểu phân mảnh: phần đầu viết một lần, sau đó chỉ nối thêm từng mảnh.
// Mất điện giữa chừng thì tệp vẫn xem được tới mảnh cuối cùng đã xuống đĩa.

const clockRate = 90000

type frame struct {
	data  []byte // các NAL, mỗi NAL đi sau 4 byte độ dài
	ticks uint32
	key   bool
}

func be16(v int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(v)) }
func be32(v int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(v)) }

func box(name string, parts ...[]byte) []byte {
	b := append(make([]byte, 4), name...)
	for _, p := range parts {
		b = append(b, p...)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

// turned là ma trận xoay hình theo chiều kim đồng hồ; phần dời đưa hình đã xoay về góc trên trái.
func turned(degrees, width, height int) []byte {
	m := map[int][6]int{
		0:   {1, 0, 0, 1, 0, 0},
		90:  {0, 1, -1, 0, height, 0},
		180: {-1, 0, 0, -1, width, height},
		270: {0, -1, 1, 0, 0, width},
	}[degrees]
	var b []byte
	for i := range 3 {
		b = append(append(append(b, be32(m[2*i]<<16)...), be32(m[2*i+1]<<16)...), be32(i/2<<30)...)
	}
	return b
}

// mp4Header mô tả một luồng hình H.264 duy nhất; độ dài để trống vì chưa biết lúc bắt đầu ghi.
// Góc xoay nằm ngay trong tệp, nên đổi chiều đặt máy sau này không làm lệch hình cũ.
func mp4Header(sps, pps []byte, width, height, rotation int) []byte {
	zero := func(n int) []byte { return make([]byte, n) }
	avcC := box("avcC", []byte{1, sps[1], sps[2], sps[3], 0xff, 0xe1}, be16(len(sps)), sps, []byte{1}, be16(len(pps)), pps)
	avc1 := box("avc1", zero(6), be16(1), zero(16), be16(width), be16(height), be32(72<<16), be32(72<<16), zero(4), be16(1), zero(32), be16(24), be16(0xffff), avcC)
	stbl := box("stbl", box("stsd", zero(4), be32(1), avc1), box("stts", zero(8)), box("stsc", zero(8)), box("stsz", zero(12)), box("stco", zero(8)))
	minf := box("minf", box("vmhd", be32(1), zero(8)), box("dinf", box("dref", zero(4), be32(1), box("url ", be32(1)))), stbl)
	mdia := box("mdia",
		box("mdhd", zero(12), be32(clockRate), zero(4), be16(0x55c4), zero(2)),
		box("hdlr", zero(8), []byte("vide"), zero(12), []byte("video\x00")), minf)
	tkhd := box("tkhd", be32(3), zero(8), be32(1), zero(24), turned(rotation, width, height), be32(width<<16), be32(height<<16))
	mvhd := box("mvhd", zero(12), be32(clockRate), zero(4), be32(0x10000), be16(0x100), zero(10), turned(0, 0, 0), zero(24), be32(2))
	mvex := box("mvex", box("trex", zero(4), be32(1), be32(1), zero(12)))
	return append(box("ftyp", []byte("iso5"), be32(512), []byte("iso5iso6mp41")), box("moov", mvhd, box("trak", tkhd, mdia), mvex)...)
}

// clipHeader ghi thêm giờ quay và độ dài vào phần đầu của một tệp ghi, để thư viện ảnh và trình phát
// hiện đúng mà không phải đọc hết tệp. Độ dài bằng 0 là chưa biết, vì hình còn đang tới.
func clipHeader(header []byte, start time.Time, ticks uint64) []byte {
	b := bytes.Clone(header)
	at := func(name string) int { return bytes.Index(b, []byte(name)) - 4 }
	since1904 := uint32(start.Unix() + 2082844800)
	mvhd := at("mvhd")
	binary.BigEndian.PutUint32(b[mvhd+12:], since1904)
	binary.BigEndian.PutUint32(b[mvhd+16:], since1904)
	if ticks == 0 {
		return b
	}
	mehd := box("mehd", be32(1<<24), binary.BigEndian.AppendUint64(nil, ticks))
	moov, mvex := at("moov"), at("mvex")
	for _, p := range []int{moov, mvex} {
		binary.BigEndian.PutUint32(b[p:], binary.BigEndian.Uint32(b[p:])+uint32(len(mehd)))
	}
	return slices.Insert(b, mvex+8, mehd...)
}

// Cờ của từng khung: khung đầy đủ, hoặc khung chỉ ghi phần thay đổi.
const keyFlags, deltaFlags = 0x02000000, 0x01010000

// mp4Fragment đóng gói một nhóm khung; start là thời điểm của khung đầu trong tệp.
func mp4Fragment(seq int, start uint64, frames []frame) []byte {
	var run, data []byte
	for _, f := range frames {
		flags := deltaFlags
		if f.key {
			flags = keyFlags
		}
		run = append(append(append(run, be32(int(f.ticks))...), be32(len(f.data))...), be32(flags)...)
		data = append(data, f.data...)
	}
	moof := func(dataOffset int) []byte {
		return box("moof", box("mfhd", be32(0), be32(seq)), box("traf",
			box("tfhd", be32(0x020000), be32(1)), // vị trí tính từ đầu mảnh
			box("tfdt", be32(1<<24), binary.BigEndian.AppendUint64(nil, start)),
			box("trun", be32(0x000701), be32(len(frames)), be32(dataOffset), run)))
	}
	return append(moof(len(moof(0))+8), box("mdat", data)...)
}

type bitReader struct {
	b   []byte
	pos int
	bad bool
}

func (r *bitReader) bits(n int) (v int) {
	for range n {
		if r.pos/8 >= len(r.b) {
			r.bad = true
			return 0
		}
		v = v<<1 | int(r.b[r.pos/8]>>(7-r.pos%8))&1
		r.pos++
	}
	return v
}

func (r *bitReader) ue() int {
	zeros := 0
	for r.bits(1) == 0 {
		if zeros++; r.bad || zeros > 31 {
			r.bad = true
			return 0
		}
	}
	return 1<<zeros - 1 + r.bits(zeros)
}

func (r *bitReader) se() int {
	v := r.ue()
	if v%2 == 0 {
		return -v / 2
	}
	return (v + 1) / 2
}

// spsSize đọc cỡ hình từ SPS (ITU-T H.264 mục 7.3.2.1.1).
func spsSize(sps []byte) (width, height int, err error) {
	bad := errors.New("SPS không đọc được")
	if len(sps) < 4 {
		return 0, 0, bad
	}
	var raw []byte // bỏ byte 3 chèn sau hai byte 0
	for i, b := range sps[1:] {
		if b == 3 && i >= 2 && sps[i] == 0 && sps[i-1] == 0 {
			continue
		}
		raw = append(raw, b)
	}
	r := &bitReader{b: raw}
	profile := r.bits(8)
	r.bits(16)
	r.ue()
	chroma := 1
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		if chroma = r.ue(); chroma == 3 {
			r.bits(1)
		}
		r.ue()
		r.ue()
		r.bits(1)
		if r.bits(1) == 1 {
			for i := range map[bool]int{true: 12, false: 8}[chroma == 3] {
				if r.bits(1) == 0 {
					continue
				}
				last, next := 8, 8
				for range map[bool]int{true: 16, false: 64}[i < 6] {
					if next != 0 {
						next = (last + r.se() + 256) % 256
					}
					if next != 0 {
						last = next
					}
				}
			}
		}
	}
	r.ue()
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		r.bits(1)
		r.se()
		r.se()
		for n := r.ue(); n > 0 && !r.bad; n-- {
			r.se()
		}
	}
	r.ue()
	r.bits(1)
	width = (r.ue() + 1) * 16
	mapUnits := r.ue() + 1
	frameOnly := r.bits(1)
	height = (2 - frameOnly) * mapUnits * 16
	if frameOnly == 0 {
		r.bits(1)
	}
	r.bits(1)
	if r.bits(1) == 1 {
		unitX, unitY := 2, 2
		if chroma == 0 || chroma == 3 {
			unitX = 1
		}
		if chroma != 1 {
			unitY = 1
		}
		left, right, top, bottom := r.ue(), r.ue(), r.ue(), r.ue()
		width -= (left + right) * unitX
		height -= (top + bottom) * unitY * (2 - frameOnly)
	}
	if r.bad || width <= 0 || height <= 0 || width > 16384 || height > 16384 {
		return 0, 0, bad
	}
	return width, height, nil
}
