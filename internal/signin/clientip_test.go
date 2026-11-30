package signin

import (
	"net/http/httptest"
	"testing"

	"github.com/stazelabs/vaquero/internal/config"
)

func TestClientIP(t *testing.T) {
	pub := hostedCfg(t, "https://vq.example.com")
	xff := pub
	xff.ClientIPHeader = "X-Forwarded-For"
	fly := pub
	fly.ClientIPHeader = "Fly-Client-IP"
	for _, c := range []struct {
		name   string
		cfg    config.Config
		host   string
		peer   string
		header string
		value  string
		want   string
	}{
		{"header unset", pub, "vq.example.com", "9.9.9.9:1234", "X-Forwarded-For", "1.1.1.1", "9.9.9.9"},
		{"last forwarded entry", xff, "vq.example.com", "9.9.9.9:1234", "X-Forwarded-For", "1.1.1.1, 2.2.2.2", "2.2.2.2"},
		{"loopback host ignores it", xff, "127.0.0.1:7999", "9.9.9.9:1234", "X-Forwarded-For", "1.1.1.1, 2.2.2.2", "9.9.9.9"},
		{"junk", xff, "vq.example.com", "9.9.9.9:1234", "X-Forwarded-For", "junk", "9.9.9.9"},
		{"junk last entry", xff, "vq.example.com", "9.9.9.9:1234", "X-Forwarded-For", "1.1.1.1, junk", "9.9.9.9"},
		{"absent", xff, "vq.example.com", "9.9.9.9:1234", "", "", "9.9.9.9"},
		{"whole value", fly, "vq.example.com", "9.9.9.9:1234", "Fly-Client-IP", "3.3.3.3", "3.3.3.3"},
		{"ipv6 header", fly, "vq.example.com", "9.9.9.9:1234", "Fly-Client-IP", "2001:db8::1", "2001:db8::1"},
		{"ipv6 zone dropped", fly, "vq.example.com", "9.9.9.9:1234", "Fly-Client-IP", "fe80::1%eth0", "fe80::1"},
		{"ipv6 peer", pub, "127.0.0.1:7999", "[::1]:5555", "", "", "::1"},
		{"no port", pub, "127.0.0.1:7999", "9.9.9.9", "", "", "9.9.9.9"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "http://"+c.host+"/", nil)
			r.RemoteAddr = c.peer
			if c.header != "" {
				r.Header.Set(c.header, c.value)
			}
			if got := ClientIP(r, c.cfg); got != c.want {
				t.Errorf("ClientIP = %q, want %q", got, c.want)
			}
		})
	}
}
