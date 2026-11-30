//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	cdplog "github.com/chromedp/cdproto/log"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The browser every test opens its tabs in, started once by TestMain.
var (
	browserCtx context.Context
	skipReason string
)

// wait bounds every wait on the page; a test that needs longer is broken.
const wait = 10 * time.Second

func TestMain(m *testing.M) { os.Exit(runMain(m)) }

func runMain(m *testing.M) int {
	path := findChrome()
	if path == "" {
		if os.Getenv("VQ_E2E_REQUIRE_CHROME") != "" {
			fmt.Fprintln(os.Stderr, "e2e: no Chrome or Chromium found, and VQ_E2E_REQUIRE_CHROME is set")
			return 1
		}
		skipReason = "no Chrome or Chromium found: install Google Chrome to run the browser tests"
		return m.Run()
	}
	dir, err := os.MkdirTemp("", "vaquero-e2e-chrome-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(path),
		chromedp.UserDataDir(dir), // its own profile, never the person's
		chromedp.WindowSize(1280, 800),
		chromedp.DisableGPU,
	)
	if runtime.GOOS == "linux" {
		// CI runners may refuse Chrome's sandbox; the tabs only open the
		// tests' own loopback servers.
		opts = append(opts, chromedp.NoSandbox)
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	if err := chromedp.Do(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: start Chrome:", err)
		return 1
	}
	browserCtx = ctx
	code := m.Run()
	// Close the browser and wait for it to exit before the profile goes.
	if err := chromedp.Cancel(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: stop Chrome:", err)
	}
	return code
}

// findChrome is the installed Chrome or Chromium, or "".
func findChrome() string {
	var candidates []string
	if runtime.GOOS == "darwin" {
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	}
	candidates = append(candidates, "google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome")
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return ""
}

// page is one test's tab, in a browser context of its own (no cookies
// shared with another test), on env's server.
type page struct {
	t   *testing.T
	ctx context.Context
	env *webtest.Env
	srv *recorder

	mu       sync.Mutex
	problems []string // uncaught exceptions and CSP refusals
}

// open starts a tab at width × height CSS pixels, light scheme.
func open(t *testing.T, env *webtest.Env, width, height int64) *page {
	t.Helper()
	if browserCtx == nil {
		t.Skip(skipReason)
	}
	tctx, cancelTimeout := context.WithTimeout(browserCtx, 90*time.Second)
	ctx, cancel := chromedp.NewContext(tctx, chromedp.WithNewBrowserContext())
	p := &page{t: t, ctx: ctx, env: env, srv: record(t, env)}
	t.Cleanup(func() {
		cancel()
		cancelTimeout()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, s := range p.problems {
			t.Errorf("page: %s", s)
		}
	})
	if err := chromedp.Listen(ctx, func(ev any) {
		var msg string
		switch e := ev.(type) {
		case *cdpruntime.EventExceptionThrown:
			msg = (&chromedp.ExceptionError{ExceptionDetails: e.ExceptionDetails}).Error()
		case *cdplog.EventEntryAdded:
			if e.Entry.Source == cdplog.EntrySourceSecurity {
				msg = "security: " + e.Entry.Text
			}
		}
		if msg != "" {
			p.mu.Lock()
			p.problems = append(p.problems, msg)
			p.mu.Unlock()
		}
	}); err != nil {
		t.Fatalf("listen: %v", err)
	}
	if _, err := chromedp.Call(ctx, cdplog.Enable, cdp.Empty{}); err != nil {
		t.Fatalf("log enable: %v", err)
	}
	p.viewport(width, height)
	p.scheme("light")
	return p
}

// viewport sets the page's true width and height in CSS pixels.
func (p *page) viewport(width, height int64) {
	p.t.Helper()
	if _, err := chromedp.Call(p.ctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
		Width: width, Height: height, DeviceScaleFactor: 1,
	}); err != nil {
		p.t.Fatalf("viewport %d×%d: %v", width, height, err)
	}
}

// scheme sets prefers-color-scheme to "light" or "dark".
func (p *page) scheme(s string) {
	p.t.Helper()
	if _, err := chromedp.Call(p.ctx, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
		Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: s}},
	}); err != nil {
		p.t.Fatalf("scheme %s: %v", s, err)
	}
}

// do runs the actions, failing the test on an error.
func (p *page) do(actions ...chromedp.Action[chromedp.Void]) {
	p.t.Helper()
	if err := chromedp.Do(p.ctx, actions...); err != nil {
		p.t.Fatal(err)
	}
}

// goTo loads path and waits for app.js to have run.
func (p *page) goTo(path string) {
	p.t.Helper()
	p.do(chromedp.Navigate(p.env.Server.URL + path))
	p.until(`document.readyState === "complete" && typeof window.vqToast === "function"`)
}

// eval runs js and decodes its value.
func eval[T any](p *page, js string) T {
	p.t.Helper()
	v, err := chromedp.Run(p.ctx, chromedp.Evaluate[T](js))
	if err != nil {
		p.t.Fatalf("eval %s: %v", js, err)
	}
	return v
}

// until waits for the JavaScript condition to hold.
func (p *page) until(cond string) {
	p.t.Helper()
	if _, err := chromedp.Run(p.ctx, chromedp.Poll[bool](cond, chromedp.WithPollingTimeout(wait))); err != nil {
		p.t.Fatalf("waiting for %s: %v", strings.Join(strings.Fields(cond), " "), err)
	}
}

// reloaded waits for a navigation the page started itself (a redirect, an
// HX-Refresh) to land on a page where cond holds. The old page is marked
// first, so a stale page that already met cond doesn't count.
func (p *page) reloaded(trigger func(), cond string) {
	p.t.Helper()
	eval[bool](p, `window.vqOldPage = true`)
	trigger()
	deadline := time.Now().Add(wait)
	full := `document.readyState === "complete" && !window.vqOldPage && typeof window.vqToast === "function" && (` + cond + `)`
	for {
		// The old page's context is torn down mid-poll; a navigation error
		// means try again on the new one.
		ok, err := chromedp.Run(p.ctx, chromedp.Poll[bool](full, chromedp.WithPollingTimeout(time.Until(deadline))))
		if err == nil && ok {
			return
		}
		if time.Now().After(deadline) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, chromedp.ErrPollingTimeout) {
			st, _ := chromedp.Run(p.ctx, chromedp.Evaluate[string](`JSON.stringify({u: location.href, old: !!window.vqOldPage, rs: document.readyState, toast: (document.getElementById("vq-toast")||{}).textContent, dlg: (document.getElementById("vq-confirm")||{}).open, posts: window.vqPosts, active: document.activeElement && document.activeElement.outerHTML.slice(0, 80)})`))
			p.t.Fatalf("waiting for a new page where %s: %v (page: %s)", cond, err, st)
		}
	}
}

// path is the page's path and query.
func (p *page) path() string {
	p.t.Helper()
	return eval[string](p, `location.pathname + location.search`)
}

// key presses one key (a character, or a kb constant like kb.Escape) the
// way Chrome sends a real key press: one keyDown carrying the key's text,
// then keyUp, so a keydown handler's preventDefault keeps the text out of a
// field. (chromedp.KeyEvent sends the text as a separate char event, which
// preventDefault can't stop.)
func (p *page) key(k string) {
	p.t.Helper()
	for _, r := range k {
		v, ok := kb.Keys[r]
		if !ok {
			p.t.Fatalf("no key for %q", r)
		}
		down := input.DispatchKeyEventParams{
			Type: input.DispatchKeyEventTypeRawKeyDown, Key: v.Key, Code: v.Code,
			WindowsVirtualKeyCode: v.Windows,
		}
		if v.Shift {
			down.Modifiers = int64(kb.ModifierShift)
		}
		if v.Print || r == '\r' {
			down.Type, down.Text, down.UnmodifiedText = input.DispatchKeyEventTypeKeyDown, v.Text, v.Unmodified
		}
		up := down
		up.Type, up.Text, up.UnmodifiedText = input.DispatchKeyEventTypeKeyUp, "", ""
		for _, ev := range []input.DispatchKeyEventParams{down, up} {
			if _, err := chromedp.Call(p.ctx, input.DispatchKeyEvent, ev); err != nil {
				p.t.Fatalf("key %q: %v", r, err)
			}
		}
	}
}

// framed waits for the page to draw a frame (two animation frames, at most
// 200 ms). Work a page defers to its next frame, such as an editor's scroll
// that keeps the cursor in view, has then happened: CDP can send a click
// within the frame a keystroke started, which no person can, and the
// deferred scroll would then move the page between the click's press and
// its release.
func (p *page) framed() {
	p.t.Helper()
	if _, err := chromedp.Run(p.ctx, chromedp.Evaluate[bool](`new Promise(function (ok) {
		setTimeout(function () { ok(true); }, 200);
		requestAnimationFrame(function () { requestAnimationFrame(function () { ok(true); }); });
	})`, chromedp.EvalAwaitPromise)); err != nil {
		p.t.Fatalf("waiting for a frame: %v", err)
	}
}

// click clicks the element sel matches, as a mouse would, once the page has
// drawn what it last changed (framed).
func (p *page) click(sel string) {
	p.t.Helper()
	p.framed()
	// A live part can be swapped between finding the node and clicking it
	// (a save's own answer, or a refresh landing then): the node id goes
	// stale and CDP answers "Could not find node with given id". A person's
	// click lands on the new element in the same place, so find it again
	// and click that, a few times at most.
	var err error
	for range 5 {
		if err = chromedp.Do(p.ctx, chromedp.Click(chromedp.CSS(sel), chromedp.NodeVisible)); err == nil || !staleNode(err) {
			break
		}
	}
	if err != nil {
		p.t.Fatal(err)
	}
}

// staleNode reports whether err is CDP's answer for a node the page has
// replaced since it was found.
func staleNode(err error) bool {
	s := err.Error()
	return strings.Contains(s, "Could not find node with given id") || strings.Contains(s, "Node is detached from document") ||
		strings.Contains(s, "No node with given id found")
}

// typeInto focuses the field sel matches and types text, key by key. A
// textarea under a mounted Markdown editor (VAQ-6) is typed into through
// the editor: focused where its cursor is, or at the end when it hasn't
// the focus, as a click below the text would.
func (p *page) typeInto(sel, text string) {
	p.t.Helper()
	// A body box is typed into once its editor is mounted: the bundle may
	// still be loading (quick create's description over a page without it).
	p.until(`(function () { var el = document.querySelector(` + js(sel) + `); return !el || !el.matches("textarea[data-editor]") || !!el.vqView; })()`)
	if p.mountedBox(sel) {
		eval[bool](p, `(function () { var ta = document.querySelector(`+js(sel)+`); if (!ta.vqView.hasFocus) { window.vqFocusBox(ta); } return true; })()`)
		p.key(text)
		return
	}
	var err error
	for range 5 { // a stale node is found again, as click does
		if err = chromedp.Do(p.ctx, focus(sel)); err == nil || !staleNode(err) {
			break
		}
	}
	if err != nil {
		p.t.Fatal(err)
	}
	p.key(text)
}

// mountedBox reports whether sel matches a textarea the Markdown editor is
// mounted over.
func (p *page) mountedBox(sel string) bool {
	p.t.Helper()
	return eval[bool](p, `(function () { var el = document.querySelector(`+js(sel)+`); return !!el && el.matches("textarea") && !!el.vqView; })()`)
}

// boxFocused is the condition that the body box sel (a textarea, maybe
// under a mounted editor) has the focus: the textarea itself, or its
// editor.
func (p *page) boxFocused(sel string) string {
	return `(function () { var a = document.activeElement; if (!a) { return false; } if (a.matches(` + js(sel) + `)) { return true; } var ed = a.closest(".cm-editor"); return !!ed && !!ed.vqBox && ed.vqBox.matches(` + js(sel) + `); })()`
}

// rect is an element's box in viewport pixels.
type rect struct{ Left, Top, Right, Bottom, Width, Height float64 }

func (r rect) cx() float64 { return r.Left + r.Width/2 }

func (p *page) rect(sel string) rect {
	p.t.Helper()
	b := eval[rect](p, fmt.Sprintf(`(function () {
		var el = document.querySelector(%s);
		if (!el) { return null; }
		var r = el.getBoundingClientRect();
		return {Left: r.left, Top: r.top, Right: r.right, Bottom: r.bottom, Width: r.width, Height: r.height};
	})()`, js(sel)))
	return b
}

// js quotes s as a JavaScript string.
func js(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// escape and enter are the keys' names for key.
var (
	escape = kb.Escape
	enter  = kb.Enter
)

// recorder wraps env's handler: it counts requests by method and path, and
// can answer some with a 500 to stand in for a server that failed.
type recorder struct {
	mu    sync.Mutex
	count map[string]int
	fail  atomic.Value // func(*http.Request) bool, or nil
	hold  atomic.Value // *held, or nil
}

// held is a holdWhen: the requests it matches wait for release.
type held struct {
	match   func(*http.Request) bool
	release chan struct{}
}

// recorders holds each env's one recorder: a second tab on the same env
// shares it rather than wrapping the server again.
var (
	recordersMu sync.Mutex
	recorders   = map[*webtest.Env]*recorder{}
)

// record is env's recorder, put around its router the first time (through
// webtest's Wrap, which is safe while the server serves).
func record(t *testing.T, env *webtest.Env) *recorder {
	recordersMu.Lock()
	defer recordersMu.Unlock()
	if r, ok := recorders[env]; ok {
		return r
	}
	r := &recorder{count: map[string]int{}}
	env.Wrap(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { r.serve(w, req, next) })
	})
	recorders[env] = r
	t.Cleanup(func() {
		recordersMu.Lock()
		delete(recorders, env)
		recordersMu.Unlock()
	})
	return r
}

func (r *recorder) serve(w http.ResponseWriter, req *http.Request, next http.Handler) {
	r.mu.Lock()
	r.count[req.Method+" "+req.URL.Path]++
	r.mu.Unlock()
	if f, _ := r.fail.Load().(func(*http.Request) bool); f != nil && f(req) {
		http.Error(w, "test failure", http.StatusInternalServerError)
		return
	}
	if h, _ := r.hold.Load().(*held); h != nil && h.match(req) {
		select {
		case <-h.release:
		case <-req.Context().Done():
			return
		}
	}
	next.ServeHTTP(w, req)
}

// requests is how many method+path requests arrived ("POST /t/WEB-1/move").
func (r *recorder) requests(methodPath string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count[methodPath]
}

// waitRequests waits (10 s at most) until more than n method+path requests
// have arrived: a refresh the page sends of itself, such as the stream's.
func (r *recorder) waitRequests(t *testing.T, methodPath string, n int) {
	t.Helper()
	waitUntil(t, fmt.Sprintf("a request past %d of %s", n, methodPath), func() bool {
		return r.requests(methodPath) > n
	})
}

// waitUntil polls a server-side condition every 10 ms for 10 s, then fails
// the test saying what it waited for. Page state is waited on with until.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// failWhen makes matching requests answer 500 (nil stops it).
func (r *recorder) failWhen(f func(*http.Request) bool) { r.fail.Store(f) }

// holdWhen makes matching requests wait, before the server reads them,
// until release is called (at the latest when the test ends). A held
// request is counted as it arrives.
func (r *recorder) holdWhen(t *testing.T, f func(*http.Request) bool) (release func()) {
	h := &held{match: f, release: make(chan struct{})}
	r.hold.Store(h)
	var once sync.Once
	release = func() {
		once.Do(func() {
			r.hold.Store((*held)(nil))
			close(h.release)
		})
	}
	t.Cleanup(release)
	return release
}

// fixture is a project arranged through core, the way the pages make
// changes.
type fixture struct {
	t       *testing.T
	env     *webtest.Env
	project gen.Project
	status  map[string]gen.Status // by name
	tickets []gen.Ticket          // in the order made
}

func newProject(t *testing.T, env *webtest.Env, key string) *fixture {
	t.Helper()
	ctx := context.Background()
	p, err := env.Deps.Core.CreateProject(ctx, env.Deps.Actor.ID, core.ProjectInput{Key: key, Name: key + " project"})
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, env: env, project: p}
	f.reloadStatuses()
	return f
}

func (f *fixture) reloadStatuses() {
	f.t.Helper()
	ss, err := f.env.DB.RQ.ListStatuses(context.Background(), f.project.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	f.status = map[string]gen.Status{}
	for _, s := range ss {
		f.status[s.Name] = s
	}
}

// ticket creates a ticket in the named status ("" for Todo).
func (f *fixture) ticket(title, status string, mod ...func(*core.TicketInput)) gen.Ticket {
	f.t.Helper()
	in := core.TicketInput{Title: title}
	if status != "" {
		s, ok := f.status[status]
		if !ok {
			f.t.Fatalf("no status %q", status)
		}
		in.StatusID = s.ID
	}
	for _, m := range mod {
		m(&in)
	}
	tk, err := f.env.Deps.Core.CreateTicket(context.Background(), f.env.Deps.Actor.ID, f.project.ID, in)
	if err != nil {
		f.t.Fatal(err)
	}
	f.tickets = append(f.tickets, tk)
	return tk
}

// events is the number of events recorded.
func (f *fixture) events() int64 {
	f.t.Helper()
	n, err := f.env.DB.RQ.CountEvents(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

// focus focuses the element sel matches.
func focus(sel string) chromedp.Action[chromedp.Void] {
	return chromedp.Focus(chromedp.CSS(sel), chromedp.NodeVisible)
}

// clickAt clicks the left button at x, y in the viewport.
func clickAt(x, y float64) chromedp.Action[chromedp.Void] {
	return chromedp.MouseClickXY(x, y)
}

// toggled runs action and waits for the details element sel matches to
// fire its toggle event. The event comes a task after the change (and
// app.js answers it: one rail at a time below md), so the next step must
// wait for it, as a person's next tap naturally does.
func (p *page) toggled(sel string, action func()) {
	p.t.Helper()
	el := `document.querySelector(` + js(sel) + `)`
	n := eval[int](p, `(function () {
		if (!window.vqTogglesWatched) {
			window.vqTogglesWatched = true;
			// Capture, after app.js's own capture listener.
			document.addEventListener("toggle", function (ev) {
				ev.target.vqToggles = (ev.target.vqToggles || 0) + 1;
			}, true);
		}
		return `+el+`.vqToggles || 0;
	})()`)
	action()
	p.until(fmt.Sprintf(`(%s.vqToggles || 0) > %d`, el, n))
}

// openDetails opens the details element sel matches by its summary.
func (p *page) openDetails(sel string) {
	p.t.Helper()
	p.toggled(sel, func() { p.click(sel + " > summary") })
	p.until(`document.querySelector(` + js(sel) + `).open`)
}
