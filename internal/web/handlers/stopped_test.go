package handlers_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/handlers"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// stoppedWorld is a project an agent left mid-task: VAQ-1 in progress
// with an entry and a next line written over the API as the agent, two
// ready tickets, an open question, an assumption and an unmerged run on a
// branch two commits past main in the project's repository.
func stoppedWorld(t *testing.T) (*webtest.Env, *webtest.Client, string) {
	t.Helper()
	e := webtest.New(t)
	tok := e.Token(t)
	p := project(t, e)
	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	working := ticket(t, e, p, core.TicketInput{Title: "Import from CSV", StatusID: statusID(t, e, "In progress")})
	ticket(t, e, p, core.TicketInput{Title: "Export"})
	ticket(t, e, p, core.TicketInput{Title: "Docs"})
	c := e.Client()
	c.Agent = "claude"
	for _, in := range []map[string]any{
		{"body": "Parser done, dedupe not started."},
		{"body": "Dedupe the rows.", "next": true},
	} {
		if r := c.API("POST", "/api/v1/tickets/VAQ-1/work-log", tok, in); r.Status != 201 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	c.Agent = ""
	if _, err := e.Deps.Core.AskDecision(bg, agent.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Keep SQLite or move to Postgres?", Options: []core.Option{{Label: "SQLite"}, {Label: "Postgres"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AskDecision(bg, agent.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Assumed: UTF-8.", Basis: core.BasisAssumed}); err != nil {
		t.Fatal(err)
	}
	repo := gittest.Repo(t)
	repo.WriteCommit("a.md", "a\n", "first")
	repo.Branch("vaq-1")
	repo.WriteCommit("b.md", "b\n", "parser")
	repo.WriteCommit("b.md", "b2\n", "more parser")
	repo.Checkout("main")
	setRepo(t, e, repo.Dir)
	if _, err := e.Deps.Core.CreateRun(bg, e.Deps.Actor.ID, p.ID, core.RunInput{Name: "run-a", Branch: "vaq-1", TicketIDs: []string{working.ID}}); err != nil {
		t.Fatal(err)
	}
	return e, c, tok
}

// VAQ-346: GET /api/v1/projects/{key}/stopped answers where the project
// stopped, counting a run's commits past main from the repository; with no
// git batch free it leaves the counts out and says so.
func TestAPIStopped(t *testing.T) {
	e, c, tok := stoppedWorld(t)
	var st api.Stopped
	r := c.API("GET", "/api/v1/projects/vaq/stopped", tok, nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	decode(t, r.Body, &st)
	if st.Project != "VAQ" || st.Idle || st.LastEvent == "" {
		t.Fatalf("%+v", st)
	}
	e.SetClock(webtest.Start.Add(3 * 24 * time.Hour))
	decode(t, c.API("GET", "/api/v1/projects/VAQ/stopped", tok, nil).Body, &st)
	if !st.Idle || st.At == "" {
		t.Fatalf("idle %+v", st)
	}
	if len(st.InProgress) != 1 {
		t.Fatalf("%+v", st.InProgress)
	}
	k := st.InProgress[0]
	if k.Key != "VAQ-1" || k.Last == nil || k.Last.Text != "Parser done, dedupe not started." || k.Last.By != "claude" ||
		k.NextLine == nil || k.NextLine.Text != "Dedupe the rows." {
		t.Fatalf("in progress %+v %+v %+v", k, k.Last, k.NextLine)
	}
	if len(st.Next) != 2 || st.Next[0].Key != "VAQ-2" || st.Next[1].Key != "VAQ-3" {
		t.Fatalf("next %+v", st.Next)
	}
	if st.Questions != 1 || st.Assumed != 1 || len(st.FirstQuestions) != 1 || st.FirstQuestions[0].Question != "Keep SQLite or move to Postgres?" {
		t.Fatalf("questions %+v", st)
	}
	if len(st.Runs) != 1 || st.Runs[0].Name != "run-a" || st.Runs[0].Branch != "vaq-1" || st.Runs[0].CommitsPastMain == nil ||
		*st.Runs[0].CommitsPastMain != 2 || st.Runs[0].CountedAt == "" || st.GitNote != "" {
		t.Fatalf("runs %+v, note %q", st.Runs, st.GitNote)
	}

	e.Deps.GitGate = handlers.NewGitGate(0)
	e.Rebuild()
	r = c.API("GET", "/api/v1/projects/VAQ/stopped", tok, nil)
	st = api.Stopped{}
	decode(t, r.Body, &st)
	if r.Status != 200 || st.Runs[0].CommitsPastMain != nil || !strings.Contains(st.GitNote, "The repository is busy") {
		t.Fatalf("busy: %d %s", r.Status, r.Body)
	}

	if r := c.API("GET", "/api/v1/projects/NOPE/stopped", tok, nil); r.Status != 404 {
		t.Fatalf("unknown project: %d %s", r.Status, r.Body)
	}
}

// Focus shows where the project stopped only once it is idle: no event
// for three days.
func TestFocusShowsStoppedWhenIdle(t *testing.T) {
	e, c, _ := stoppedWorld(t)
	if body := c.Get("/p/VAQ").Body; strings.Contains(body, "data-stopped") {
		t.Fatal("shown while active")
	}
	e.SetClock(webtest.Start.Add(3*24*time.Hour - time.Second))
	if body := c.Get("/p/VAQ").Body; strings.Contains(body, "data-stopped") {
		t.Fatal("shown before three days")
	}
	e.SetClock(webtest.Start.Add(3 * 24 * time.Hour))
	body := c.Get("/p/VAQ").Body
	for _, want := range []string{
		"data-stopped", "Stopped Nov 18, 2026, mid-task.",
		"Parser done, dedupe not started.", "Next: “Dedupe the rows.”",
		`href="/t/VAQ-2"`, "1 question:", "Keep SQLite or move to Postgres?",
		"1 still unconfirmed", `href="/p/VAQ/trail?kind=assumed"`,
		"run-a, branch vaq-1, 2 commits past main",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("Focus lacks %q", want)
		}
	}
}

// The ticket page's Work log and the run page mark a next line, and the
// line above the comments says Next.
func TestNextLineMarked(t *testing.T) {
	_, c, _ := stoppedWorld(t)
	page := c.Get("/t/VAQ-1").Body
	if strings.Count(page, "data-next-line") != 1 || !strings.Contains(page, "Next: Dedupe the rows.") {
		t.Errorf("ticket page lacks the next line's mark")
	}
	if run := c.Get("/p/VAQ/runs/run-a").Body; strings.Count(run, "data-next-line") != 1 {
		t.Errorf("run page lacks the next line's mark")
	}
}
