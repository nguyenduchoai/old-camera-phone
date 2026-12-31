//go:build darwin || linux

package main

import (
	"io/fs"
	"log"
	"path/filepath"
	"strings"
	"syscall"
)

// warnIfDiskSmall báo sớm khi ổ đĩa không đủ chỗ cho mức giữ hình đã khai: ổ đầy trước
// khi chạm mức thì trạm không ghi thêm được, dù vẫn xem trực tiếp được.
func warnIfDiskSmall(dir string, keep int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return
	}
	var used int64
	filepath.WalkDir(filepath.Join(dir, "recordings"), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(d.Name(), ".mp4") {
			if info, err := d.Info(); err == nil {
				used += info.Size()
			}
		}
		return nil
	})
	free := int64(st.Bavail) * int64(st.Bsize)
	if need := keep - used; free < need {
		log.Printf("Ổ đĩa chỉ còn trống %d GB, cần thêm %d GB để giữ đủ mức đã khai. Giảm -giu-gb hoặc dọn bớt.", free>>30, need>>30)
	}
}
