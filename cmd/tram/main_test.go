package main

import (
	"math"
	"testing"
	"time"

	"old-camera-phone/hub"
)

func TestTuyChonGiuHinh(t *testing.T) {
	macDinh := hub.DefaultConfig().Keep
	if got, err := keepLimits(50, 7); err != nil || got != macDinh {
		t.Fatalf("50 GB, 7 ngày phải đúng bằng mặc định %+v, nhận %+v (%v)", macDinh, got, err)
	}
	if got, err := keepLimits(120.5, 14); err != nil || got.MaxBytes != 241<<29 || got.MaxAge != 14*24*time.Hour {
		t.Fatalf("120,5 GB, 14 ngày: %+v (%v)", got, err)
	}
	for _, sai := range [][2]float64{{0, 7}, {-5, 7}, {0.01, 7}, {50, 0}, {50, -1}, {math.NaN(), 7}, {50, math.Inf(1)}, {1e12, 7}} {
		if got, err := keepLimits(sai[0], sai[1]); err == nil {
			t.Errorf("%v phải bị từ chối, nhận %+v", sai, got)
		}
	}
}
