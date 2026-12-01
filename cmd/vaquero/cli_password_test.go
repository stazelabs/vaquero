package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/client"
	"github.com/stazelabs/vaquero/internal/config"
	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/lockfile"
	"github.com/stazelabs/vaquero/internal/web/handlers"
	"github.com/stazelabs/vaquero/internal/web/middleware"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// cliStdin makes the next commands read standard input from s.
func cliStdin(t *testing.T, s string) {
	t.Helper()
	old := stdin
	stdin = strings.NewReader(s)
	t.Cleanup(func() { stdin = old })
}

// passwordDB opens dir's database for reading: whether a password is set,
// whether the right one checks, and how many owner.password_set events.
func passwordState(t *testing.T, dir, try string) (set, ok bool, events int) {
	t.Helper()
	d, err := appdb.Open(filepath.Join(dir, "vaquero.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	q := gen.New(d)
	if set, err = core.PasswordSet(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if set {
		if ok, _, err = core.CheckPassword(context.Background(), q, try); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.QueryRow(`SELECT count(*) FROM events WHERE kind = 'owner.password_set'`).Scan(&events); err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	return set, ok, events
}

func TestPasswordStoppedServer(t *testing.T) {
	dir, _ := localEnv(t)
	cliStdin(t, "correct horse battery\n")
	code, out, errOut := cli(t, "password")
	if code != 0 || !strings.Contains(out, "Password set.") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	set, ok, events := passwordState(t, dir, "correct horse battery")
	if !set || !ok || events != 1 {
		t.Fatalf("set %v ok %v events %d", set, ok, events)
	}
	// Nothing was started to do it.
	if pid, running, _ := lockHolder(dir); running {
		t.Fatalf("a server runs (pid %d)", pid)
	}
}

func TestPasswordTooShortIsRefused(t *testing.T) {
	dir, _ := localEnv(t)
	cliStdin(t, "short\n")
	code, _, errOut := cli(t, "password")
	if code != 1 || !strings.Contains(errOut, "Use at least 12 characters.") {
		t.Fatalf("exit %d: %q", code, errOut)
	}
	if set, _, _ := passwordState(t, dir, ""); set {
		t.Fatal("a password was set")
	}
	cliStdin(t, "")
	if code, _, errOut := cli(t, "password"); code != 1 || !strings.Contains(errOut, "Use at least 12 characters.") {
		t.Fatalf("empty: exit %d: %q", code, errOut)
	}
}

func TestPasswordStdinTrim(t *testing.T) {
	for in, want := range map[string]string{
		"  twelve chars ok  \r\n":     "  twelve chars ok  ",
		"  twelve chars ok  \n":       "  twelve chars ok  ",
		"  twelve chars ok  ":         "  twelve chars ok  ",
		"two lines here ok\nsecond\n": "two lines here ok",
		"trailing space  \n\n":        "trailing space  ",
	} {
		dir, _ := localEnv(t)
		cliStdin(t, in)
		if code, _, errOut := cli(t, "password"); code != 0 {
			t.Fatalf("%q: exit %d: %q", in, code, errOut)
		}
		if _, ok, _ := passwordState(t, dir, want); !ok {
			t.Errorf("%q: the stored password isn't %q", in, want)
		}
	}
	// Exactly one line ending goes: a lone \r stays.
	dir, _ := localEnv(t)
	cliStdin(t, "twelve chars\r")
	if code, _, _ := cli(t, "password"); code != 0 {
		t.Fatal("lone CR refused")
	}
	if _, ok, _ := passwordState(t, dir, "twelve chars\r"); !ok {
		t.Error("a lone CR was dropped")
	}
}

func TestPasswordRunningServer(t *testing.T) {
	e := webtest.New(t)
	tok := e.Token(t)
	writeToken(t, e, tok)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("VAQUERO_SERVER", "")
	t.Setenv("VQ_DATA_DIR", e.Deps.Cfg.DataDir)
	t.Setenv("VQ_ADDR", strings.TrimPrefix(e.Server.URL, "http://"))
	// A server holds the data directory.
	hold := holdLock(t, e.Deps.Cfg.DataDir)
	defer hold()
	cliStdin(t, "correct horse battery\n")
	code, out, errOut := cli(t, "password")
	if code != 0 || !strings.Contains(out, "Password set.") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	set, ok, err := passwordIs(e, "correct horse battery")
	if err != nil || !set || !ok {
		t.Fatalf("set %v ok %v err %v", set, ok, err)
	}
}

// A running server older than this vaquero has no password route: the
// command says to restart it, sends no password and starts nothing
// (VAQ-314).
func TestPasswordOlderRunningServer(t *testing.T) {
	dir, addr := localEnv(t)
	asRelease(t, "0.1.13")
	var puts int
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vaquero-Version", "0.1.12")
		if r.Method == "PUT" {
			puts++
		}
		http.Error(w, "There's nothing at "+r.URL.Path+".", http.StatusNotFound)
	}))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, TokenFile), []byte("vq_x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hold := holdLock(t, dir)
	defer hold()
	cliStdin(t, "correct horse battery\n")
	code, _, errOut := cli(t, "password")
	want := "The running server is 0.1.12, older than this vaquero. Restart it (brew services restart vaquero, or vaquero stop) and run vaquero password again."
	if code != 1 || strings.TrimSpace(errOut) != want {
		t.Fatalf("exit %d: %q", code, errOut)
	}
	if puts != 0 {
		t.Fatalf("%d PUTs sent", puts)
	}
}

// The saved current server and VAQUERO_SERVER don't redirect the command:
// only --server on its own command line does (VAQ-303).
func TestPasswordIgnoresTheSavedCurrentServer(t *testing.T) {
	dir, _ := localEnv(t)
	if err := os.MkdirAll(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "vaquero"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := client.Config{Current: "tunnel", Profiles: []client.Profile{{Name: "tunnel", URL: "http://127.0.0.1:1", Token: "vq_x"}}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VAQUERO_SERVER", "tunnel")
	cliStdin(t, "correct horse battery\n")
	code, out, errOut := cli(t, "password")
	if code != 0 || !strings.Contains(out, "Password set.") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if set, ok, _ := passwordState(t, dir, "correct horse battery"); !set || !ok {
		t.Fatal("not set on this machine")
	}
	// An explicit --server still goes there.
	cliStdin(t, "correct horse battery\n")
	if code, _, errOut := cli(t, "password", "--server", "tunnel"); code == 0 || !strings.Contains(errOut, "127.0.0.1:1") {
		t.Fatalf("exit %d: %q", code, errOut)
	}
}

// While a restore or import holds the lock, the command says so instead
// of "can't reach" (VAQ-311), before asking for a password.
func TestPasswordWhileMaintenanceHoldsTheLock(t *testing.T) {
	dir, _ := localEnv(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	release, _, err := lockfile.AcquireRole(dir, lockfile.RoleMaintenance)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cliStdin(t, "correct horse battery\n")
	code, _, errOut := cli(t, "password")
	if code != 1 || strings.TrimSpace(errOut) != "A backup restore or import is running; run vaquero password when it finishes." {
		t.Fatalf("exit %d: %q", code, errOut)
	}
}

func passwordIs(e *webtest.Env, try string) (set, ok bool, err error) {
	if set, err = core.PasswordSet(context.Background(), e.Deps.R); err != nil || !set {
		return set, false, err
	}
	ok, _, err = core.CheckPassword(context.Background(), e.Deps.R, try)
	return set, ok, err
}

// writeToken makes tok the env's local token, as serve does.
func writeToken(t *testing.T, e *webtest.Env, tok string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.Deps.Cfg.DataDir, TokenFile), []byte(tok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPasswordRouteRefusals(t *testing.T) {
	e := cliEnv(t)
	minted := e.Token(t)
	local := e.Token(t)
	writeToken(t, e, local)
	const body = `{"password":"another long password"}`
	put := func(token, agent string) (int, string) {
		req, _ := http.NewRequest("PUT", e.Server.URL+"/api/v1/me/password", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if agent != "" {
			req.Header.Set("Vaquero-Agent", agent)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b bytes.Buffer
		_, _ = b.ReadFrom(res.Body)
		return res.StatusCode, b.String()
	}
	refused := func(name string, status int, body string) {
		t.Helper()
		if status != http.StatusUnprocessableEntity || !strings.Contains(body, core.PasswordRule) {
			t.Errorf("%s: %d %s", name, status, body)
		}
		if set, _, _ := passwordIs(e, "another long password"); set {
			t.Fatalf("%s: a password was set", name)
		}
	}
	s, b := put(minted, "")
	refused("a minted owner token", s, b)
	s, b = put(local, "x")
	refused("the local token as an agent", s, b)

	// An MCP call is an in-process request with the actor and no token.
	req := httptest.NewRequest("PUT", "/api/v1/me/password", strings.NewReader(body))
	req = req.WithContext(middleware.WithAPIActor(core.WithOrigin(req.Context(), core.Origin{Surface: core.SurfaceMCP}), e.Deps.Actor))
	rec := httptest.NewRecorder()
	handlers.APIPasswordSet(e.Deps).ServeHTTP(rec, req)
	refused("an MCP call", rec.Code, rec.Body.String())
	if err := e.Deps.Core.SetPassword(core.WithOrigin(context.Background(), core.Origin{Surface: core.SurfaceMCP}), e.Deps.Actor.ID, "another long password"); err == nil {
		t.Error("core accepted an MCP origin")
	}

	// A token file that can't be read refuses even the right token.
	if err := os.Remove(filepath.Join(e.Deps.Cfg.DataDir, TokenFile)); err != nil {
		t.Fatal(err)
	}
	s, b = put(local, "")
	refused("an unreadable token file", s, b)

	// A --server profile pointing at a minted token (cliEnv's "t").
	cliStdin(t, "another long password\n")
	t.Setenv("VQ_DATA_DIR", t.TempDir())
	code, _, errOut := cli(t, "password", "--server", "t")
	if code != 1 || !strings.Contains(errOut, core.PasswordRule) {
		t.Fatalf("profile: exit %d: %q", code, errOut)
	}
	if set, _, _ := passwordIs(e, "another long password"); set {
		t.Fatal("a password was set through the profile")
	}

	// The local token itself works, answering 204.
	writeToken(t, e, local)
	if s, _ = put(local, ""); s != http.StatusNoContent {
		t.Fatalf("local token: %d", s)
	}
	if _, ok, _ := passwordIs(e, "another long password"); !ok {
		t.Fatal("the password wasn't set")
	}
}

// The command asks no server, and starts none.
func TestPasswordNeverStartsServer(t *testing.T) {
	dir, _ := localEnv(t)
	t.Setenv("VQ_TEST_AS_VAQUERO", "") // a start would run the real thing
	t.Setenv("PATH", t.TempDir())      // and could find no vaquero to spawn
	cliStdin(t, "correct horse battery\n")
	if code, _, errOut := cli(t, "password"); code != 0 {
		t.Fatalf("exit %d: %q", code, errOut)
	}
	if _, running, _ := lockHolder(dir); running {
		t.Fatal("a server was started")
	}
	if _, err := os.Stat(filepath.Join(dir, TokenFile)); err == nil {
		t.Fatal("the local token was written: a server booted")
	}
	// Reading the source: the command never reaches the starting functions.
	src, err := os.ReadFile("cli_password.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"EnsureLocal", "startLocal", "c.connect(", "connected("} {
		if strings.Contains(string(src), call) {
			t.Errorf("cli_password.go calls %s", call)
		}
	}
}

func hostedConfig(t *testing.T, dir string) config.Config {
	t.Helper()
	addr := freeAddr(t)
	env := map[string]string{"VQ_ADDR": addr, "VQ_DATA_DIR": dir, "VQ_MODE": "hosted", "VQ_PUBLIC_URL": "http://" + addr}
	cfg, err := config.FromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// VAQ-296: a hosted server with no password waits, answering /healthz and the
// password route only, and goes on without a restart once it is set.
func TestHostedBootWaitsForPassword(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	cfg := hostedConfig(t, dir)
	const want = "Hosted mode needs a password: run `vaquero password` first."
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, cfg, slog.New(slog.DiscardHandler)) }()
	waitHealthy(t, cfg.Addr)
	get := func(path string) (int, string) {
		res, err := http.Get("http://" + cfg.Addr + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	for _, path := range []string{"/signin", "/", "/api/v1/me", "/mcp"} {
		if code, body := get(path); code != http.StatusServiceUnavailable || body != want {
			t.Errorf("%s while waiting: %d %q", path, code, body)
		}
	}
	if code, _ := get("/healthz"); code != http.StatusOK {
		t.Errorf("/healthz while waiting: %d", code)
	}

	// The command line reaches the running server through the route.
	t.Setenv("VQ_DATA_DIR", dir)
	t.Setenv("VQ_ADDR", cfg.Addr)
	t.Setenv("VQ_MODE", "hosted")
	t.Setenv("VQ_PUBLIC_URL", cfg.PublicURL.String())
	cliStdin(t, "correct horse battery\n")
	if code, _, errOut := cli(t, "password"); code != 0 {
		t.Fatalf("password: exit %d: %q", code, errOut)
	}
	if code, _ := get("/signin"); code != http.StatusOK {
		t.Errorf("/signin after the password: %d", code)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}

// Hosted mode keeps local mode's agent behaviour (AE-R6).
func TestAgentHeaderInHosted(t *testing.T) {
	e := webtest.NewHosted(t, "http://127.0.0.1:7999")
	tok := e.Token(t)
	c := e.Client()
	c.Agent = "bot"
	r := c.API("GET", "/api/v1/me", tok, nil)
	var got struct {
		Actor struct{ Name, Kind string } `json:"actor"`
	}
	if r.Status != 200 || json.Unmarshal([]byte(r.Body), &got) != nil || got.Actor.Name != "bot" || got.Actor.Kind != "agent" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func lockHolder(dir string) (int, bool, error) { return lockfile.Holder(dir) }

// holdLock takes the data directory's lock, as a running server does.
func holdLock(t *testing.T, dir string) (release func()) {
	t.Helper()
	release, _, err := lockfile.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	return release
}
