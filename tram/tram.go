// Package tram ghép trạm với Tailscale: vào mạng, mở cổng, rồi chạy tới khi được bảo dừng.
// Chương trình trên máy tính và app Android Host dùng chung gói này.
package tram

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"old-camera-phone/hub"
	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
)

const mediaPort = 9000

type Options struct {
	Hub  hub.Config
	Name string // tên máy trong mạng Tailscale
	Port uint16 // cổng UDP của Tailscale; 0 là tự chọn
	// OwnerIsLogin lấy chính tài khoản vừa đăng nhập Tailscale trên máy này làm chủ,
	// để app không phải bắt người dùng gõ email.
	OwnerIsLogin bool
	// ControlURL trỏ tới máy điều phối khác (Headscale); rỗng là của Tailscale.
	ControlURL string

	OnLogin func(url string)             // cần người dùng mở đường dẫn này để đăng nhập
	OnReady func(h *hub.Hub, at Address) // đã vào mạng và nhận kết nối
}

// Address là những cách gọi tới trạm từ trong mạng Tailscale.
type Address struct {
	IP    netip.Addr
	Host  string // tên đầy đủ, rỗng nếu mạng tắt MagicDNS
	Owner string
	HTTPS bool // mạng đã bật chứng chỉ; trình duyệt chỉ cho điện thoại khác làm camera khi có HTTPS
}

// Run chạy trạm tới khi ctx bị huỷ.
func Run(ctx context.Context, o Options) error {
	dir := filepath.Join(o.Hub.DataDir, "tailscale")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	ts := &tsnet.Server{Dir: dir, Hostname: o.Name, Port: o.Port, ControlURL: o.ControlURL, UserLogf: func(string, ...any) {}}
	defer ts.Close()
	if err := ts.Start(); err != nil {
		return err
	}
	lc, err := ts.LocalClient()
	if err != nil {
		return err
	}
	st, err := waitRunning(ctx, lc, o.OnLogin)
	if err != nil {
		return err
	}
	at, err := addressOf(st)
	if err != nil {
		return err
	}
	if o.OwnerIsLogin {
		if at.Owner == "" {
			return errors.New("máy này đăng nhập bằng thẻ thiết bị nên không biết ai là chủ")
		}
		o.Hub.Owners = append(o.Hub.Owners, at.Owner)
	}

	media, err := ts.ListenPacket("udp", netip.AddrPortFrom(at.IP, mediaPort).String())
	if err != nil {
		return err
	}
	defer media.Close()
	rtc, err := hub.NewRTC(media)
	if err != nil {
		return err
	}
	o.Hub.Client = ts.HTTPClient()
	h, err := hub.New(o.Hub, hub.Tailscale{Client: lc}, rtc)
	if err != nil {
		return err
	}
	defer h.Close()

	// Cổng 80 vẫn được Tailscale mã hoá trên đường đi. Nó có mặt để xem được ngay cả khi
	// chủ mạng chưa bật chứng chỉ HTTPS.
	plain, err := ts.Listen("tcp", ":80")
	if err != nil {
		return err
	}
	listeners := []net.Listener{plain}
	if at.HTTPS = len(ts.CertDomains()) > 0; at.HTTPS {
		secure, err := ts.ListenTLS("tcp", ":443")
		if err != nil {
			return err
		}
		listeners = append(listeners, secure)
	}
	// Đường báo mở mãi không tự hết, nên phải cắt trước; không thì mỗi lần tắt đều chờ hết 5 giây bên dưới.
	serving, endRequests := context.WithCancel(context.Background())
	defer endRequests()
	srv := &http.Server{BaseContext: func(net.Listener) context.Context { return serving }, Handler: OnlyNames(at.names(), h.Handler()), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, len(listeners))
	for _, l := range listeners {
		go func() { failed <- srv.Serve(l) }()
	}
	if o.OnReady != nil {
		o.OnReady(h, at)
	}
	select {
	case err = <-failed:
	case <-ctx.Done():
		err = nil
	}
	endRequests()
	bye, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(bye)
	return err
}

// waitRunning chờ vào được mạng, và báo đường dẫn đăng nhập mỗi khi nó đổi.
func waitRunning(ctx context.Context, lc *local.Client, onLogin func(string)) (*ipnstate.Status, error) {
	told := ""
	for {
		st, err := lc.StatusWithoutPeers(ctx)
		if err != nil && ctx.Err() == nil {
			return nil, err
		}
		if err == nil {
			if st.BackendState == ipn.Running.String() && len(st.TailscaleIPs) > 0 {
				return st, nil
			}
			if st.AuthURL != "" && st.AuthURL != told && onLogin != nil {
				told = st.AuthURL
				onLogin(told)
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func addressOf(st *ipnstate.Status) (Address, error) {
	var at Address
	for _, ip := range st.TailscaleIPs {
		if ip.Is4() {
			at.IP = ip
		}
	}
	if !at.IP.IsValid() {
		return at, errors.New("Tailscale không cấp địa chỉ IPv4 cho trạm")
	}
	if st.Self != nil {
		at.Host = strings.TrimSuffix(st.Self.DNSName, ".")
		if u, ok := st.User[st.Self.UserID]; ok && (st.Self.Tags == nil || st.Self.Tags.Len() == 0) {
			at.Owner = u.LoginName
		}
	}
	return at, nil
}

func (a Address) names() []string {
	names := []string{a.IP.String()}
	if a.Host != "" {
		short, _, _ := strings.Cut(a.Host, ".")
		names = append(names, a.Host, short)
	}
	return names
}

// OnlyNames chỉ nhận yêu cầu gọi đúng tên của trạm. Trạm nhận người theo địa chỉ máy gọi tới, nên
// thiếu bước này thì một trang web lạ có thể trỏ tên miền của nó về địa chỉ trạm rồi đọc hình
// bằng quyền của chính người đang mở trang đó.
func OnlyNames(names []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !slices.Contains(names, strings.ToLower(strings.TrimSuffix(host, "."))) {
			http.Error(w, "sai địa chỉ trạm", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}
