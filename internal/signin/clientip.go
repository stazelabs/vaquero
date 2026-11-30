package signin

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/stazelabs/vaquero/internal/config"
)

// ClientIP is the address the limiter and the log know r by. When
// VQ_CLIENT_IP_HEADER is set and r's Host is the public host, it comes from
// that header: the last comma-separated entry for X-Forwarded-For (the one
// the nearest proxy appended), the whole value for any other header. It must
// parse as an IP address. Otherwise, or when it doesn't, it is the peer.
func ClientIP(r *http.Request, cfg config.Config) string {
	if h := cfg.ClientIPHeader; h != "" && cfg.PublicHost() != "" && hostOf(r) == cfg.PublicHost() {
		v := strings.Join(r.Header.Values(h), ",")
		if http.CanonicalHeaderKey(h) == "X-Forwarded-For" {
			if i := strings.LastIndex(v, ","); i >= 0 {
				v = v[i+1:]
			}
		}
		if a, err := netip.ParseAddr(strings.TrimSpace(v)); err == nil {
			return a.Unmap().WithZone("").String()
		}
	}
	return peer(r)
}

// Loopback reports whether r is on a loopback Host: anything but the public
// host (HostCheck has refused every other name). The limiter keeps the
// laptop's own total of tries apart from the public host's (VAQ-302).
func Loopback(r *http.Request, cfg config.Config) bool {
	return cfg.PublicHost() == "" || hostOf(r) != cfg.PublicHost()
}
