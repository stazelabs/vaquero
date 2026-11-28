package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/client"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// fakeServer answers what vaquero mcp asks and records it.
type fakeServer struct {
	mu        sync.Mutex
	calls     []string // "METHOD path"
	registers []map[string]any
	sessions  []string // Vaquero-Session of each /mcp post
	failFirst bool     // refuse the first registration
	goneOnce  bool     // answer the first touch 404, as for a lapsed session
	// registerDelay holds each registration this long before answering.
	registerDelay time.Duration
	// touchEvery is the bridge's touch interval (40 ms when 0).
	touchEvery time.Duration
}

func (f *fakeServer) seen(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	call := r.Method + " " + r.URL.Path
	f.mu.Lock()
	f.calls = append(f.calls, call)
	delay := f.registerDelay
	f.mu.Unlock()
	if call == "POST /api/v1/sessions" && delay > 0 {
		time.Sleep(delay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case call == "GET /api/v1/me":
		_, _ = io.WriteString(w, `{"actor":{"name":"builder","kind":"agent"}}`)
	case call == "POST /mcp":
		f.sessions = append(f.sessions, r.Header.Get("Vaquero-Session"))
		var msg struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`+string(msg.ID)+`,"result":{}}`)
	case call == "POST /api/v1/sessions":
		if f.failFirst {
			f.failFirst = false
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.registers = append(f.registers, body)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"session":{"id":"01SESSION","name":"builder"},"shared":[{"session":"codex","branch":"main","worktree":"/src/v"}]}`)
	case call == "POST /api/v1/sessions/01SESSION/touch":
		if f.goneOnce {
			f.goneOnce = false
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	case call == "DELETE /api/v1/sessions/01SESSION":
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// fakeBridge points vaquero mcp at f with short session timings, and
// returns the pipe feeding its standard input and a channel with its exit.
func fakeBridge(t *testing.T, f *fakeServer) (io.WriteCloser, <-chan int, *syncBuffer) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("VAQUERO_SERVER", "")
	t.Setenv("VAQUERO_PROFILE", "")
	cfg := client.Config{Profiles: []client.Profile{{Name: "fake", URL: srv.URL, Token: "vq_x"}}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	every := f.touchEvery
	if every == 0 {
		every = 40 * time.Millisecond
	}
	for v, d := range map[*time.Duration]time.Duration{&sessionTouchEvery: every, &sessionRegisterWait: 60 * time.Millisecond} {
		old := *v
		*v = d
		t.Cleanup(func() { *v = old })
	}
	r, w := io.Pipe()
	stdin = r
	t.Cleanup(func() { stdin = nil })
	done := make(chan int, 1)
	errOut := &syncBuffer{}
	go func() { done <- run([]string{"mcp", "--server", "fake", "--model", "m-1"}, io.Discard, errOut) }()
	return w, done, errOut
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for range 200 {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

// Run Y: the bridge registers its session on initialize, sends its id on
// every post after, touches it, and ends it when its input ends.
func TestMCPBridgeSessionLifecycle(t *testing.T) {
	f := &fakeServer{}
	w, done, errOut := fakeBridge(t, f)
	if _, err := io.WriteString(w, initLine+"\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "registered", func() bool { return f.seen("POST /api/v1/sessions") == 1 })
	f.mu.Lock()
	reg := f.registers[0]
	f.mu.Unlock()
	pid := float64(os.Getppid())
	if pid <= 1 {
		pid = 0
	}
	if reg["harness"] != "t/1" || reg["model"] != "m-1" || reg["harness_pid"] != pid {
		t.Fatalf("registered %v", reg)
	}
	// The worktree is this package's repository, when it is in one.
	if wt, _ := reg["worktree"].(string); wt != "" && reg["repo_root"] == "" {
		t.Fatalf("registered %v", reg)
	}
	eventually(t, "touched", func() bool { return f.seen("POST /api/v1/sessions/01SESSION/touch") >= 2 })
	if _, err := io.WriteString(w, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a second post", func() bool { return f.seen("POST /mcp") == 2 })
	w.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the bridge didn't end when its input ended")
	}
	if f.seen("DELETE /api/v1/sessions/01SESSION") != 1 {
		t.Fatalf("not ended: %v", f.calls)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions[len(f.sessions)-1] != "01SESSION" {
		t.Fatalf("posts carried %q", f.sessions)
	}
	if !strings.Contains(errOut.String(), "another live session shares this work: codex on branch main in /src/v") {
		t.Fatalf("stderr %s", errOut.String())
	}
}

// A refused registration never stops the bridge: it forwards as before and
// registers at a later tick; with no initialize it registers anyway.
func TestMCPBridgeSessionRetries(t *testing.T) {
	f := &fakeServer{failFirst: true}
	w, done, errOut := fakeBridge(t, f)
	if _, err := io.WriteString(w, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "forwarded", func() bool { return f.seen("POST /mcp") == 1 })
	eventually(t, "registered on retry", func() bool { return f.seen("POST /api/v1/sessions") == 2 })
	w.Close()
	if code := <-done; code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if n := strings.Count(errOut.String(), "the session isn't registered"); n != 1 {
		t.Fatalf("said %d times: %s", n, errOut.String())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.registers[0]["harness"] != "" {
		t.Fatalf("registered %v", f.registers[0])
	}
}

// Against the real server: a tool call through the bridge records the
// session's name, and the session ends with the bridge.
func TestMCPBridgeCallsCarryTheSession(t *testing.T) {
	e := cliEnv(t)
	mustCLI(t, "ticket", "new", "VAQ", "Bridge me")
	r, w := io.Pipe()
	stdin = r
	defer func() { stdin = nil }()
	done := make(chan int, 1)
	errOut := &syncBuffer{}
	go func() { done <- run([]string{"mcp", "--agent", "builder"}, io.Discard, errOut) }()
	if _, err := io.WriteString(w, initLine+"\n"); err != nil {
		t.Fatal(err)
	}
	live := func() []gen.ListSessionsRow {
		rows, err := e.Deps.R.ListSessions(context.Background(), gen.ListSessionsParams{LiveAfter: "0"})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	eventually(t, "registered", func() bool { return len(live()) == 1 })
	if s := live()[0]; s.Name != "builder" || s.Harness != "t/1" {
		t.Fatalf("%+v", s)
	}
	if _, err := io.WriteString(w, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_comment","arguments":{"key":"VAQ-1","body":"In a session."}}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "commented", func() bool { return newestEventMeta(t, e)["surface"] == "mcp" })
	if m := newestEventMeta(t, e); m["session"] != "builder" {
		t.Fatalf("meta %v", m)
	}
	w.Close()
	if code := <-done; code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if n := len(live()); n != 0 {
		t.Fatalf("%d live after the bridge ended", n)
	}
}

// Review fix: a touch answered 404 (the session lapsed, or a hook ended
// it) registers again at once, not at the next tick.
func TestMCPBridgeReregistersAtOnce(t *testing.T) {
	f := &fakeServer{goneOnce: true, touchEvery: time.Hour}
	w, done, errOut := fakeBridge(t, f)
	if _, err := io.WriteString(w, initLine+"\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "registered", func() bool { return f.seen("POST /api/v1/sessions") >= 1 })
	// A call pokes a touch, which is answered 404.
	if _, err := io.WriteString(w, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "registered again", func() bool { return f.seen("POST /api/v1/sessions") == 2 })
	w.Close()
	if code := <-done; code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
}

// Review fix: input ending while a registration is in flight waits for it
// (within the 2 s bound) and ends the session it made.
func TestMCPBridgeEndsASessionRegisteredAtExit(t *testing.T) {
	f := &fakeServer{registerDelay: 300 * time.Millisecond}
	w, done, errOut := fakeBridge(t, f)
	if _, err := io.WriteString(w, initLine+"\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "registering", func() bool { return f.seen("POST /api/v1/sessions") == 1 })
	w.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge didn't end")
	}
	if f.seen("DELETE /api/v1/sessions/01SESSION") != 1 {
		t.Fatalf("the session made at exit wasn't ended: %v", f.calls)
	}
}
