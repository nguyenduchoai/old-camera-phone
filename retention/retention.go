// Package retention quyết định đoạn ghi hình nào phải xoá để ổ đĩa không đầy.
package retention

import (
	"slices"
	"time"
)

type Segment struct {
	Path    string
	Start   time.Time
	Bytes   int64
	Writing bool // đang ghi dở
}

type Limits struct {
	MaxBytes int64
	MaxAge   time.Duration
}

// DefaultLimits: giữ tối đa 7 ngày và 50 GB, chạm mức nào trước thì xoá theo mức đó.
func DefaultLimits() Limits {
	return Limits{MaxBytes: 50 << 30, MaxAge: 7 * 24 * time.Hour}
}

// ToDelete trả về các đoạn cần xoá, cũ nhất trước.
func ToDelete(segs []Segment, now time.Time, lim Limits) []string {
	var total int64
	for _, s := range segs {
		total += s.Bytes
	}
	oldest := slices.Clone(segs)
	slices.SortStableFunc(oldest, func(a, b Segment) int { return a.Start.Compare(b.Start) })
	var del []string
	for _, s := range oldest {
		if s.Writing || now.Sub(s.Start) <= lim.MaxAge && total <= lim.MaxBytes {
			continue
		}
		del = append(del, s.Path)
		total -= s.Bytes
	}
	return del
}
