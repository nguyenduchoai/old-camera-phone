package mobile

import (
	"net"

	"github.com/wlynxg/anet"
	"tailscale.com/net/netmon"
)

// Từ Android 11, app thường không được hỏi danh sách cổng mạng theo cách của Go,
// nên Tailscale phải được chỉ một cách khác, nếu không nó tưởng máy không có mạng.
func init() {
	netmon.RegisterInterfaceGetter(func() ([]netmon.Interface, error) {
		list, err := anet.Interfaces()
		if err != nil {
			return nil, err
		}
		out := make([]netmon.Interface, len(list))
		for i := range list {
			addrs, err := anet.InterfaceAddrsByInterface(&list[i])
			if err != nil {
				addrs = []net.Addr{}
			}
			out[i] = netmon.Interface{Interface: &list[i], AltAddrs: addrs}
		}
		return out, nil
	})
}

// NetworkChanged được app gọi khi Android đổi giữa Wi-Fi và 4G.
func NetworkChanged(name, gateway string) {
	netmon.UpdateLastKnownDefaultGateway(gateway)
	netmon.UpdateLastKnownDefaultRouteInterface(name)
}
