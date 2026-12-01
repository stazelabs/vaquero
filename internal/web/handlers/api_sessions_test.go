package handlers_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/handlers"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// startAs registers a session through the API as agent.
func startAs(t *testing.T, e *webtest.Env, tok, agent string, body map[string]any) api.SessionStarted {
	t.Helper()
	c := e.Client()
	c.Agent = agent
	r := c.API("POST", "/api/v1/sessions", tok, body)
	if r.Status != 201 {
		t.Fatalf("start: %d %s", r.Status, r.Body)
	}
	var out api.SessionStarted
	decode(t, r.Body, &out)
	return out
}

// newestMeta is the newest event's meta.
func newestMeta(t *testing.T, e *webtest.Env, tok string) map[string]string {
	t.Helper()
	var evs []api.Event
	decode(t, e.Client().API("GET", "/api/v1/events?newest=1", tok, nil).Body, &evs)
	if len(evs) != 1 {
		t.Fatalf("%d events", len(evs))
	}
	return evs[0].Meta
}

func listed(t *testing.T, e *webtest.Env, tok, query string) []api.Session {
	t.Helper()
	var out []api.Session
	r := e.Client().API("GET", "/api/v1/sessions"+query, tok, nil)
	if r.Status != 200 {
		t.Fatalf("list: %d %s", r.Status, r.Body)
	}
	decode(t, r.Body, &out)
	return out
}

func TestSessionAPILifecycle(t *testing.T) {
	e, tok := agentEnv(t)
	first := startAs(t, e, tok, "claude", map[string]any{"harness": "claude-code/2.1.3", "model": "m", "harness_pid": 4242,
		"worktree": "/src/v", "repo_root": "/src/v", "branch": "main"})
	if first.Session.Name != "claude" || first.Session.Actor != "claude" || first.Session.Harness != "claude-code/2.1.3" ||
		first.Session.Branch != "main" || first.Session.EndedAt != nil || len(first.Shared) != 0 {
		t.Fatalf("%+v", first)
	}
	// The process id never leaves the server.
	if r := e.Client().API("GET", "/api/v1/sessions", tok, nil); strings.Contains(r.Body, "4242") || strings.Contains(r.Body, "harness_pid") {
		t.Fatalf("pid shown: %s", r.Body)
	}
	second := startAs(t, e, tok, "claude", map[string]any{"worktree": "/src/v-2", "repo_root": "/src/v", "branch": "main"})
	if second.Session.Name != "claude-2" || len(second.Shared) != 1 || second.Shared[0] != (api.SharedSession{Session: "claude", Branch: "main", Worktree: "/src/v", Holds: "no claims"}) {
		t.Fatalf("%+v", second)
	}
	got := listed(t, e, tok, "")
	if len(got) != 2 || !slices.Equal(got[0].SharedWith, []string{"claude-2"}) || !slices.Equal(got[1].SharedWith, []string{"claude"}) {
		t.Fatalf("%+v", got)
	}

	// A claim made in the session lists it.
	c := e.Client()
	c.Agent = "claude"
	c.Header = http.Header{"Vaquero-Session": {first.Session.ID}}
	if r := c.API("POST", "/api/v1/tickets/VAQ-1/claim", tok, nil); r.Status != 200 {
		t.Fatalf("claim: %d %s", r.Status, r.Body)
	}
	r := c.API("POST", "/api/v1/sessions/"+first.Session.ID+"/touch", tok, map[string]any{"doing": "Building VAQ-1", "waiting": "input"})
	var s api.Session
	decode(t, r.Body, &s)
	if r.Status != 200 || s.Doing != "Building VAQ-1" || s.Waiting != "input" || !slices.Equal(s.Claims, []string{"VAQ-1"}) {
		t.Fatalf("touch: %d %s", r.Status, r.Body)
	}
	if r := c.API("POST", "/api/v1/sessions/"+first.Session.ID+"/touch", tok, map[string]any{"waiting": "nope"}); r.Status != 422 {
		t.Fatalf("bad waiting: %d %s", r.Status, r.Body)
	}
	// Ending it: 204, again no error; then only all=1 lists it.
	for range 2 {
		if r := c.API("DELETE", "/api/v1/sessions/"+first.Session.ID, tok, nil); r.Status != 204 {
			t.Fatalf("end: %d %s", r.Status, r.Body)
		}
	}
	if got := listed(t, e, tok, ""); len(got) != 1 || got[0].Name != "claude-2" || len(got[0].SharedWith) != 0 {
		t.Fatalf("after end: %+v", got)
	}
	all := listed(t, e, tok, "?all=1")
	if len(all) != 2 || all[0].EndedAt == nil {
		t.Fatalf("all: %+v", all)
	}
	if r := c.API("POST", "/api/v1/sessions/"+first.Session.ID+"/touch", tok, nil); r.Status != 404 {
		t.Fatalf("touch ended: %d %s", r.Status, r.Body)
	}
	// Another agent can't end or touch claude's session.
	other := e.Client()
	other.Agent = "codex"
	if r := other.API("DELETE", "/api/v1/sessions/"+second.Session.ID, tok, nil); r.Status != 404 {
		t.Fatalf("other ends: %d %s", r.Status, r.Body)
	}
	if r := other.API("POST", "/api/v1/sessions/"+second.Session.ID+"/touch", tok, nil); r.Status != 404 {
		t.Fatalf("other touches: %d %s", r.Status, r.Body)
	}
	if r := other.API("POST", "/api/v1/sessions", tok, map[string]any{"worktree": "relative"}); r.Status != 422 {
		t.Fatalf("relative worktree: %d %s", r.Status, r.Body)
	}
}

// Review focus: a header attaches only the acting actor's live session.
func TestSessionHeaderAttachesOnlyYourOwn(t *testing.T) {
	e, tok := agentEnv(t)
	mine := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 100}).Session
	theirs := startAs(t, e, tok, "codex", map[string]any{"harness_pid": 200}).Session
	comment := func(agent string, h http.Header) map[string]string {
		t.Helper()
		c := e.Client()
		c.Agent, c.Header = agent, h
		if r := c.API("POST", "/api/v1/tickets/VAQ-1/comments", tok, map[string]string{"body": "x"}); r.Status != 201 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		return newestMeta(t, e, tok)
	}
	if m := comment("claude", http.Header{"Vaquero-Session": {mine.ID}}); m["session"] != "claude" {
		t.Fatalf("own session: %v", m)
	}
	if m := comment("claude", http.Header{"Vaquero-Ancestors": {"9,100,1"}}); m["session"] != "claude" {
		t.Fatalf("own ancestors: %v", m)
	}
	for name, h := range map[string]http.Header{
		"another actor's id":        {"Vaquero-Session": {theirs.ID}},
		"another actor's ancestors": {"Vaquero-Ancestors": {"200"}},
		"unknown id":                {"Vaquero-Session": {"01JZZZZZZZZZZZZZZZZZZZZZZZ"}},
		"malformed ancestors":       {"Vaquero-Ancestors": {"100,x"}},
		"too many ancestors":        {"Vaquero-Ancestors": {strings.Repeat("7,", 64) + "100"}},
		"negative pid":              {"Vaquero-Ancestors": {"-100"}},
	} {
		if m := comment("claude", h); m["session"] != "" {
			t.Errorf("%s attached: %v", name, m)
		}
	}
	// An ended session attaches nothing.
	c := e.Client()
	c.Agent = "claude"
	if r := c.API("DELETE", "/api/v1/sessions/"+mine.ID, tok, nil); r.Status != 204 {
		t.Fatal(r.Body)
	}
	if m := comment("claude", http.Header{"Vaquero-Session": {mine.ID}}); m["session"] != "" {
		t.Fatalf("ended id attached: %v", m)
	}
	if m := comment("claude", http.Header{"Vaquero-Ancestors": {"100"}}); m["session"] != "" {
		t.Fatalf("ended ancestors attached: %v", m)
	}
}

// The nearest ancestor wins; two live sessions of one pid give the newest.
func TestSessionNearestAncestor(t *testing.T) {
	e, tok := agentEnv(t)
	far := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 300}).Session
	near := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 200}).Session
	c := e.Client()
	c.Agent = "claude"
	doing := func(ancestors, text string) {
		t.Helper()
		c.Header = http.Header{"Vaquero-Ancestors": {ancestors}}
		if r := c.API("POST", "/api/v1/sessions/current/touch", tok, map[string]string{"doing": text}); r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	doing("50,200,300", "near")
	byID := func() map[string]api.Session {
		out := map[string]api.Session{}
		for _, s := range listed(t, e, tok, "") {
			out[s.ID] = s
		}
		return out
	}
	if got := byID(); got[near.ID].Doing != "near" || got[far.ID].Doing != "" {
		t.Fatalf("%+v", got)
	}
	// A restarted harness server: a second session with pid 300.
	later := func() time.Time { return webtest.Start.Add(time.Second) }
	e.Deps.Now, e.Deps.Core.Now = later, later
	e.Rebuild()
	newer := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 300}).Session
	doing("300", "newest")
	if got := byID(); got[newer.ID].Doing != "newest" || got[far.ID].Doing != "" {
		t.Fatalf("%+v", got)
	}
}

// The owner (hooks and shell commands send no agent name) finds an agent's
// session by ancestors for its own-session calls; outside one is a 422.
func TestSessionCurrentForTheOwner(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 321}).Session
	c := e.Client()
	r := c.API("POST", "/api/v1/sessions/current/touch", tok, map[string]string{"doing": "x"})
	if r.Status != 422 || !strings.Contains(r.Body, `"no_session"`) || !strings.Contains(r.Body, "This call isn't in a session; run it through vaquero mcp.") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	c.Header = http.Header{"Vaquero-Ancestors": {"321"}}
	r = c.API("POST", "/api/v1/sessions/current/touch", tok, map[string]string{"doing": "from the shell"})
	var got api.Session
	decode(t, r.Body, &got)
	if r.Status != 200 || got.ID != s.ID || got.Doing != "from the shell" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// The owner's own changes still record no agent's session.
	if r := c.API("POST", "/api/v1/tickets/VAQ-1/comments", tok, map[string]string{"body": "x"}); r.Status != 201 {
		t.Fatal(r.Body)
	}
	if m := newestMeta(t, e, tok); m["session"] != "" {
		t.Fatalf("%v", m)
	}
	// An agent other than the session's finds nothing.
	c.Agent = "codex"
	if r := c.API("POST", "/api/v1/sessions/current/touch", tok, map[string]string{"doing": "x"}); r.Status != 422 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func hook(t *testing.T, e *webtest.Env, tok, ancestors, body string) api.HookAnswer {
	t.Helper()
	req, err := http.NewRequest("POST", e.Server.URL+"/api/v1/sessions/hook", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	req.Header.Set("Vaquero-Ancestors", ancestors)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if tok == "" {
		if res.StatusCode != 401 {
			t.Fatalf("no token: %d", res.StatusCode)
		}
		return api.HookAnswer{}
	}
	if res.StatusCode != 200 {
		t.Fatalf("%d", res.StatusCode)
	}
	var out api.HookAnswer
	b, _ := io.ReadAll(res.Body)
	decode(t, string(b), &out)
	return out
}

func TestSessionHookEvents(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 555}).Session
	state := func() api.Session {
		t.Helper()
		for _, x := range listed(t, e, tok, "?all=1") {
			if x.ID == s.ID {
				return x
			}
		}
		t.Fatal("gone")
		return api.Session{}
	}
	ev := func(name, extra string) string {
		return `{"session_id":"abc","transcript_path":"/t","cwd":"/src","hook_event_name":"` + name + `"` + extra + `}`
	}
	if a := hook(t, e, tok, "9,555", ev("Stop", `,"stop_hook_active":false`)); !a.Matched || a.Context != "" || state().Waiting != "input" {
		t.Fatalf("stop: %+v %+v", a, state())
	}
	if a := hook(t, e, tok, "555", ev("UserPromptSubmit", `,"prompt":"go"`)); !a.Matched || state().Waiting != "" {
		t.Fatalf("prompt: %+v", a)
	}
	if a := hook(t, e, tok, "555", ev("Notification", `,"message":"m","notification_type":"permission_prompt"`)); !a.Matched || state().Waiting != "permission" {
		t.Fatalf("permission: %+v", a)
	}
	if a := hook(t, e, tok, "555", ev("PostToolUse", `,"tool_name":"Bash"`)); !a.Matched || state().Waiting != "" {
		t.Fatalf("tool: %+v", a)
	}
	if a := hook(t, e, tok, "555", ev("Notification", `,"notification_type":"idle_prompt"`)); !a.Matched || state().Waiting != "input" {
		t.Fatalf("idle: %+v", a)
	}
	if a := hook(t, e, tok, "555", ev("Notification", `,"notification_type":"auth_success"`)); !a.Matched || state().Waiting != "input" {
		t.Fatalf("other notification: %+v", a)
	}
	// Run Y final review: no hook overwrites a decision wait; only /wait
	// sets and clears it.
	// (While the decision it names is open: VAQ-233.)
	owner := e.Client()
	open := askAs(t, e, tok, "claude", "Which way?").ID
	if r := owner.API("POST", "/api/v1/sessions/"+s.ID+"/touch", tok, map[string]any{"waiting": "decision", "waiting_on": []string{open}}); r.Status != 200 {
		t.Fatalf("mark: %d %s", r.Status, r.Body)
	}
	for _, body := range []string{
		ev("PostToolUse", `,"tool_name":"Bash"`), ev("Stop", ""), ev("Notification", `,"notification_type":"idle_prompt"`),
		ev("UserPromptSubmit", `,"prompt":"go"`), ev("Notification", `,"notification_type":"permission_prompt"`),
	} {
		if a := hook(t, e, tok, "555", body); !a.Matched || state().Waiting != "decision" || !slices.Equal(state().WaitingOn, []string{open}) {
			t.Fatalf("%s: %+v %+v", body, a, state())
		}
	}
	if r := owner.API("POST", "/api/v1/sessions/"+s.ID+"/touch", tok, map[string]any{"waiting": "input", "waiting_on": []string{}}); r.Status != 200 {
		t.Fatalf("unmark: %d %s", r.Status, r.Body)
	}
	if a := hook(t, e, tok, "555", ev("PreCompact", "")); a.Matched {
		t.Fatalf("unknown event: %+v", a)
	}
	// Not in the session, or nonsense: matched false, still 200.
	for _, body := range []string{ev("Stop", ""), "not json", "[]"} {
		if a := hook(t, e, tok, "777", body); a.Matched {
			t.Fatalf("%s: %+v", body, a)
		}
	}
	// /clear and resume go on in the same harness: the session stays.
	for _, reason := range []string{"clear", "resume"} {
		if a := hook(t, e, tok, "555", ev("SessionEnd", `,"reason":"`+reason+`"`)); !a.Matched || state().EndedAt != nil {
			t.Fatalf("%s ended it: %+v", reason, a)
		}
	}
	if a := hook(t, e, tok, "555", ev("SessionEnd", `,"reason":"logout"`)); !a.Matched || state().EndedAt == nil {
		t.Fatalf("end: %+v %+v", a, state())
	}
	if a := hook(t, e, tok, "555", ev("Stop", "")); a.Matched {
		t.Fatalf("after end: %+v", a)
	}
	hook(t, e, "", "555", ev("Stop", ""))
}

// Ruling Y-R9: SessionStart says who shares the work, leaving out the
// sender's own session, whether or not it has registered.
func TestSessionHookSessionStartContext(t *testing.T) {
	e, tok := agentEnv(t)
	start := func(extra string) string {
		return `{"session_id":"abc","cwd":"/src/v","hook_event_name":"SessionStart","source":"startup"` + extra + `}`
	}
	place := `,"vq_worktree":"/src/v-2","vq_repo_root":"/src/v","vq_branch":"main"`
	if a := hook(t, e, tok, "10,20", start(place)); a.Context != "" || a.Matched {
		t.Fatalf("nobody else: %+v", a)
	}
	startAs(t, e, tok, "claude", map[string]any{"harness_pid": 20, "worktree": "/src/v-2", "repo_root": "/src/v", "branch": "main"})
	if a := hook(t, e, tok, "10,20", start(place)); a.Context != "" || !a.Matched {
		t.Fatalf("only its own: %+v", a)
	}
	startAs(t, e, tok, "codex", map[string]any{"harness_pid": 30, "worktree": "/src/v", "repo_root": "/src/v", "branch": "main"})
	startAs(t, e, tok, "claude", map[string]any{"harness_pid": 40, "worktree": "/src/v-2", "repo_root": "/src/v", "branch": "run-y"})
	startAs(t, e, tok, "claude", map[string]any{"harness_pid": 50, "worktree": "/src/w", "repo_root": "/src/w", "branch": "main"})
	want := "Vaquero: another live session shares this work.\n" +
		"codex is on branch main in /src/v: no claims.\n" +
		"claude-2 is on branch run-y in /src/v-2: no claims.\n" +
		"Before you claim a ticket, edit files or create a branch, stop and ask the owner in the terminal: continue or stop? Quote the line above about that session in your question."
	if a := hook(t, e, tok, "10,20", start(place)); a.Context != want {
		t.Fatalf("got %q", a.Context)
	}
	// Before its own session registered, its worktree's other session
	// shows too: the hook's ancestors don't name pid 20 here.
	if a := hook(t, e, tok, "10,99", start(place)); !strings.Contains(a.Context, "claude is on branch main in /src/v-2: no claims.") {
		t.Fatalf("got %q", a.Context)
	}
	// An outer harness the sender was started from (pid 30, further up
	// its ancestry) still shows; only the nearest match is its own.
	if a := hook(t, e, tok, "10,20,30", start(place)); !strings.Contains(a.Context, "codex is on branch main in /src/v: no claims.") {
		t.Fatalf("outer harness left out: %q", a.Context)
	}
	// A twin of its own session (a second bridge under harness 20) is
	// the same harness, not another session.
	startAs(t, e, tok, "claude", map[string]any{"harness_pid": 20, "worktree": "/src/v-2", "repo_root": "/src/v", "branch": "main"})
	if a := hook(t, e, tok, "10,20", start(place)); a.Context != want {
		t.Fatalf("twin: %q", a.Context)
	}
	// Run Y final review: the note comes on startup, resume or no source;
	// a clear or a compaction carries on, so it isn't asked again.
	for source, says := range map[string]bool{"startup": true, "resume": true, "": true, "clear": false, "compact": false} {
		body := `{"session_id":"abc","cwd":"/src/v","hook_event_name":"SessionStart"` + place + `}`
		if source != "" {
			body = `{"session_id":"abc","cwd":"/src/v","hook_event_name":"SessionStart","source":"` + source + `"` + place + `}`
		}
		if a := hook(t, e, tok, "10,20", body); (a.Context != "") != says {
			t.Errorf("source %q: %q", source, a.Context)
		}
	}
	// Without ancestors its own session can't be told apart: no context.
	if a := hook(t, e, tok, "", start(place)); a.Context != "" {
		t.Fatalf("no ancestors: %q", a.Context)
	}
	// No place, or a relative one, shares nothing.
	for _, extra := range []string{"", `,"vq_worktree":"src/v-2","vq_branch":"main"`} {
		if a := hook(t, e, tok, "10", start(extra)); a.Context != "" {
			t.Fatalf("%s: %q", extra, a.Context)
		}
	}
}

// Run Y: a session's change that writes no event is announced as its own
// event with no id ("sessions"), never as a change, so live parts that
// don't show sessions stay put.
func TestStreamWakesOnSessionChange(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", nil).Session
	lines, _ := openStream(t, e.Server.URL)
	time.Sleep(50 * time.Millisecond)
	seq := seqNow(t, e)
	c := e.Client()
	c.Agent = "claude"
	// A touch that changes nothing stays quiet.
	if r := c.API("POST", "/api/v1/sessions/"+s.ID+"/touch", tok, nil); r.Status != 200 {
		t.Fatal(r.Body)
	}
	quiet(t, lines, "event: sessions", 150*time.Millisecond)
	// changed_at moves with the clock, which webtest holds still.
	later := func() time.Time { return webtest.Start.Add(time.Second) }
	e.Deps.Now, e.Deps.Core.Now = later, later
	e.Rebuild()
	if r := c.API("POST", "/api/v1/sessions/"+s.ID+"/touch", tok, map[string]string{"doing": "Reading"}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	waitFor(t, lines, "event: sessions", time.Second)
	if seqNow(t, e) != seq {
		t.Fatal("a touch wrote an event")
	}
	// Another such touch: still no change event.
	later2 := func() time.Time { return webtest.Start.Add(2 * time.Second) }
	e.Deps.Now, e.Deps.Core.Now = later2, later2
	e.Rebuild()
	if r := c.API("POST", "/api/v1/sessions/"+s.ID+"/touch", tok, map[string]string{"doing": "Writing"}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	waitFor(t, lines, "event: sessions", time.Second)
	quiet(t, lines, "event: change", 150*time.Millisecond)
	// A start wakes it as an event does.
	startAs(t, e, tok, "codex", nil)
	waitFor(t, lines, "id: "+strconv.FormatInt(seqNow(t, e), 10), time.Second)
	// And, since the sessions changed too, as a sessions event: a page
	// with no Now group yet learns a session is live (VAQ-233).
	waitFor(t, lines, "event: sessions", time.Second)
}

// VAQ-233: a session that goes quiet writes nothing, so while any session
// is live the stream sends "sessions" once a minute and pages redraw the
// quiet state and the ages; with none live it sends no tick.
func TestStreamTicksWhileSessionsLive(t *testing.T) {
	handlers.SetStreamSessionsTick(t, 100*time.Millisecond)
	e, tok := agentEnv(t)
	lines, _ := openStream(t, e.Server.URL)
	quiet(t, lines, "event: sessions", 350*time.Millisecond)
	s := startAs(t, e, tok, "claude", nil).Session
	waitFor(t, lines, "event: sessions", time.Second)
	// No change since: the tick alone, again and again.
	waitFor(t, lines, "event: sessions", time.Second)
	waitFor(t, lines, "event: sessions", time.Second)
	if err := e.Deps.Core.EndSession(t.Context(), e.Deps.Actor.ID, s.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, lines, "event: change", time.Second)
	// The end's own sessions event, then quiet.
	waitFor(t, lines, "event: sessions", time.Second)
	quiet(t, lines, "event: sessions", 350*time.Millisecond)
}

// Twins (two bridges under one harness) aren't shared with each other,
// and a list marks the caller's own session current.
func TestSessionTwinsAndCurrent(t *testing.T) {
	e, tok := agentEnv(t)
	at := map[string]any{"harness_pid": 77, "worktree": "/src/v", "repo_root": "/src/v", "branch": "main"}
	a := startAs(t, e, tok, "claude", at)
	b := startAs(t, e, tok, "claude", at)
	if len(b.Shared) != 0 {
		t.Fatalf("twin shared: %+v", b.Shared)
	}
	other := startAs(t, e, tok, "codex", map[string]any{"harness_pid": 88, "worktree": "/src/v", "repo_root": "/src/v", "branch": "main"})
	if len(other.Shared) != 2 {
		t.Fatalf("other: %+v", other.Shared)
	}
	c := e.Client()
	c.Agent = "claude"
	c.Header = http.Header{"Vaquero-Session": {a.Session.ID}}
	var got []api.Session
	decode(t, c.API("GET", "/api/v1/sessions", tok, nil).Body, &got)
	for _, s := range got {
		if s.Current != (s.ID == a.Session.ID) {
			t.Errorf("%s current %v", s.Name, s.Current)
		}
		if s.ID != other.Session.ID && !slices.Equal(s.SharedWith, []string{"codex"}) {
			t.Errorf("%s shared with %v", s.Name, s.SharedWith)
		}
	}
	// No session: nothing current.
	for _, s := range listed(t, e, tok, "") {
		if s.Current {
			t.Errorf("%s current without a session", s.Name)
		}
	}
}

// Run Y final review: a claim's answer warns when its session shares the
// worktree or branch with another live session, after any claim warning;
// a twin, an unshared session or no session gives none.
func TestClaimWarnsOfASharedSession(t *testing.T) {
	e, tok := agentEnv(t)
	for _, title := range []string{"Second", "Third"} {
		if r := e.Client().API("POST", "/api/v1/projects/VAQ/tickets", tok, map[string]any{"title": title}); r.Status != 201 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	a := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 61, "worktree": "/src/v", "repo_root": "/src/v", "branch": "main"}).Session
	startAs(t, e, tok, "claude", map[string]any{"harness_pid": 61, "worktree": "/src/v", "repo_root": "/src/v", "branch": "main"}) // a twin
	claim := func(agent, key string, h http.Header) api.Ticket {
		t.Helper()
		c := e.Client()
		c.Agent, c.Header = agent, h
		r := c.API("POST", "/api/v1/tickets/"+key+"/claim", tok, nil)
		if r.Status != 200 {
			t.Fatalf("claim: %d %s", r.Status, r.Body)
		}
		var out api.Ticket
		decode(t, r.Body, &out)
		return out
	}
	if got := claim("claude", "VAQ-1", http.Header{"Vaquero-Session": {a.ID}}); got.Warning != "" {
		t.Fatalf("twin warned: %q", got.Warning)
	}
	startAs(t, e, tok, "codex", map[string]any{"harness_pid": 62, "worktree": "/src/v-2", "repo_root": "/src/v", "branch": "main"})
	startAs(t, e, tok, "codex", map[string]any{"harness_pid": 63, "worktree": "/src/v"})
	want := "codex also works on branch main in /src/v-2 (no claims); ask the owner whether to continue, quoting this. " +
		"codex-2 also works in /src/v (no claims); ask the owner whether to continue, quoting this."
	// By ancestry too, as vaquero claim --agent claude sends it.
	if got := claim("claude", "VAQ-1", http.Header{"Vaquero-Ancestors": {"5,61"}}); got.Warning != want {
		t.Fatalf("got %q", got.Warning)
	}
	// The short answer carries it too.
	c := e.Client()
	c.Agent, c.Header = "claude", http.Header{"Vaquero-Session": {a.ID}}
	r := c.API("POST", "/api/v1/tickets/VAQ-2/claim?view=summary", tok, nil)
	var brief api.TicketBrief
	decode(t, r.Body, &brief)
	if r.Status != 200 || brief.Warning != want {
		t.Fatalf("summary: %d %s", r.Status, r.Body)
	}
	// Only a claim warns: a heartbeat doesn't.
	r = c.API("POST", "/api/v1/tickets/VAQ-2/heartbeat", tok, nil)
	if r.Status != 200 || strings.Contains(r.Body, "also works") {
		t.Fatalf("heartbeat: %d %s", r.Status, r.Body)
	}
	if got := claim("codex", "VAQ-3", nil); got.Warning != "" {
		t.Fatalf("no session warned: %q", got.Warning)
	}
}

// Run Y final review: a hook pins its session by the harness's session_id.
// Once session A recorded "a", a hook naming "b" from under A's harness (a
// second agent started from A's shell, its own bridge not registered)
// matches nothing: it doesn't mark or end A, and its SessionStart lists A
// as sharing the work.
func TestSessionHookPinsTheHarnessSession(t *testing.T) {
	e, tok := agentEnv(t)
	place := map[string]any{"harness_pid": 600, "worktree": "/src/v", "repo_root": "/src/v", "branch": "main"}
	a := startAs(t, e, tok, "claude", place).Session
	state := func() api.Session {
		t.Helper()
		for _, x := range listed(t, e, tok, "?all=1") {
			if x.ID == a.ID {
				return x
			}
		}
		t.Fatal("gone")
		return api.Session{}
	}
	ev := func(id, name, extra string) string {
		return `{"session_id":"` + id + `","cwd":"/src/v","hook_event_name":"` + name + `"` + extra + `}`
	}
	// A session with no recorded id matches as before, and records it.
	if h := hook(t, e, tok, "9,600", ev("a", "UserPromptSubmit", "")); !h.Matched {
		t.Fatalf("first hook: %+v", h)
	}
	if h := hook(t, e, tok, "9,600", ev("a", "Stop", "")); !h.Matched || state().Waiting != "input" {
		t.Fatalf("own hook: %+v %+v", h, state())
	}
	if h := hook(t, e, tok, "9,600", ev("a", "UserPromptSubmit", "")); !h.Matched || state().Waiting != "" {
		t.Fatalf("own busy: %+v", h)
	}
	// The nested harness's hooks: ancestors 70 (sh), 80 (its harness), then A's.
	nested := "70,80,9,600"
	if h := hook(t, e, tok, nested, ev("b", "Stop", "")); h.Matched || state().Waiting != "" {
		t.Fatalf("nested stop: %+v %+v", h, state())
	}
	if h := hook(t, e, tok, nested, ev("b", "SessionEnd", `,"reason":"other"`)); h.Matched || state().EndedAt != nil {
		t.Fatalf("nested end: %+v %+v", h, state())
	}
	start := ev("b", "SessionStart", `,"source":"startup","vq_worktree":"/src/v","vq_repo_root":"/src/v","vq_branch":"main"`)
	if h := hook(t, e, tok, nested, start); h.Matched || !strings.Contains(h.Context, "claude is on branch main in /src/v: no claims.") {
		t.Fatalf("nested start: %+v", h)
	}
	// A hook naming no id still matches by ancestry.
	if h := hook(t, e, tok, "9,600", `{"hook_event_name":"Stop"}`); !h.Matched {
		t.Fatalf("no id: %+v", h)
	}
	// The CLI's own-session calls keep plain ancestry.
	c := e.Client()
	c.Header = http.Header{"Vaquero-Ancestors": {nested}}
	if r := c.API("POST", "/api/v1/sessions/current/touch", tok, map[string]string{"doing": "x"}); r.Status != 200 {
		t.Fatalf("doing: %d %s", r.Status, r.Body)
	}
}

// VAQ-245 (Z-R3): a hook pins the harness session id only when its match is
// at ancestor position 0 or 1; a deeper match still matches but never pins.
func TestHookPinsOnlyFromNearAncestors(t *testing.T) {
	e, tok := agentEnv(t)
	a := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 100, "worktree": "/src/v", "repo_root": "/src/v", "branch": "main"}).Session
	ended := func() bool {
		t.Helper()
		for _, x := range listed(t, e, tok, "?all=1") {
			if x.ID == a.ID {
				return x.EndedAt != nil
			}
		}
		t.Fatal("gone")
		return false
	}
	ev := func(id, name, extra string) string {
		return `{"session_id":"` + id + `","cwd":"/src/v","hook_event_name":"` + name + `"` + extra + `}`
	}
	// Position 2: matches, doesn't pin.
	if h := hook(t, e, tok, "300,200,100", ev("n", "SessionStart", `,"source":"startup"`)); !h.Matched {
		t.Fatalf("deep start: %+v", h)
	}
	// A's own hook pins "a": it would be refused had "n" been recorded.
	if h := hook(t, e, tok, "100", ev("a", "UserPromptSubmit", "")); !h.Matched {
		t.Fatalf("own hook: %+v", h)
	}
	// Now "n" matches nothing and can't end A.
	if h := hook(t, e, tok, "300,200,100", ev("n", "SessionEnd", `,"reason":"other"`)); h.Matched || ended() {
		t.Fatalf("deep end: %+v ended=%v", h, ended())
	}

	// Position 1 (the harness is the hook's grandparent, as through a
	// shell): matches and pins, the boundary of the ruling (VAQ-245).
	b := startAs(t, e, tok, "codex", map[string]any{"harness_pid": 400, "worktree": "/src/w", "repo_root": "/src/w", "branch": "main"}).Session
	if h := hook(t, e, tok, "200,400", ev("p", "UserPromptSubmit", "")); !h.Matched {
		t.Fatalf("near hook: %+v", h)
	}
	if got, err := e.Deps.R.GetSession(bg, b.ID); err != nil || got.HarnessSession != "p" {
		t.Fatalf("position 1 didn't pin: %q %v", got.HarnessSession, err)
	}
	// Pinned to "p": another id at the harness itself no longer matches.
	if h := hook(t, e, tok, "400", ev("b", "UserPromptSubmit", "")); h.Matched {
		t.Fatalf("after the pin: %+v", h)
	}
}

// VAQ-233, ruling Z-R8: a touch carries the branch now and whether the
// session just did something; the busy hooks mark it active, a stop
// doesn't.
func TestSessionTouchBranchAndActivity(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 555, "branch": "main"}).Session
	at := func(n int) string {
		t.Helper()
		later := func() time.Time { return webtest.Start.Add(time.Duration(n) * time.Minute) }
		e.Deps.Now, e.Deps.Core.Now = later, later
		e.Rebuild()
		return timefmt.Format(later())
	}
	row := func() (branch, active string) {
		t.Helper()
		got, err := e.Deps.R.GetSession(bg, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Branch, got.ActiveAt
	}
	c := e.Client()
	c.Agent = "claude"
	one := at(1)
	if r := c.API("POST", "/api/v1/sessions/"+s.ID+"/touch", tok, map[string]any{"branch": "run-z"}); r.Status != 200 {
		t.Fatalf("touch: %d %s", r.Status, r.Body)
	}
	if b, a := row(); b != "run-z" || a == one {
		t.Fatalf("plain touch: %s %s", b, a)
	}
	if r := c.API("POST", "/api/v1/sessions/"+s.ID+"/touch", tok, map[string]any{"active": true}); r.Status != 200 {
		t.Fatalf("touch: %d %s", r.Status, r.Body)
	}
	if b, a := row(); b != "run-z" || a != one {
		t.Fatalf("active touch: %s %s", b, a)
	}
	ev := func(name string) string {
		return `{"session_id":"abc","cwd":"/src","hook_event_name":"` + name + `"}`
	}
	two := at(2)
	if a := hook(t, e, tok, "555", ev("PostToolUse")); !a.Matched {
		t.Fatalf("tool: %+v", a)
	}
	if _, a := row(); a != two {
		t.Fatalf("after a tool: %s", a)
	}
	at(3)
	if a := hook(t, e, tok, "555", ev("Stop")); !a.Matched {
		t.Fatalf("stop: %+v", a)
	}
	if _, a := row(); a != two {
		t.Fatalf("a stop marked it active: %s", a)
	}
	four := at(4)
	if a := hook(t, e, tok, "555", ev("UserPromptSubmit")); !a.Matched {
		t.Fatalf("prompt: %+v", a)
	}
	if _, a := row(); a != four {
		t.Fatalf("after a prompt: %s", a)
	}
}

// VAQ-285: the warning says what the other session holds: a doing line and
// its commits on the branch in the last hour; with none of them, and no
// claims, it is coordinating.
func TestSharedWarningSaysWhatTheOtherHolds(t *testing.T) {
	e, c, tok, repo := gitWorld(t)
	e.SetClock(gittest.FixedTime.Add(30 * time.Minute))
	e.Rebuild()
	place := `,"vq_worktree":"` + repo.Dir + `","vq_repo_root":"` + repo.Dir + `","vq_branch":"main"`
	start := `{"session_id":"abc","cwd":"` + repo.Dir + `","hook_event_name":"SessionStart","source":"startup"` + place + `}`
	other := startAs(t, e, tok, "codex", map[string]any{"harness_pid": 30, "worktree": repo.Dir, "repo_root": repo.Dir, "branch": "main"})
	// On main a count would be anyone's commits there, the owner's among
	// them (VAQ-326): none is claimed, and it isn't "coordinating" either.
	a := hook(t, e, tok, "10,20", start)
	if !strings.Contains(a.Context, "codex is on branch main in "+repo.Dir+": no claims.") || strings.Contains(a.Context, "commit") {
		t.Fatalf("on main: %q", a.Context)
	}
	// A commit on its own branch within the hour, and no doing line.
	repo.Branch("feat")
	repo.WriteCommit("b.md", "b", "feat work")
	repo.Checkout("main")
	if r := c.API("POST", "/api/v1/sessions/"+other.Session.ID+"/touch", tok, map[string]any{"branch": "feat"}); r.Status != 200 {
		t.Fatalf("touch: %d %s", r.Status, r.Body)
	}
	a = hook(t, e, tok, "10,20", start)
	if !strings.Contains(a.Context, "codex is on branch feat in "+repo.Dir+": no claims, 1 commit there in the last hour.") {
		t.Fatalf("with a commit: %q", a.Context)
	}
	if r := c.API("POST", "/api/v1/sessions/"+other.Session.ID+"/touch", tok, map[string]any{"doing": "Reading the specs"}); r.Status != 200 {
		t.Fatalf("touch: %d %s", r.Status, r.Body)
	}
	a = hook(t, e, tok, "10,20", start)
	if !strings.Contains(a.Context, `codex is on branch feat in `+repo.Dir+`: doing "Reading the specs"; 1 commit there in the last hour.`) ||
		!strings.Contains(a.Context, "Quote the line above") {
		t.Fatalf("with a doing line: %q", a.Context)
	}
}

// VAQ-322 (I1): the holds' git reads open each project's repo once and
// stay well inside the hook's 2 s budget. With git blocked, the warning
// still arrives in time, without the commit count.
func TestSharedWarningSurvivesSlowGit(t *testing.T) {
	e, c, tok, repo := gitWorld(t)
	e.SetClock(gittest.FixedTime.Add(30 * time.Minute))
	e.Rebuild()
	place := `,"vq_worktree":"` + repo.Dir + `","vq_repo_root":"` + repo.Dir + `","vq_branch":"main"`
	start := `{"session_id":"abc","cwd":"` + repo.Dir + `","hook_event_name":"SessionStart","source":"startup"` + place + `}`
	repo.Branch("feat")
	repo.WriteCommit("b.md", "b", "feat work")
	repo.Checkout("main")
	other := startAs(t, e, tok, "codex", map[string]any{"harness_pid": 30, "worktree": repo.Dir, "repo_root": repo.Dir, "branch": "feat"})
	startAs(t, e, tok, "codex-2", map[string]any{"harness_pid": 40, "worktree": repo.Dir, "repo_root": repo.Dir, "branch": "feat"})
	if r := c.API("POST", "/api/v1/sessions/"+other.Session.ID+"/touch", tok, map[string]any{"doing": "Reading the specs"}); r.Status != 200 {
		t.Fatalf("touch: %d %s", r.Status, r.Body)
	}

	// Two sessions in one project: its repo is opened once.
	rec := gittest.Record(e.Deps.Git)
	a := hook(t, e, tok, "10,20", start)
	if !strings.Contains(a.Context, `codex is on branch feat in `+repo.Dir+`: doing "Reading the specs"; 1 commit there in the last hour.`) ||
		!strings.Contains(a.Context, "codex-2 is on branch feat in "+repo.Dir+": no claims, 1 commit there in the last hour.") {
		t.Fatalf("with git: %q", a.Context)
	}
	opens := 0
	for _, call := range rec.Calls() {
		if slices.Contains(call, "--is-inside-work-tree") {
			opens++
		}
	}
	if opens != 1 {
		t.Fatalf("opened the repo %d times, not once", opens)
	}

	// Every git read blocks until its deadline.
	e.Deps.Git.Wrap(func(next gitread.RunFunc) gitread.RunFunc {
		return func(ctx context.Context, dir string, args []string, env []string, limit int) ([]byte, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
	})
	began := time.Now()
	a = hook(t, e, tok, "10,20", start)
	if took := time.Since(began); took > time.Second {
		t.Fatalf("the hook waited %v on git", took)
	}
	if !strings.Contains(a.Context, `codex is on branch feat in `+repo.Dir+`: doing "Reading the specs".`) ||
		!strings.Contains(a.Context, "codex-2 is on branch feat in "+repo.Dir+": no claims.") ||
		!strings.Contains(a.Context, "Quote the line above") {
		t.Fatalf("with git blocked: %q", a.Context)
	}
}

// VAQ-308: Vaquero-Ancestors counts only from this machine. In hosted mode a
// request on the public Host (a tunnel's agent connects from loopback too)
// carries another machine's pids and attaches nothing; the same header on a
// loopback Host does attach.
func TestHostedAncestryOnlyFromThisMachine(t *testing.T) {
	e := webtest.NewHosted(t, "https://vq.example.com")
	p, err := e.Deps.Core.CreateProject(t.Context(), e.Deps.Actor.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.CreateTicket(t.Context(), e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "First"}); err != nil {
		t.Fatal(err)
	}
	tok := e.Token(t)
	startAs(t, e, tok, "claude", map[string]any{"harness_pid": 100})
	comment := func(host string) map[string]string {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), "POST", e.Server.URL+"/api/v1/tickets/VAQ-1/comments", strings.NewReader(`{"body":"x"}`))
		if host != "" {
			req.Host = host
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Vaquero-Agent", "claude")
		req.Header.Set("Vaquero-Ancestors", "9,100,1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 201 {
			t.Fatalf("comment on %q: %d", host, res.StatusCode)
		}
		return newestMeta(t, e, tok)
	}
	if m := comment(""); m["session"] != "claude" {
		t.Fatalf("loopback host: %v", m)
	}
	if m := comment("vq.example.com"); m["session"] != "" {
		t.Fatalf("public host attached a session: %v", m)
	}
}

func TestLoopbackPeer(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:5000": true, "[::1]:5000": true, "[::ffff:127.0.0.1]:1": true,
		"203.0.113.9:80": false, "[2001:db8::1]:80": false, "": false, "garbage": false,
	} {
		if got := handlers.LoopbackPeer(addr); got != want {
			t.Errorf("%q: %v", addr, got)
		}
	}
}
