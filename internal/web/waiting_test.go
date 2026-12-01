package web_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stazelabs/vaquero/internal/web"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-296: with no password a hosted server answers /healthz and the
// password route, and 503 with the one sentence to everything else, a valid
// token included.
func TestWaitingAnswersOnlyHealthAndThePasswordRoute(t *testing.T) {
	e := webtest.NewWaiting(t, "https://vq.example.com")
	tok := e.Token(t)
	c := e.Client()
	for _, path := range []string{"/", "/signin", "/p/VAQ/board", "/static/css/tailwind.css", "/events/stream", "/nope"} {
		r := c.Get(path)
		if r.Status != 503 || r.Body != web.NeedPassword || r.Header.Get("Set-Cookie") != "" ||
			r.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("GET %s: %d %q %q", path, r.Status, r.Body, r.Header.Get("Set-Cookie"))
		}
	}
	for _, path := range []string{"/api/v1/me", "/api/v1/projects"} {
		if r := c.API("GET", path, tok, nil); r.Status != 503 || r.Body != web.NeedPassword {
			t.Errorf("API %s with a token: %d %q", path, r.Status, r.Body)
		}
	}
	if r := c.API("POST", "/mcp", tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); r.Status != 503 || r.Body != web.NeedPassword {
		t.Errorf("/mcp: %d %q", r.Status, r.Body)
	}
	if r := c.Get("/healthz"); r.Status != 200 {
		t.Errorf("/healthz: %d", r.Status)
	}
	// The password route keeps its rules: no token is a 401, a minted token
	// is not the local one.
	if r := c.API("PUT", "/api/v1/me/password", "", map[string]string{"password": "correct horse battery"}); r.Status != 401 {
		t.Errorf("no token: %d %q", r.Status, r.Body)
	}
	if r := c.API("PUT", "/api/v1/me/password", tok, map[string]string{"password": "correct horse battery"}); r.Status != 422 {
		t.Errorf("a minted token: %d %q", r.Status, r.Body)
	}
	if r := c.Get("/signin"); r.Status != 503 {
		t.Errorf("still waiting after refused attempts: %d", r.Status)
	}
}

// Once the password is set through the route, the same server serves its
// normal hosted router: pages need a sign-in, and the password works.
func TestWaitingSwitchesWhenThePasswordIsSet(t *testing.T) {
	e := webtest.NewWaiting(t, "https://vq.example.com")
	tok := e.Token(t)
	if err := os.WriteFile(filepath.Join(e.Deps.Cfg.DataDir, "token"), []byte(tok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	if r := c.API("PUT", "/api/v1/me/password", tok, map[string]string{"password": "short"}); r.Status != 422 {
		t.Fatalf("a short password: %d %q", r.Status, r.Body)
	}
	if r := c.Get("/signin"); r.Status != 503 {
		t.Fatalf("a refused password switched the server: %d", r.Status)
	}
	if r := c.API("PUT", "/api/v1/me/password", tok, map[string]string{"password": webtest.HostedPassword}); r.Status != 204 {
		t.Fatalf("set: %d %q", r.Status, r.Body)
	}
	select {
	case <-e.Waiting.Ready:
	default:
		t.Fatal("not switched")
	}
	if r := c.Get("/signin"); r.Status != 200 {
		t.Errorf("/signin: %d", r.Status)
	}
	if r := c.Get("/"); r.Status != 303 {
		t.Errorf("a page without a sign-in: %d", r.Status)
	}
	if r := c.API("GET", "/api/v1/me", tok, nil); r.Status != 200 {
		t.Errorf("the API after the switch: %d", r.Status)
	}
	e.Password = webtest.HostedPassword
	e.SignIn(c)
}

// Requests in flight while the switch happens each get a whole answer from
// one handler or the other, never a failure.
func TestWaitingSwitchWithRequestsInFlight(t *testing.T) {
	e := webtest.NewWaiting(t, "https://vq.example.com")
	tok := e.Token(t)
	if err := os.WriteFile(filepath.Join(e.Deps.Cfg.DataDir, "token"), []byte(tok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	bad := make(chan int, 64)
	stop := make(chan struct{})
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				rec := httptest.NewRecorder()
				req := httptest.NewRequest("GET", "/signin", nil)
				req.Host = "127.0.0.1"
				req.RemoteAddr = "127.0.0.1:1"
				e.Waiting.ServeHTTP(rec, req)
				if rec.Code != http.StatusServiceUnavailable && rec.Code != http.StatusOK {
					bad <- rec.Code
				}
			}
		})
	}
	r := e.Client().API("PUT", "/api/v1/me/password", tok, map[string]string{"password": webtest.HostedPassword})
	close(stop)
	wg.Wait()
	close(bad)
	if r.Status != 204 {
		t.Fatalf("set: %d %q", r.Status, r.Body)
	}
	for code := range bad {
		t.Errorf("a request in flight got %d", code)
	}
}

// VAQ-296: the waiting handler carries the normal router's headers, answers
// HEAD /healthz, takes /healthz from any Host (fly's check) and nothing else
// from one, and the password event records its origin.
func TestWaitingHealthHeadersAndOrigin(t *testing.T) {
	e := webtest.NewWaiting(t, "https://vq.example.com")
	tok := e.Token(t)
	if err := os.WriteFile(filepath.Join(e.Deps.Cfg.DataDir, "token"), []byte(tok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	if r := c.Send("HEAD", "/healthz", nil, nil); r.Status != 200 {
		t.Errorf("HEAD /healthz: %d", r.Status)
	}
	if r := c.Get("/signin"); r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("a 503 lacks the security headers: %v", r.Header)
	}
	privateHost := func(method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Host, req.RemoteAddr = "172.19.3.2:8080", "172.19.3.1:5555"
		rec := httptest.NewRecorder()
		e.Waiting.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := privateHost("GET", "/healthz"); got != 200 {
		t.Errorf("/healthz with a private Host: %d", got)
	}
	if got := privateHost("GET", "/signin"); got != 403 {
		t.Errorf("another path with a private Host: %d", got)
	}
	c.Header = http.Header{"Vaquero-Client": {"vaquero-cli/9.9.9"}}
	if r := c.API("PUT", "/api/v1/me/password", tok, map[string]string{"password": webtest.HostedPassword}); r.Status != 204 {
		t.Fatalf("set: %d %q", r.Status, r.Body)
	}
	var meta string
	if err := e.DB.R.QueryRow(`SELECT meta FROM events WHERE kind = 'owner.password_set'`).Scan(&meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(meta, `"surface":"cli"`) || !strings.Contains(meta, "vaquero-cli/9.9.9") {
		t.Errorf("the password event's origin: %s", meta)
	}
}
