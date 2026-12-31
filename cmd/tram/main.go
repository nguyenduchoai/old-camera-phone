// Lệnh tram chạy trạm trung tâm như một thiết bị riêng trong mạng Tailscale.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"old-camera-phone/hub"
	"old-camera-phone/retention"
	"old-camera-phone/tram"
)

func main() {
	cfg := hub.DefaultConfig()
	owners := flag.String("chu", "", "tài khoản Tailscale có toàn quyền, cách nhau bằng dấu phẩy (bắt buộc)")
	viewers := flag.String("nguoi-xem", "", "tài khoản Tailscale chỉ được xem, cách nhau bằng dấu phẩy")
	name := flag.String("ten", "tram", "tên máy trong mạng Tailscale; tên này bị ghi công khai khi cấp HTTPS")
	port := flag.Uint("cong", 41642, "cổng UDP cố định cho Tailscale, giúp dễ đi thẳng; 0 là tự chọn (41641 dành cho app Tailscale)")
	flag.StringVar(&cfg.DataDir, "du-lieu", cfg.DataDir, "thư mục lưu dữ liệu")
	keepGB := flag.Float64("giu-gb", float64(cfg.Keep.MaxBytes)/(1<<30), "giữ tối đa chừng này GB hình, tính chung mọi camera")
	keepDays := flag.Float64("giu-ngay", cfg.Keep.MaxAge.Hours()/24, "giữ hình tối đa chừng này ngày")
	flag.Parse()
	cfg.Owners, cfg.Viewers = strings.Split(*owners, ","), strings.Split(*viewers, ",")
	if strings.Trim(*owners, ", ") == "" {
		fmt.Fprintln(os.Stderr, "Thiếu -chu, ví dụ: tram -chu ten@example.com")
		os.Exit(2)
	}
	if *port > 65535 {
		fmt.Fprintln(os.Stderr, "-cong phải từ 0 tới 65535")
		os.Exit(2)
	}
	keep, err := keepLimits(*keepGB, *keepDays)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cfg.Keep = keep
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, *name, uint16(*port)); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

// keepLimits chặn mức quá nhỏ vì khởi động là xoá ngay: gõ nhầm 0 thì mất sạch hình cũ.
func keepLimits(gb, days float64) (retention.Limits, error) {
	if !(gb >= 1 && gb <= 1e6) {
		return retention.Limits{}, errors.New("-giu-gb phải từ 1 tới 1000000")
	}
	if !(days >= 1 && days <= 3650) {
		return retention.Limits{}, errors.New("-giu-ngay phải từ 1 tới 3650")
	}
	return retention.Limits{MaxBytes: int64(gb * (1 << 30)), MaxAge: time.Duration(days * 24 * float64(time.Hour))}, nil
}

func run(ctx context.Context, cfg hub.Config, name string, port uint16) error {
	warnIfPortTaken(port)
	log.Print("Đang vào mạng Tailscale.")
	return tram.Run(ctx, tram.Options{
		Hub: cfg, Name: name, Port: port,
		OnLogin: func(url string) {
			log.Printf("Lần đầu chạy, mở đường dẫn này để đăng nhập: %s", url)
		},
		OnReady: func(_ *hub.Hub, at tram.Address) {
			log.Printf("Giữ hình tối đa %.0f ngày hoặc %.0f GB, chạm mức nào trước thì xoá đoạn cũ nhất.", cfg.Keep.MaxAge.Hours()/24, float64(cfg.Keep.MaxBytes)/(1<<30))
			warnIfDiskSmall(cfg.DataDir, cfg.Keep.MaxBytes)
			if at.HTTPS {
				log.Printf("Trạm đã chạy: https://%s", at.Host)
				return
			}
			log.Printf("Trạm đã chạy, chỉ để xem: http://%s", at.IP)
			log.Print("Muốn điện thoại khác làm camera bằng trình duyệt thì bật HTTPS trong trang quản trị Tailscale rồi chạy lại trạm.")
		},
	})
}

// warnIfPortTaken báo trước khi cổng cố định đã bị chương trình khác dùng: Tailscale
// sẽ lặng lẽ đổi sang cổng ngẫu nhiên, còn luật mở cổng trên modem thì vẫn trỏ cổng cũ.
func warnIfPortTaken(port uint16) {
	if port == 0 {
		return
	}
	for _, network := range []string{"udp4", "udp6"} {
		c, err := net.ListenPacket(network, fmt.Sprintf(":%d", port))
		if errors.Is(err, syscall.EADDRINUSE) {
			log.Printf("Cổng UDP %d đang bị chương trình khác dùng. Tailscale sẽ tự chọn cổng khác, kết nối có thể phải đi vòng.", port)
			return
		}
		if err == nil {
			c.Close()
		}
	}
}
