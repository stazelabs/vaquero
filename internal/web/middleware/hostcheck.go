package middleware

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// hostRefusalBurst refusals are logged in each hostRefusalWindow, which
// starts at the first refusal; a test shortens the window.
const hostRefusalBurst = 5

var hostRefusalWindow = time.Minute

// refusalLog counts the Host refusals of the current window.
type refusalLog struct {
	logger     *slog.Logger
	window     time.Duration
	mu         sync.Mutex
	n          int // refusals in the window; 0: no window open
	suppressed int
}

// take counts one refusal and says whether to log it. The first refusal
// opens a window, and its end logs how many were left out.
func (l *refusalLog) take() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n == 0 {
		time.AfterFunc(l.window, l.end)
	}
	l.n++
	if l.n <= hostRefusalBurst {
		return true
	}
	l.suppressed++
	return false
}

func (l *refusalLog) end() {
	l.mu.Lock()
	n := l.suppressed
	l.n, l.suppressed = 0, 0
	l.mu.Unlock()
	if n > 0 {
		l.logger.Warn("more requests refused: unknown host", "count", n, "window", l.window.String())
	}
}

// HostCheck answers 403 to any request whose Host header (port and IPv6
// brackets removed, compared without case) is not in allowed.
//
// A local server has no sign-in, so the Host header is its defence against
// DNS rebinding: a page on another site can point its own hostname at
// 127.0.0.1 and have the browser fetch from this server, but the browser
// still sends that foreign hostname as Host.
//
// The refusals are logged, hostRefusalBurst a window at most: a scanner can
// send thousands, so the rest of a window are counted and logged as one
// line when it ends.
//
// A hosted server may listen on every interface (a container, VAQ-309), so
// with public set (the public host, hosted mode) the loopback names are
// accepted only from a loopback TCP peer: a client on the internet or a
// private network that sends "Host: localhost" is refused like any unknown
// Host, and never gets the loopback cookie side. The public host itself is
// accepted from any peer. An empty public (local mode, which binds loopback
// only) checks the Host alone.
//
// In hosted mode GET and HEAD /healthz pass whatever the Host: a host's own
// health check (fly's) arrives with the machine's private address as Host,
// and the answer reveals nothing (VAQ-296).
func HostCheck(allowed []string, public string, logger *slog.Logger) func(http.Handler) http.Handler {
	refusals := &refusalLog{logger: logger, window: hostRefusalWindow}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := hostOnly(r.Host)
			if public != "" && r.URL.Path == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
				next.ServeHTTP(w, r)
				return
			}
			if !slices.Contains(allowed, h) || (public != "" && h != public && !loopbackPeer(r)) {
				// The refusal comes before the request log, so it says so
				// itself. Only the Host is named (cut, since the client
				// chose it): a refusal is usually a rebinding attempt or a
				// proxy in front of a local server.
				if refusals.take() {
					logger.WarnContext(r.Context(), "request refused: unknown host", "host", cut(r.Host, 80),
						"method", r.Method, "path", redactPath(r.URL.Path), "request_id", GetRequestID(r.Context()))
				}
				http.Error(w, "unknown host", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// hostOnly lowercases host and strips any port and IPv6 brackets.
func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
}

// cut shortens s to at most n runes.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// loopbackPeer is whether the TCP peer is a loopback address (never read
// from a header).
func loopbackPeer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(strings.TrimSpace(host))
	return err == nil && a.Unmap().IsLoopback()
}
