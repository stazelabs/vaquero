package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/client"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// harnessSession starts a session for agent whose harness pid is this test
// process's parent: the nearest of the ancestors every command sends.
func harnessSession(t *testing.T, e *webtest.Env, agent string, in core.SessionInput) core.StartedSession {
	t.Helper()
	a, err := e.Deps.Core.EnsureAgent(context.Background(), e.Deps.Actor.ID, agent)
	if err != nil {
		t.Fatal(err)
	}
	in.HarnessPID = os.Getppid()
	s, err := e.Deps.Core.StartSession(context.Background(), a.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// hookCLI runs vaquero session hook with in as standard input.
func hookCLI(t *testing.T, in string) (int, string, string) {
	t.Helper()
	stdin = strings.NewReader(in)
	defer func() { stdin = nil }()
	return cli(t, "session", "hook")
}

func TestCLISessions(t *testing.T) {
	e := cliEnv(t)
	if out := mustCLI(t, "sessions"); strings.TrimSpace(out) != "No live sessions." {
		t.Fatalf("%q", out)
	}
	if code, _, errOut := cli(t, "session", "doing", "Reading"); code != 1 || strings.TrimSpace(errOut) != "No live session found for this shell." {
		t.Fatalf("%d %q", code, errOut)
	}
	s := harnessSession(t, e, "claude", core.SessionInput{Worktree: "/src/v", RepoRoot: "/src/v", Branch: "main"})
	other, _ := e.Deps.Core.EnsureAgent(context.Background(), e.Deps.Actor.ID, "codex")
	if _, err := e.Deps.Core.StartSession(context.Background(), other.ID, core.SessionInput{Worktree: "/src/v-2", RepoRoot: "/src/v", Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	if out := mustCLI(t, "session", "doing", "Building VAQ-1"); strings.TrimSpace(out) != "claude is doing: Building VAQ-1" {
		t.Fatalf("%q", out)
	}
	out := mustCLI(t, "sessions")
	for _, want := range []string{"NAME", "WORKTREE", "claude* SHARED", "codex SHARED", "Building VAQ-1", "main", "/src/v-2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	if code, _, _ := cli(t, "session", "nope", "x"); code != 2 {
		t.Fatalf("unknown verb: %d", code)
	}
	if err := e.Deps.Core.EndSession(context.Background(), e.Deps.Actor.ID, s.Session.ID); err != nil {
		t.Fatal(err)
	}
	if out := mustCLI(t, "sessions"); strings.Contains(out, "claude") || strings.Contains(out, "SHARED") {
		t.Fatalf("after end:\n%s", out)
	}
	if out := mustCLI(t, "sessions", "--all"); !strings.Contains(out, "ended") {
		t.Fatalf("--all:\n%s", out)
	}
	if out := mustCLI(t, "sessions", "--json"); !strings.Contains(out, `"shared_with"`) {
		t.Fatalf("--json:\n%s", out)
	}
}

func TestShortHome(t *testing.T) {
	for in, want := range map[string]string{"/home/u": "~", "/home/u/src/v": "~/src/v", "/home/user": "/home/user", "": ""} {
		if got := shortHome(in, "/home/u"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Each hook event, through the command.
func TestCLISessionHookEvents(t *testing.T) {
	e := cliEnv(t)
	s := harnessSession(t, e, "claude", core.SessionInput{})
	state := func() (waiting string, ended bool) {
		t.Helper()
		got, err := e.Deps.R.GetSession(context.Background(), s.Session.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Waiting, got.EndedAt.Valid
	}
	ev := func(name, extra string) string {
		return `{"session_id":"abc","transcript_path":"/t","cwd":"/","hook_event_name":"` + name + `"` + extra + `}`
	}
	for _, c := range []struct {
		in, waiting string
	}{
		{ev("Stop", `,"stop_hook_active":false`), "input"},
		{ev("UserPromptSubmit", `,"prompt":"go on"`), ""},
		{ev("Notification", `,"message":"Allow?","notification_type":"permission_prompt"`), "permission"},
		{ev("PostToolUse", `,"tool_name":"Bash","tool_input":{},"tool_response":{}`), ""},
		{ev("Notification", `,"notification_type":"idle_prompt"`), "input"},
	} {
		code, out, errOut := hookCLI(t, c.in)
		if code != 0 || out != "" || errOut != "" {
			t.Fatalf("%s: %d %q %q", c.in, code, out, errOut)
		}
		if w, _ := state(); w != c.waiting {
			t.Fatalf("%s: waiting %q, want %q", c.in, w, c.waiting)
		}
	}
	for _, in := range []string{"", "not json", `["x"]`} {
		if code, out, errOut := hookCLI(t, in); code != 0 || out != "" || errOut != "" {
			t.Fatalf("%q: %d %q %q", in, code, out, errOut)
		}
	}
	if code, _, _ := hookCLI(t, ev("SessionEnd", `,"reason":"logout"`)); code != 0 {
		t.Fatal(code)
	}
	if _, ended := state(); !ended {
		t.Fatal("SessionEnd didn't end the session")
	}
	// A bad flag still exits 0, silently.
	stdin = strings.NewReader("{}")
	defer func() { stdin = nil }()
	if code, out, errOut := cli(t, "session", "hook", "--bogus"); code != 0 || out != "" || errOut != "" {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
}

// Ruling Y-R9: SessionStart prints, as plain text, who else is in the
// hook's worktree; its own session is left out.
func TestCLISessionHookSessionStart(t *testing.T) {
	e := cliEnv(t)
	r := gittest.Repo(t)
	r.WriteCommit("a.md", "a", "one")
	dir, err := filepath.EvalSymlinks(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	start := `{"session_id":"abc","cwd":"` + dir + `","hook_event_name":"SessionStart","source":"startup"}`
	// Its own session alone: nothing.
	harnessSession(t, e, "claude", core.SessionInput{Worktree: dir, RepoRoot: dir, Branch: "main"})
	if code, out, _ := hookCLI(t, start); code != 0 || out != "" {
		t.Fatalf("own only: %d %q", code, out)
	}
	codex, _ := e.Deps.Core.EnsureAgent(context.Background(), e.Deps.Actor.ID, "codex")
	if _, err := e.Deps.Core.StartSession(context.Background(), codex.ID, core.SessionInput{HarnessPID: 1 << 20, Worktree: dir, RepoRoot: dir, Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	code, out, _ := hookCLI(t, start)
	want := "Vaquero: another live session shares this work.\ncodex is on branch main in " + dir + ".\n" +
		"Before you claim a ticket, edit files or create a branch, stop and ask the owner in the terminal: continue or stop?\n"
	if code != 0 || out != want {
		t.Fatalf("%d %q", code, out)
	}
	// Other events never print it.
	if _, out, _ := hookCLI(t, strings.Replace(start, "SessionStart", "Stop", 1)); out != "" {
		t.Fatalf("Stop printed %q", out)
	}
}

// A hook never starts a server, and gives up within its budget.
func TestCLISessionHookNoServerAndHangingServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("VQ_DATA_DIR", t.TempDir())
	t.Setenv("VQ_ADDR", addr)
	t.Setenv("VAQUERO_SERVER", "")
	t.Setenv("VAQUERO_PROFILE", "")
	in := `{"session_id":"abc","cwd":"/","hook_event_name":"SessionStart"}`
	begin := time.Now()
	if code, out, errOut := hookCLI(t, in); code != 0 || out != "" || errOut != "" {
		t.Fatalf("no server: %d %q %q", code, out, errOut)
	}
	if conn, err := net.Dial("tcp", addr); err == nil {
		conn.Close()
		t.Fatal("the hook started a server")
	}
	if d := time.Since(begin); d > hookBudget {
		t.Fatalf("no server took %v", d)
	}

	// A server that takes the request and never answers, reached through
	// a saved server, as a hook's settings would name it.
	release := make(chan struct{})
	var reached atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/sessions/hook" {
			reached.Add(1)
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	cfg := client.Config{Profiles: []client.Profile{{Name: "hang", URL: srv.URL, Token: "vq_x"}}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VAQUERO_SERVER", "hang")
	t.Setenv("VAQUERO_DEBUG", "1")
	begin = time.Now()
	code, out, errOut := hookCLI(t, in)
	d := time.Since(begin)
	if reached.Load() != 1 {
		t.Fatalf("the hook never reached the server: %q", errOut)
	}
	if d < hookBudget*3/4 || d > hookBudget+500*time.Millisecond {
		t.Fatalf("a hanging server held the hook %v, want about %v", d, hookBudget)
	}
	if code != 0 || out != "" || errOut == "" {
		t.Fatalf("hanging: %d %q %q", code, out, errOut)
	}
}
