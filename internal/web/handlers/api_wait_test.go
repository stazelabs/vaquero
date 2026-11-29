package handlers_test

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// waitResult is one GET /api/v1/wait's outcome.
type waitResult struct {
	status  int
	body    string
	ans     api.WaitAnswer
	elapsed time.Duration
	err     error
}

// waitCall makes GET /api/v1/wait?query as agent ("" for the owner), with
// more headers, on its own goroutine-safe client; the answer arrives on
// the channel.
func waitCall(e *webtest.Env, tok, agent, query string, header http.Header) <-chan waitResult {
	out := make(chan waitResult, 1)
	go func() {
		start := time.Now()
		req, err := http.NewRequest("GET", e.Server.URL+"/api/v1/wait?"+query, nil)
		if err != nil {
			out <- waitResult{err: err}
			return
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if agent != "" {
			req.Header.Set("Vaquero-Agent", agent)
		}
		maps.Copy(req.Header, header)
		res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
		if err != nil {
			out <- waitResult{err: err}
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		r := waitResult{status: res.StatusCode, body: string(b), elapsed: time.Since(start), err: err}
		if res.StatusCode == 200 {
			r.err = json.Unmarshal(b, &r.ans)
		}
		out <- r
	}()
	return out
}

// got reads a wait's outcome, failing the test after 10 s.
func waitGot(t *testing.T, ch <-chan waitResult) waitResult {
	t.Helper()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("the wait never answered")
	}
	return waitResult{}
}

// until polls cond every 5 ms for up to 5 s.
func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func askAs(t *testing.T, e *webtest.Env, tok, agent, question string) api.Decision {
	t.Helper()
	c := e.Client()
	c.Agent = agent
	r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "question", "question": question,
		"options": []map[string]string{{"label": "Left"}, {"label": "Right"}}})
	if r.Status != 201 {
		t.Fatalf("ask: %d %s", r.Status, r.Body)
	}
	var d api.Decision
	decode(t, r.Body, &d)
	return d
}

// sessionNamed is the live session called name.
func sessionNamed(t *testing.T, e *webtest.Env, tok, name string) api.Session {
	t.Helper()
	for _, s := range listed(t, e, tok, "") {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no session %s", name)
	return api.Session{}
}

// An answer while a wait holds ends it within a poll; the session waits
// on the decision meanwhile and on nothing after.
func TestWaitAnswerDuringHold(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", nil)
	q := askAs(t, e, tok, "claude", "Which way?")
	ch := waitCall(e, tok, "claude", "decision="+q.ID+"&timeout=20", http.Header{"Vaquero-Session": {s.Session.ID}})
	until(t, "the session waits on the decision", func() bool {
		ss := sessionNamed(t, e, tok, "claude")
		return ss.Waiting == "decision" && slices.Equal(ss.WaitingOn, []string{q.ID})
	})
	answered := time.Now()
	if r := e.Client().API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, map[string]any{"option": "Left"}); r.Status != 200 {
		t.Fatalf("answer: %d %s", r.Status, r.Body)
	}
	r := waitGot(t, ch)
	if since := time.Since(answered); since > 2*time.Second {
		t.Fatalf("answered after %v", since)
	}
	if r.status != 200 || !r.ans.Done || len(r.ans.Decisions) != 1 || r.ans.Decisions[0].State != "answered" || r.ans.Decisions[0].Answer != "Left" || r.ans.Note != "" {
		t.Fatalf("%d %s", r.status, r.body)
	}
	until(t, "the session waits on nothing again", func() bool {
		ss := sessionNamed(t, e, tok, "claude")
		return ss.Waiting == "" && len(ss.WaitingOn) == 0
	})
}

// A held answer (VAQ-222) is an answer: the wait ends with held true.
func TestWaitHeldAnswerIsDone(t *testing.T) {
	e, tok := holdWorld(t)
	c := e.Client()
	q := askQuestion(t, c, tok)
	if r := c.API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, map[string]any{"option": "Left"}); r.Status != 200 {
		t.Fatalf("answer: %d %s", r.Status, r.Body)
	}
	r := waitGot(t, waitCall(e, tok, "", "decision="+q.ID, nil))
	if !r.ans.Done || !r.ans.Decisions[0].Held {
		t.Fatalf("%s", r.body)
	}
}

// A withdrawn decision ends the wait: it is no longer open, so the wait
// is done; vaquero wait tells a withdrawal from an answer by its state.
func TestWaitWithdrawn(t *testing.T) {
	e, tok := agentEnv(t)
	q := askAs(t, e, tok, "claude", "Which way?")
	ch := waitCall(e, tok, "claude", "decision="+q.ID+"&timeout=20", nil)
	c := e.Client()
	c.Agent = "claude"
	if r := c.API("POST", "/api/v1/decisions/"+q.ID+"/withdraw", tok, nil); r.Status != 200 {
		t.Fatalf("withdraw: %d %s", r.Status, r.Body)
	}
	r := waitGot(t, ch)
	if !r.ans.Done || r.ans.Decisions[0].State != "withdrawn" || r.ans.Note != "" {
		t.Fatalf("%s", r.body)
	}
}

// At its timeout a wait answers not done, saying to wait again.
func TestWaitTimeout(t *testing.T) {
	e, tok := agentEnv(t)
	q := askAs(t, e, tok, "claude", "Which way?")
	r := waitGot(t, waitCall(e, tok, "claude", "decision="+q.ID+"&timeout=1", nil))
	if r.ans.Done || r.ans.Note != "Still open; call wait again." || r.ans.Decisions[0].State != "open" || r.elapsed < time.Second {
		t.Fatalf("%v %s", r.elapsed, r.body)
	}
}

// Shutdown ends a held wait at once, not done.
func TestWaitEndsOnShutdown(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", nil)
	q := askAs(t, e, tok, "claude", "Which way?")
	ch := waitCall(e, tok, "claude", "decision="+q.ID, http.Header{"Vaquero-Session": {s.Session.ID}})
	until(t, "the wait holds", func() bool { return sessionNamed(t, e, tok, "claude").Waiting == "decision" })
	e.Shutdown()
	r := waitGot(t, ch)
	if r.status != 200 || r.ans.Done || r.elapsed > 5*time.Second {
		t.Fatalf("%d %v %s", r.status, r.elapsed, r.body)
	}
	// Nothing writes during the drain: the mark stays.
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "decision" || !slices.Equal(ss.WaitingOn, []string{q.ID}) {
		t.Fatalf("restored during shutdown: %+v", ss)
	}
}

// A wait that times out keeps the session waiting on the decision, so a
// repeat doesn't flicker it; the request that ends the wait clears it,
// even one that answers at once without holding.
func TestWaitTimeoutKeepsTheMark(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", nil)
	q := askAs(t, e, tok, "claude", "Which way?")
	hdr := http.Header{"Vaquero-Session": {s.Session.ID}}
	if r := waitGot(t, waitCall(e, tok, "claude", "decision="+q.ID+"&timeout=1", hdr)); r.ans.Done {
		t.Fatalf("%s", r.body)
	}
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "decision" || !slices.Equal(ss.WaitingOn, []string{q.ID}) {
		t.Fatalf("cleared on a timeout: %+v", ss)
	}
	if r := e.Client().API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, map[string]any{"option": "Left"}); r.Status != 200 {
		t.Fatalf("answer: %d %s", r.Status, r.Body)
	}
	if r := waitGot(t, waitCall(e, tok, "claude", "decision="+q.ID, hdr)); !r.ans.Done {
		t.Fatalf("%s", r.body)
	}
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "" || len(ss.WaitingOn) != 0 {
		t.Fatalf("still marked: %+v", ss)
	}
}

// for_me waits for a decision the caller asked to change, ignoring
// others'.
func TestWaitForMe(t *testing.T) {
	e, tok := agentEnv(t)
	mine := askAs(t, e, tok, "claude", "Mine?")
	theirs := askAs(t, e, tok, "codex", "Theirs?")
	ch := waitCall(e, tok, "claude", "for_me=1&timeout=20", nil)
	answer := func(id string) {
		if r := e.Client().API("POST", "/api/v1/decisions/"+id+"/answer", tok, map[string]any{"option": "Left"}); r.Status != 200 {
			t.Fatalf("answer: %d %s", r.Status, r.Body)
		}
	}
	answer(theirs.ID)
	// Someone else's answer leaves it waiting.
	select {
	case r := <-ch:
		t.Fatalf("ended on another's decision: %s", r.body)
	case <-time.After(200 * time.Millisecond):
	}
	answer(mine.ID)
	r := waitGot(t, ch)
	if !r.ans.Done || len(r.ans.Changed) != 1 || r.ans.Changed[0].ID != mine.ID || len(r.ans.Decisions) != 0 {
		t.Fatalf("%s", r.body)
	}
	// since picks up from an earlier answer's seq: nothing new, so it times out.
	r2 := waitGot(t, waitCall(e, tok, "claude", "for_me=1&timeout=1&since="+strconv.FormatInt(r.ans.Seq, 10), nil))
	if r2.ans.Done || len(r2.ans.Changed) != 0 {
		t.Fatalf("%s", r2.body)
	}
	// since=0 finds it.
	if r3 := waitGot(t, waitCall(e, tok, "claude", "for_me=1&since=0", nil)); !r3.ans.Done || len(r3.ans.Changed) != 1 {
		t.Fatalf("%s", r3.body)
	}
}

// A ticket that is ready answers at once.
func TestWaitReadyTicket(t *testing.T) {
	e, tok := agentEnv(t)
	r := waitGot(t, waitCall(e, tok, "", "ready=vaq-1", nil))
	if !r.ans.Done || len(r.ans.Tickets) != 1 || r.ans.Tickets[0].Key != "VAQ-1" || !r.ans.Tickets[0].Ready || r.elapsed > 2*time.Second {
		t.Fatalf("%s", r.body)
	}
	// Claimed, it isn't ready.
	if c := e.Client().API("POST", "/api/v1/tickets/VAQ-1/claim", tok, nil); c.Status != 200 {
		t.Fatalf("claim: %d %s", c.Status, c.Body)
	}
	if r = waitGot(t, waitCall(e, tok, "", "ready=VAQ-1&timeout=1", nil)); r.ans.Done || r.ans.Tickets[0].Ready {
		t.Fatalf("%s", r.body)
	}
}

func TestWaitRefusals(t *testing.T) {
	e, tok := agentEnv(t)
	q := askAs(t, e, tok, "claude", "Which way?")
	for query, want := range map[string]string{
		"":                                    "422 Say what to wait for: decision, ready or for_me.",
		"decision=01ARZ3NDEKTSV4RRFFQ69G5FAV": "404 No decision 01ARZ3NDEKTSV4RRFFQ69G5FAV.",
		"decision=nonsense":                   "404 No decision NONSENSE.",
		"ready=VAQ-99":                        "404 No ticket VAQ-99.",
		"ready=x":                             "404 That isn't a ticket key.",
		"decision=" + q.ID + "&timeout=51":    "422 Wait 1 to 50 seconds.",
		"for_me=1&since=-1":                   "422 Give an event sequence number.",
		"ready=VAQ-1&ready=VAQ-1":             "422 Wait on one ticket at most.",
	} {
		r := waitGot(t, waitCall(e, tok, "", query, nil))
		var f struct{ Error struct{ Message string } }
		_ = json.Unmarshal([]byte(r.body), &f)
		if g := strconv.Itoa(r.status) + " " + f.Error.Message; g != want {
			t.Errorf("%q: %s, want %s", query, g, want)
		}
	}
	many := strings.Repeat("decision="+q.ID+"&", 3)
	if r := waitGot(t, waitCall(e, tok, "", many+"timeout=1", nil)); r.status != 200 || len(r.ans.Decisions) != 1 {
		t.Fatalf("repeats: %s", r.body)
	}
}

// A withdrawal ends the wait even while another condition doesn't hold:
// not done, with no note to wait again.
func TestWaitWithdrawnEndsEarly(t *testing.T) {
	e, tok := agentEnv(t)
	if c := e.Client().API("POST", "/api/v1/tickets/VAQ-1/claim", tok, nil); c.Status != 200 {
		t.Fatalf("claim: %d %s", c.Status, c.Body)
	}
	q := askAs(t, e, tok, "claude", "Which way?")
	ch := waitCall(e, tok, "claude", "decision="+q.ID+"&ready=VAQ-1&timeout=20", nil)
	c := e.Client()
	c.Agent = "claude"
	if r := c.API("POST", "/api/v1/decisions/"+q.ID+"/withdraw", tok, nil); r.Status != 200 {
		t.Fatalf("withdraw: %d %s", r.Status, r.Body)
	}
	r := waitGot(t, ch)
	if r.ans.Done || r.ans.Decisions[0].State != "withdrawn" || r.ans.Note != "" || r.elapsed > 5*time.Second {
		t.Fatalf("%s", r.body)
	}
}

// Ruling Z-R4: a wait that ends not done leaves the session waiting on the
// decision, so repeats don't flicker it; a done one restores nothing; a
// for_me wait records the open decisions the caller asked.
// VAQ-233: a wait that ends not done leaves its decision mark, and a hook
// keeps it only while it names a decision still open. Once the owner
// answers, or for a wait on a ticket alone, the agent's Stop shows: Now
// reads "terminal".
func TestStaleDecisionMarkYieldsToHooks(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", map[string]any{"harness_pid": 555})
	hdr := http.Header{"Vaquero-Session": {s.Session.ID}}
	stop := `{"session_id":"abc","cwd":"/src","hook_event_name":"Stop"}`
	end := func() string {
		t.Helper()
		return nowRows(sidebar(t, e.Client().Get("/").Body))["claude"][2]
	}
	a := askAs(t, e, tok, "claude", "Which way?")
	if r := waitGot(t, waitCall(e, tok, "claude", "decision="+a.ID+"&timeout=1", hdr)); r.ans.Done {
		t.Fatalf("%s", r.body)
	}
	// While the decision is open, a Stop leaves the session on it.
	if h := hook(t, e, tok, "555", stop); !h.Matched {
		t.Fatalf("stop: %+v", h)
	}
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "decision" || !slices.Equal(ss.WaitingOn, []string{a.ID}) {
		t.Fatalf("open: %+v", ss)
	}
	contains(t, end(), ">you</span>")
	// Answered: the mark is stale and the Stop takes over.
	if r := e.Client().API("POST", "/api/v1/decisions/"+a.ID+"/answer", tok, map[string]any{"option": "Left"}); r.Status != 200 {
		t.Fatalf("answer: %d %s", r.Status, r.Body)
	}
	hook(t, e, tok, "555", stop)
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "input" || len(ss.WaitingOn) != 0 {
		t.Fatalf("answered: %+v", ss)
	}
	contains(t, end(), ">terminal</span>")
	// A wait on a ticket alone names no decision: never kept. (VAQ-2 is
	// the owner's, so not ready.)
	p, err := e.Deps.R.GetProjectByKey(bg, "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "Mine", AssigneeID: e.Deps.Actor.ID}); err != nil {
		t.Fatal(err)
	}
	if r := waitGot(t, waitCall(e, tok, "claude", "ready=VAQ-2&timeout=1", hdr)); r.ans.Done {
		t.Fatalf("%s", r.body)
	}
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "decision" {
		t.Fatalf("ready wait: %+v", ss)
	}
	hook(t, e, tok, "555", stop)
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "input" {
		t.Fatalf("after a ready wait: %+v", ss)
	}
	contains(t, end(), ">terminal</span>")
}

func TestWaitKeepsDecisionUntilDone(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "claude", nil)
	hdr := http.Header{"Vaquero-Session": {s.Session.ID}}
	a := askAs(t, e, tok, "claude", "Which way?")
	b := askAs(t, e, tok, "claude", "And then?")
	askAs(t, e, tok, "codex", "Theirs?")

	if r := waitGot(t, waitCall(e, tok, "claude", "decision="+a.ID+"&timeout=1", hdr)); r.ans.Done {
		t.Fatalf("%s", r.body)
	}
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "decision" || !slices.Equal(ss.WaitingOn, []string{a.ID}) {
		t.Fatalf("after a timeout: %+v", ss)
	}

	if r := waitGot(t, waitCall(e, tok, "claude", "for_me=1&timeout=1", hdr)); r.ans.Done {
		t.Fatalf("%s", r.body)
	}
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "decision" || !slices.Equal(ss.WaitingOn, []string{a.ID, b.ID}) {
		t.Fatalf("for_me: %+v", ss)
	}

	if r := e.Client().API("POST", "/api/v1/decisions/"+a.ID+"/answer", tok, map[string]any{"option": "Left"}); r.Status != 200 {
		t.Fatalf("answer: %d %s", r.Status, r.Body)
	}
	if r := waitGot(t, waitCall(e, tok, "claude", "decision="+a.ID, hdr)); !r.ans.Done {
		t.Fatalf("%s", r.body)
	}
	if ss := sessionNamed(t, e, tok, "claude"); ss.Waiting != "" || len(ss.WaitingOn) != 0 {
		t.Fatalf("after done: %+v", ss)
	}
}
