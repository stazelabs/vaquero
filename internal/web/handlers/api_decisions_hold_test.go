package handlers_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// mergeRun gives VAQ a repo with a branch run-m and an empty run on it, so
// a merge approval can pin its head (VAQ-137).
func mergeRun(t *testing.T, e *webtest.Env) {
	t.Helper()
	repo := gittest.Repo(t)
	repo.WriteCommit("a.md", "a", "first")
	repo.Branch("run-m")
	repo.WriteCommit("m.md", "m", "work")
	repo.Checkout("main")
	path := repo.Dir
	p := mustProject(t, e)
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{RepoPath: &path}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.CreateRun(bg, e.Deps.Actor.ID, p.ID, core.RunInput{Name: "run-m"}); err != nil {
		t.Fatal(err)
	}
}

// holdWorld is a workflow-on project with a backlog ticket VAQ-1.
func holdWorld(t *testing.T) (*webtest.Env, string) {
	t.Helper()
	e, tok := agentEnv(t)
	on := true
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, mustProject(t, e).ID, core.ProjectPatch{Workflow: &on}); err != nil {
		t.Fatal(err)
	}
	// VAQ-1 starts in Todo; a question moves tickets out of Backlog.
	if r := e.Client().API("POST", "/api/v1/tickets/VAQ-1/move", tok, map[string]any{"status": "Backlog"}); r.Status != 200 {
		t.Fatalf("backlog: %d %s", r.Status, r.Body)
	}
	return e, tok
}

func askQuestion(t *testing.T, c *webtest.Client, tok string) api.Decision {
	t.Helper()
	r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "tickets": []string{"VAQ-1"}, "kind": "question", "question": "Which way?",
		"options": []map[string]string{{"label": "Left"}, {"label": "Right"}}})
	var q api.Decision
	decode(t, r.Body, &q)
	if r.Status != 201 || q.Step == nil || !q.Step.Applies || q.Step.Label != "move to Todo" {
		t.Fatalf("ask: %d %s", r.Status, r.Body)
	}
	return q
}

func ticketStatus(t *testing.T, c *webtest.Client, tok string) string {
	t.Helper()
	var tk struct{ Status string }
	decode(t, c.API("GET", "/api/v1/tickets/VAQ-1", tok, nil).Body, &tk)
	return tk.Status
}

func TestAPIAnswerMovesOnOrHolds(t *testing.T) {
	e, tok := holdWorld(t)
	c := e.Client()
	before := ticketStatus(t, c, tok)

	// move_on true moves the ticket.
	q := askQuestion(t, c, tok)
	r := c.API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, map[string]any{"option": "Left", "move_on": true})
	var got api.Decision
	decode(t, r.Body, &got)
	if r.Status != 200 || got.Held || ticketStatus(t, c, tok) != "Todo" {
		t.Fatalf("move on: %d %s (status %s)", r.Status, r.Body, ticketStatus(t, c, tok))
	}

	// move_on false and absent both hold (ruling 1); the ticket stays.
	for name, body := range map[string]map[string]any{
		"false":  {"option": "Left", "move_on": false},
		"absent": {"option": "Left"},
	} {
		t.Run(name, func(t *testing.T) {
			e, tok := holdWorld(t)
			c := e.Client()
			q := askQuestion(t, c, tok)
			r := c.API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, body)
			var h api.Decision
			decode(t, r.Body, &h)
			if r.Status != 200 || !h.Held || ticketStatus(t, c, tok) != before {
				t.Fatalf("hold: %d %s", r.Status, r.Body)
			}
			var held []api.Decision
			decode(t, c.API("GET", "/api/v1/decisions?state=held", tok, nil).Body, &held)
			if len(held) != 1 || held[0].ID != q.ID || !held[0].Held {
				t.Fatalf("state=held: %+v", held)
			}
			// Go resumes it: the ticket moves, it is no longer held.
			r = c.API("POST", "/api/v1/decisions/"+q.ID+"/go", tok, map[string]any{})
			h = api.Decision{}
			decode(t, r.Body, &h)
			if r.Status != 200 || h.Held || ticketStatus(t, c, tok) != "Todo" {
				t.Fatalf("go: %d %s", r.Status, r.Body)
			}
			r = c.API("POST", "/api/v1/decisions/"+q.ID+"/go", tok, map[string]any{})
			if r.Status != 422 || !strings.Contains(r.Body, "That isn't on hold.") {
				t.Fatalf("go again: %d %s", r.Status, r.Body)
			}
		})
	}

	// state=pending is still refused.
	if r := c.API("GET", "/api/v1/decisions?state=pending", tok, nil); r.Status != 422 {
		t.Fatalf("pending: %d", r.Status)
	}
}

func TestAPIAnswerWhereNoStepApplies(t *testing.T) {
	e, tok := holdWorld(t)
	c := e.Client()
	// A question naming no ticket has no step: absent answers plainly,
	// false is refused with core's message.
	ask := func() api.Decision {
		r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "question", "question": "Which?",
			"options": []map[string]string{{"label": "A"}, {"label": "B"}}})
		var q api.Decision
		decode(t, r.Body, &q)
		if q.Step == nil || q.Step.Applies {
			t.Fatalf("step: %s", r.Body)
		}
		return q
	}
	q := ask()
	r := c.API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, map[string]any{"option": "A", "move_on": false})
	if r.Status != 422 || !strings.Contains(r.Body, "Only an answer that moves something on can be held.") {
		t.Fatalf("hold: %d %s", r.Status, r.Body)
	}
	r = c.API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, map[string]any{"option": "A"})
	var got api.Decision
	decode(t, r.Body, &got)
	if r.Status != 200 || got.State != "answered" || got.Held {
		t.Fatalf("plain: %d %s", r.Status, r.Body)
	}
}

func TestAPIPlanApprovalAbsentMoveOnHolds(t *testing.T) {
	e, tok := holdWorld(t)
	c := e.Client()
	mergeRun(t, e)
	r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "run": "run-m", "kind": "approval", "subject": "merge", "question": "Merge it?"})
	var q api.Decision
	decode(t, r.Body, &q)
	if q.Step == nil || !q.Step.Applies || q.Step.Label != "merge" {
		t.Fatalf("ask: %s", r.Body)
	}
	r = c.API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, map[string]any{"option": "Approve"})
	decode(t, r.Body, &q)
	if r.Status != 200 || !q.Held {
		t.Fatalf("absent: %d %s", r.Status, r.Body)
	}
}

func TestMCPAnswerHoldsAndGoRelays(t *testing.T) {
	e, tok := holdWorld(t)
	cs := mcpConnect(t, e, tok, "builder")
	mergeRun(t, e)
	res, text := mcpCall(t, cs, "ask_decision", map[string]any{"project": "VAQ", "run": "run-m", "kind": "approval", "subject": "merge", "question": "Merge it?"})
	if res.IsError {
		t.Fatal(text)
	}
	var q api.Decision
	decode(t, text, &q)
	res, text = mcpCall(t, cs, "answer_decision", map[string]any{"id": q.ID, "option": "Approve", "words": "Yes, merge."})
	if res.IsError || !strings.Contains(text, `"held": true`) {
		t.Fatalf("answer: %s", text)
	}
	res, text = mcpCall(t, cs, "go_decision", map[string]any{"id": q.ID})
	if !res.IsError || !strings.Contains(text, "Quote the owner's answer when relaying it.") {
		t.Fatalf("go without words: %s", text)
	}
	res, text = mcpCall(t, cs, "go_decision", map[string]any{"id": q.ID, "words": "Go."})
	if res.IsError || strings.Contains(text, `"held": true`) {
		t.Fatalf("go: %s", text)
	}
}
