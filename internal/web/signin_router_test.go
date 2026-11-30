package web_test

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web"
	"github.com/stazelabs/vaquero/internal/web/static"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// Hosted mode's sign-in (VAQ-267). The env's public URL is https on a
// name the test client never uses unless it says so, so a request from the
// client is on a loopback Host and takes the loopback cookie.

const publicURL = "https://vq.example.com"

func hosted(t *testing.T) *webtest.Env { return webtest.NewHosted(t, publicURL) }

// signInPublic is what answers with no sign-in, as "METHOD route".
var signInPublic = map[string]bool{
	"GET /signin": true, "POST /signin": true, "GET /static/*": true,
	"GET /healthz": true, "GET /about/licenses": true,
}

// refused fails unless r is the gate's refusal: 401 with an empty body
// when asked by htmx or for JSON, else 303 to /signin; both no-store.
func refused(t *testing.T, what string, r *webtest.Response, quiet bool) {
	t.Helper()
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("%s: Cache-Control %q", what, r.Header.Get("Cache-Control"))
	}
	if quiet {
		if r.Status != http.StatusUnauthorized || r.Body != "" {
			t.Errorf("%s: %d %q, want an empty 401", what, r.Status, r.Body)
		}
		return
	}
	if r.Status != http.StatusSeeOther || !strings.HasPrefix(r.Location, "/signin") {
		t.Errorf("%s: %d Location %q, want 303 to /signin", what, r.Status, r.Location)
	}
}

var routeParam = regexp.MustCompile(`\{[^}]*\}`)

// Review focus 1: every route the router mounts, outside the public list,
// /api/v1 and /mcp, refuses a request with no sign-in; so do HEAD, the 404
// and 405 pages, encoded and unclean paths, and a bare attachment id.
func TestEveryWebRouteNeedsSignIn(t *testing.T) {
	e := hosted(t)
	c := e.Client()
	routes := 0
	err := chi.Walk(web.NewRouter(e.Deps).(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/api/v1") || strings.HasPrefix(route, "/mcp") || method == http.MethodConnect {
			return nil
		}
		if signInPublic[method+" "+route] || method == http.MethodHead && signInPublic["GET "+route] {
			return nil
		}
		routes++
		p := strings.ReplaceAll(routeParam.ReplaceAllString(route, "x"), "*", "x")
		var form url.Values
		if method != http.MethodGet && method != http.MethodHead {
			form = url.Values{"x": {"x"}}
		}
		what := method + " " + route
		refused(t, what, c.Send(method, p, form, nil), false)
		refused(t, what+" (htmx)", c.Send(method, p, form, http.Header{"Hx-Request": {"true"}}), true)
		refused(t, what+" (JSON)", c.Send(method, p, form, http.Header{"Accept": {"application/json"}}), true)
		if method == http.MethodGet {
			refused(t, "HEAD "+route, c.Send(http.MethodHead, p, nil, nil), false)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if routes < 100 {
		t.Fatalf("walked %d web routes", routes)
	}
	for _, p := range []string{"/nope", "/attachments/x", "/p/x/", "/%2e%2e/admin", "/static/../admin",
		"/signin/", "/about/licenses/", "/static/..%2f..%2fadmin", "/healthz/", "/api/v1x"} {
		refused(t, "GET "+p, c.Get(p), false)
		refused(t, "HEAD "+p, c.Head(p), false)
	}
	refused(t, "PUT /signin", c.Send(http.MethodPut, "/signin", url.Values{}, nil), false)
	refused(t, "DELETE /", c.Send(http.MethodDelete, "/", nil, nil), false)
	if r := c.Get("/nope"); !strings.Contains(r.Location, "next=%2Fnope") {
		t.Errorf("next: %q", r.Location)
	}
	// And the public list answers.
	for _, p := range []string{"/signin", "/healthz", "/about/licenses", static.URL("js/app.js")} {
		if r := c.Get(p); r.Status != 200 {
			t.Errorf("GET %s: %d", p, r.Status)
		}
	}
}

// A signed-out visitor's public pages read nothing of the tracker: no
// sidebar, no project, no owner's name.
func TestPublicPagesShowNoData(t *testing.T) {
	e := hosted(t)
	if _, err := e.Deps.Core.CreateProject(context.Background(), e.Deps.Actor.ID, core.ProjectInput{Key: "SEC", Name: "Secret plans"}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	for _, p := range []string{"/signin", "/about/licenses"} {
		r := c.Get(p)
		if r.Status != 200 {
			t.Fatalf("%s: %d", p, r.Status)
		}
		for _, bad := range []string{"Secret plans", "vq-sidebar", "data-profile-link", "Sign out"} {
			if strings.Contains(r.Body, bad) {
				t.Errorf("%s shows %q", p, bad)
			}
		}
		if !strings.Contains(r.Body, "/about/licenses") || !strings.Contains(r.Body, "Purple Bongo") {
			t.Errorf("%s: no footer", p)
		}
	}
	e.SignIn(c)
	if r := c.Get("/about/licenses"); !strings.Contains(r.Body, "Secret plans") || !strings.Contains(r.Body, "Sign out") {
		t.Fatal("signed in, the licences page has no sidebar")
	}
}

// A sign-in cookie never opens the API.
func TestAPIRefusesCookie(t *testing.T) {
	e := hosted(t)
	c := e.Client()
	e.SignIn(c)
	if r := c.Get("/"); r.Status != 200 {
		t.Fatalf("signed in: %d", r.Status)
	}
	if r := c.Get("/api/v1/projects"); r.Status != http.StatusUnauthorized {
		t.Fatalf("API with a cookie: %d", r.Status)
	}
	r := c.Send(http.MethodPost, "/mcp", nil, http.Header{"Content-Type": {"application/json"}})
	if r.Status != http.StatusUnauthorized {
		t.Fatalf("MCP with a cookie: %d", r.Status)
	}
	if r.Header.Get("Set-Cookie") != "" || r.Header.Get("Vary") == "Cookie" {
		t.Fatalf("MCP touched the cookie: %v", r.Header)
	}
}

// A token never opens a page.
func TestTokenOpensNoPage(t *testing.T) {
	e := hosted(t)
	r := e.Client().Send(http.MethodGet, "/", nil, http.Header{"Authorization": {"Bearer " + e.Token(t)}})
	if r.Status != http.StatusSeeOther || !strings.HasPrefix(r.Location, "/signin") {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
}

func TestSignInFlow(t *testing.T) {
	e := hosted(t)
	c := e.Client()
	r := c.Get("/signin")
	if r.Status != 200 || !strings.Contains(r.Body, "<title>Sign in") || !strings.Contains(r.Body, `name="password"`) ||
		!strings.Contains(r.Body, ">Sign in</button>") || strings.Contains(strings.ToLower(r.Body), "sign up") {
		t.Fatalf("sign-in page: %d", r.Status)
	}
	r = c.Post("/signin", url.Values{"password": {"not the password"}})
	if r.Status != 200 || !strings.Contains(html.UnescapeString(r.Body), "That password isn't right.") || r.Header.Get("Set-Cookie") != "" {
		t.Fatalf("wrong password: %d %v", r.Status, r.Header.Values("Set-Cookie"))
	}
	if strings.Contains(r.Body, "not the password") {
		t.Fatal("the page echoes the password")
	}
	r = c.Post("/signin", url.Values{"password": {e.Password}, "next": {"/my"}})
	if r.Status != http.StatusSeeOther || r.Location != "/my" {
		t.Fatalf("right password: %d %q", r.Status, r.Location)
	}
	ck := r.Header.Get("Set-Cookie")
	for _, want := range []string{"vq_signin=", "HttpOnly", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(ck, want) {
			t.Fatalf("cookie %q lacks %s", ck, want)
		}
	}
	if r = c.Get("/"); r.Status != 200 || !strings.Contains(r.Body, `action="/signout"`) {
		t.Fatalf("signed in: %d", r.Status)
	}
	if r = c.Get("/signin"); r.Status != http.StatusSeeOther || r.Location != "/" {
		t.Fatalf("sign-in page when signed in: %d %q", r.Status, r.Location)
	}
	if r = c.Get("/profile"); !strings.Contains(r.Body, "Signed-in browsers") || !strings.Contains(r.Body, "Sign out of every browser") {
		t.Fatal("no signed-in browsers section")
	}
	r = c.Post("/signout", nil)
	if r.Status != http.StatusSeeOther || r.Location != "/signin" {
		t.Fatalf("sign out: %d %q", r.Status, r.Location)
	}
	if f := c.Follow(r); f.Status != 200 || !strings.Contains(f.Body, "Signed out.") {
		t.Fatalf("after sign out: %d", f.Status)
	}
	if r = c.Get("/"); r.Status != http.StatusSeeOther {
		t.Fatalf("after sign out /: %d", r.Status)
	}
}

// Review focus 2: next lands only on a path on this site, never the
// sign-in page.
func TestSignInNext(t *testing.T) {
	e := hosted(t)
	for next, want := range map[string]string{
		"//evil.example": "/", `/\evil`: "/", "https://evil.example": "/", "/%0d%0a": "/",
		"/signin": "/", "": "/", "/\t/evil.example": "/", "/%2f%2fevil.example": "/", "/signin?next=/x": "/",
		"/p/VAQ/board?x=1": "/p/VAQ/board?x=1",
	} {
		r := e.Client().Post("/signin", url.Values{"password": {e.Password}, "next": {next}})
		if r.Status != http.StatusSeeOther || r.Location != want {
			t.Errorf("next %q: %d %q, want %q", next, r.Status, r.Location, want)
		}
	}
	// The gate carries a page's address through the sign-in page.
	c := e.Client()
	r := c.Get("/p/VAQ/board?x=1")
	if r.Location != "/signin?next=%2Fp%2FVAQ%2Fboard%3Fx%3D1" {
		t.Fatalf("gate: %q", r.Location)
	}
	if f := c.Follow(r); !strings.Contains(f.Body, `name="next" value="/p/VAQ/board?x=1"`) {
		t.Fatal("the sign-in page drops next")
	}
	if f := c.Get("/signin?next=//evil.example"); strings.Contains(f.Body, `name="next"`) {
		t.Fatal("the sign-in page carries a foreign next")
	}
}

func TestSignInRateLimited(t *testing.T) {
	e := hosted(t)
	c := e.Client()
	for i := range 5 {
		if r := c.Post("/signin", url.Values{"password": {"wrong password " + string(rune('a'+i))}}); r.Status != 200 {
			t.Fatalf("try %d: %d", i+1, r.Status)
		}
	}
	r := c.Post("/signin", url.Values{"password": {e.Password}})
	if r.Status != http.StatusTooManyRequests || !strings.Contains(r.Body, "Too many tries. Wait a minute and try again.") || r.Header.Get("Set-Cookie") != "" {
		t.Fatalf("6th try: %d", r.Status)
	}
	e.SetClock(webtest.Start.Add(61 * time.Second))
	if r := c.Post("/signin", url.Values{"password": {e.Password}}); r.Status != http.StatusSeeOther {
		t.Fatalf("a minute later: %d", r.Status)
	}
}

// Right passwords give their try back.
func TestSignInRightPasswordsNotCounted(t *testing.T) {
	e := hosted(t)
	for range 8 {
		e.SignIn(e.Client())
	}
}

func TestSignOutAllEndsOthers(t *testing.T) {
	e := hosted(t)
	a, b := e.Client(), e.Client()
	e.SignIn(a)
	e.SignIn(b)
	r := a.Post("/profile/signout-all", nil)
	if r.Status != http.StatusSeeOther || r.Location != "/signin" {
		t.Fatalf("sign out of every browser: %d %q", r.Status, r.Location)
	}
	if f := a.Follow(r); !strings.Contains(f.Body, "Signed out of every browser.") {
		t.Fatal("no toast")
	}
	for name, c := range map[string]*webtest.Client{"a": a, "b": b} {
		if r := c.Get("/"); r.Status != http.StatusSeeOther {
			t.Fatalf("%s after: %d", name, r.Status)
		}
	}
	// Signing in again works, later.
	e.SetClock(webtest.Start.Add(time.Second))
	e.SignIn(b)
	if r := b.Get("/"); r.Status != 200 {
		t.Fatalf("signed in again: %d", r.Status)
	}
}

// Review focus 5: a password change ends a sign-in, even when its row is
// written back afterwards (an in-flight request saving its session).
func TestPasswordChangeEndsSignIns(t *testing.T) {
	e := hosted(t)
	c := e.Client()
	e.SignIn(c)
	if r := c.Get("/"); r.Status != 200 {
		t.Fatalf("signed in: %d", r.Status)
	}
	ctx := context.Background()
	var token string
	var data []byte
	var expiry float64
	if err := e.DB.R.QueryRowContext(ctx, `SELECT token, data, expiry FROM web_sessions`).Scan(&token, &data, &expiry); err != nil {
		t.Fatal(err)
	}
	e.SetClock(webtest.Start.Add(time.Second))
	if err := e.Deps.Core.SetPassword(ctx, e.Deps.Actor.ID, "another password here"); err != nil {
		t.Fatal(err)
	}
	if r := c.Get("/"); r.Status != http.StatusSeeOther {
		t.Fatalf("after the change: %d", r.Status)
	}
	if _, err := e.DB.W.ExecContext(ctx, `INSERT INTO web_sessions (token, data, expiry) VALUES (?, ?, ?)`, token, data, expiry); err != nil {
		t.Fatal(err)
	}
	if r := c.Get("/"); r.Status != http.StatusSeeOther {
		t.Fatalf("written back: %d", r.Status)
	}
	e.SetClock(webtest.Start.Add(2 * time.Second))
	if r := c.Post("/signin", url.Values{"password": {"another password here"}}); r.Status != http.StatusSeeOther {
		t.Fatalf("new password: %d", r.Status)
	}
	if r := c.Get("/"); r.Status != 200 {
		t.Fatalf("signed in again: %d", r.Status)
	}
}

func TestHSTSOnlyOnPublicHTTPS(t *testing.T) {
	e := hosted(t)
	c := e.Client()
	if got := c.Send(http.MethodGet, "/healthz", nil, http.Header{"Host": {"vq.example.com"}}).Header.Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Fatalf("public Host: %q", got)
	}
	if got := c.Get("/healthz").Header.Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("loopback Host: %q", got)
	}
	if got := webtest.New(t).Client().Get("/healthz").Header.Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("local mode: %q", got)
	}
	if got := webtest.NewHosted(t, "http://localhost:7999").Client().Send(http.MethodGet, "/healthz", nil,
		http.Header{"Host": {"localhost:7999"}}).Header.Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("http public URL: %q", got)
	}
}

func TestPublicHostSameOrigin(t *testing.T) {
	e := hosted(t)
	c := e.Client()
	r := c.Send(http.MethodPost, "/signin", url.Values{"password": {"wrong one here"}}, http.Header{
		"Host": {"vq.example.com"}, "Origin": {"https://vq.example.com"}, "Sec-Fetch-Site": {"same-origin"}})
	if r.Status != 200 || !strings.Contains(html.UnescapeString(r.Body), "That password isn't right.") {
		t.Fatalf("same origin: %d", r.Status)
	}
	r = c.Send(http.MethodPost, "/signin", url.Values{"password": {e.Password}}, http.Header{
		"Host": {"vq.example.com"}, "Origin": {"https://evil.example"}, "Sec-Fetch-Site": {"cross-site"}})
	if r.Status != http.StatusForbidden {
		t.Fatalf("cross site: %d", r.Status)
	}
	// The public https Host gets the __Host- cookie, Secure.
	r = c.Send(http.MethodPost, "/signin", url.Values{"password": {e.Password}}, http.Header{"Host": {"vq.example.com"}})
	if ck := r.Header.Get("Set-Cookie"); !strings.HasPrefix(ck, "__Host-vq_signin=") || !strings.Contains(ck, "Secure") {
		t.Fatalf("public cookie: %q", ck)
	}
}

// Local mode didn't move: no sign-in page, no cookie, no Sign out.
func TestLocalModeHasNoSignIn(t *testing.T) {
	e := webtest.New(t)
	c := e.Client()
	if r := c.Get("/signin"); r.Status != http.StatusNotFound {
		t.Fatalf("/signin: %d", r.Status)
	}
	if r := c.Post("/signout", nil); r.Status == http.StatusSeeOther && r.Location == "/signin" {
		t.Fatal("/signout signs out")
	}
	r := c.Get("/")
	if r.Status != 200 || r.Header.Get("Set-Cookie") != "" || r.Header.Get("Vary") == "Cookie" {
		t.Fatalf("/: %d %v", r.Status, r.Header)
	}
	if strings.Contains(r.Body, "Sign out") || strings.Contains(r.Body, "/signout") {
		t.Fatal("local mode shows Sign out")
	}
	if r := c.Get("/profile"); strings.Contains(r.Body, "Signed-in browsers") {
		t.Fatal("local mode shows signed-in browsers")
	}
}
