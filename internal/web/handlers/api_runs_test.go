package handlers_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// runsWorld is the agent world with a repo set on VAQ: branches run-m and
// run-n, each a commit past main.
func runsWorld(t *testing.T) (*webtest.Env, *webtest.Client, string, *gittest.R) {
	t.Helper()
	e, tok := agentEnv(t)
	repo := gittest.Repo(t)
	repo.WriteCommit("a.md", "a", "first")
	for _, b := range []string{"run-m", "run-n"} {
		repo.Branch(b)
		repo.WriteCommit(b+".md", b, "work on "+b)
		repo.Checkout("main")
	}
	path := repo.Dir
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, mustProject(t, e).ID, core.ProjectPatch{RepoPath: &path}); err != nil {
		t.Fatal(err)
	}
	return e, e.Client(), tok, repo
}

func TestAPIRuns(t *testing.T) {
	e, c, tok, _ := runsWorld(t)
	c.Agent = "builder"
	c.API("GET", "/api/v1/projects/VAQ/runs", tok, nil) // makes the agent
	seq := seqNow(t, e)

	r := c.API("POST", "/api/v1/projects/vaq/runs", tok, map[string]any{"name": "Run-M", "tickets": []string{"VAQ-1"}})
	var run api.Run
	decode(t, r.Body, &run)
	if r.Status != 201 || run.Name != "run-m" || run.Project != "VAQ" || run.Branch != "run-m" || run.State != "working" ||
		len(run.Tickets) != 1 || run.Tickets[0].Key != "VAQ-1" || run.Tickets[0].Status != "In progress" || run.CreatedBy != "builder" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	oneEvent(t, e, seq, "run.created", "builder")

	// Any case in the path resolves.
	var got api.Run
	r = c.API("GET", "/api/v1/projects/VAQ/runs/Run-M", tok, nil)
	decode(t, r.Body, &got)
	if r.Status != 200 || got.Name != "run-m" || got.Note != "" || got.GitProblem != "" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var list api.Runs
	r = c.API("GET", "/api/v1/projects/VAQ/runs", tok, nil)
	decode(t, r.Body, &list)
	if r.Status != 200 || len(list.Runs) != 1 || list.Runs[0].Name != "run-m" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// Add and remove; a patch that changes nothing writes nothing.
	ticket(t, e, mustProject(t, e), core.TicketInput{Title: "Second"})
	seq = seqNow(t, e)
	r = c.API("PATCH", "/api/v1/projects/VAQ/runs/RUN-M", tok, map[string]any{"add": []string{"VAQ-2"}, "branch": "run-n"})
	decode(t, r.Body, &got)
	if r.Status != 200 || len(got.Tickets) != 2 || got.Branch != "run-n" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	seq = oneEvent(t, e, seq, "run.updated", "builder")
	r = c.API("PATCH", "/api/v1/projects/VAQ/runs/run-m", tok, map[string]any{"remove": []string{"VAQ-1"}})
	decode(t, r.Body, &got)
	if r.Status != 200 || len(got.Tickets) != 1 || got.Tickets[0].Key != "VAQ-2" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	seq = oneEvent(t, e, seq, "run.updated", "builder")
	if r := c.API("PATCH", "/api/v1/projects/VAQ/runs/run-m", tok, map[string]any{"remove": []string{"VAQ-1"}}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	noEvent(t, e, seq)

	// Refusals: 422 each, a 404 for an unknown run, a 404 for an unknown
	// ticket in a body is a 422 naming the field.
	refused(t, c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "Bad Name"}), "name", "Use lower-case letters, digits and hyphens, at most 40.")
	refused(t, c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-m"}), "name", "There's already a run called run-m.")
	refused(t, c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-x", "branch": "run-n"}), "branch", "run-m already uses branch run-n.")
	refused(t, c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-x", "branch": "main"}), "branch", "A run needs its own branch, not main.")
	refused(t, c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-x", "branch": "refs/heads/main"}), "branch", "A run needs its own branch, not main.")
	refused(t, c.API("PATCH", "/api/v1/projects/VAQ/runs/run-m", tok, map[string]any{"branch": "main"}), "branch", "A run needs its own branch, not main.")
	refused(t, c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-x", "tickets": []string{"VAQ-2"}}), "tickets", "VAQ-2 is in run-m already.")
	refused(t, c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-x", "tickets": []string{"VAQ-99"}}), "tickets", "No ticket VAQ-99.")
	if r := c.API("GET", "/api/v1/projects/VAQ/runs/nope", tok, nil); r.Status != 404 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := c.API("PATCH", "/api/v1/projects/VAQ/runs/nope", tok, map[string]any{}); r.Status != 404 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := c.API("DELETE", "/api/v1/projects/VAQ/runs/nope", tok, nil); r.Status != 404 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-x", "nope": 1}); r.Status != 400 {
		t.Fatalf("unknown field: %d %s", r.Status, r.Body)
	}

	// Delete is refused while a merge approval is open, then works.
	r = c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": "run-m", "question": "Merge run-m?"})
	var dec api.Decision
	decode(t, r.Body, &dec)
	if r.Status != 201 || dec.Run != "run-m" || len(dec.Head) != 40 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	refused(t, c.API("DELETE", "/api/v1/projects/VAQ/runs/Run-M", tok, nil), "name", "Withdraw run-m's merge approval first.")
	if r := c.API("POST", "/api/v1/decisions/"+dec.ID+"/withdraw", tok, nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	seq = seqNow(t, e)
	if r := c.API("DELETE", "/api/v1/projects/VAQ/runs/Run-M", tok, nil); r.Status != 204 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	oneEvent(t, e, seq, "run.removed", "builder")
	if r := c.API("GET", "/api/v1/projects/VAQ/runs/run-m", tok, nil); r.Status != 404 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestAPIRunGitState(t *testing.T) {
	e, c, tok, repo := runsWorld(t)
	r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-m", "tickets": []string{"VAQ-1"}})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r = c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": "RUN-M", "question": "Merge run-m?"})
	var dec api.Decision
	decode(t, r.Body, &dec)
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := c.API("POST", "/api/v1/decisions/"+dec.ID+"/answer", tok, map[string]any{"option": "Approve", "move_on": true}); r.Status != 200 {
		t.Fatalf("answer: %d %s", r.Status, r.Body)
	}
	var run api.Run
	decode(t, c.API("GET", "/api/v1/projects/VAQ/runs/run-m", tok, nil).Body, &run)
	if run.State != "in_review" || run.Head != dec.Head || !strings.Contains(run.Note, "not in main yet") || len(run.Decisions) != 1 || run.Decisions[0] != dec.ID {
		t.Fatalf("%+v", run)
	}
	repo.Checkout("main")
	repo.Merge("run-m", "Merge run-m")
	decode(t, c.API("GET", "/api/v1/projects/VAQ/runs/run-m", tok, nil).Body, &run)
	if run.State != "merged" {
		t.Fatalf("%+v", run)
	}
	var list api.Runs
	decode(t, c.API("GET", "/api/v1/projects/VAQ/runs", tok, nil).Body, &list)
	if len(list.Runs) != 1 || list.Runs[0].State != "merged" {
		t.Fatalf("%+v", list)
	}

	// No repo: the answer says why, with the state the database shows.
	p := mustProject(t, e)
	empty := ""
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{RepoPath: &empty}); err != nil {
		t.Fatal(err)
	}
	decode(t, c.API("GET", "/api/v1/projects/VAQ/runs/run-m", tok, nil).Body, &run)
	if run.GitProblem != "Can't check the branch: no repository is set for this project." {
		t.Fatalf("%+v", run)
	}
}

func TestAPIDecisionRun(t *testing.T) {
	e, c, tok, repo := runsWorld(t)
	for _, n := range []string{"run-m", "run-n"} {
		if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": n}); r.Status != 201 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	// A merge approval pins the head; the question names no more than the run.
	r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": "Run-M", "question": "Merge run-m?"})
	var m api.Decision
	decode(t, r.Body, &m)
	if r.Status != 201 || m.Run != "run-m" || m.Head != repo.Rev("run-m") || m.Tag != "" || len(m.Runs) != 0 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var got api.Decision
	decode(t, c.API("GET", "/api/v1/decisions/"+m.ID, tok, nil).Body, &got)
	if got.Head != m.Head {
		t.Fatalf("%+v", got)
	}
	refused(t, c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "question": "Merge?"}), "run", "Name the run to merge.")

	// Merge both runs into main and follow them.
	if r := c.API("POST", "/api/v1/decisions/"+m.ID+"/answer", tok, map[string]any{"option": "Approve", "move_on": true}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	repo.Checkout("main")
	repo.Merge("run-m", "Merge run-m")
	if n, err := e.Deps.Core.FollowRuns(bg); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}

	// A release approval answers its tag and the runs it covers.
	r = c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "release", "tag": "v0.1.11", "runs": []string{"RUN-M"}, "question": "Release v0.1.11?"})
	var rel api.Decision
	decode(t, r.Body, &rel)
	if r.Status != 201 || rel.Tag != "v0.1.11" || len(rel.Runs) != 1 || rel.Runs[0] != "run-m" || rel.Head != "" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	decode(t, c.API("GET", "/api/v1/decisions?kind=approval", tok, nil).Body, new([]api.Decision))
	var all []api.Decision
	decode(t, c.API("GET", "/api/v1/decisions?kind=approval", tok, nil).Body, &all)
	var seen bool
	for _, d := range all {
		if d.ID == rel.ID {
			seen = len(d.Runs) == 1 && d.Tag == "v0.1.11"
		}
	}
	if !seen {
		t.Fatalf("list: %+v", all)
	}
	refused(t, c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "release", "tag": "v0.1.12", "runs": []string{"run-n"}, "question": "Release?"}), "runs", "run-n isn't merged.")
	refused(t, c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "release", "runs": []string{"run-m"}, "question": "Release?"}), "tag", "Give the version tag, such as v0.1.11.")

	// Typed text that reads Approve is refused; only the option approves.
	r = c.API("POST", "/api/v1/decisions/"+rel.ID+"/answer", tok, map[string]any{"text": "approve"})
	if r.Status != 422 || !strings.Contains(r.Body, "Choose Approve.") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestAPITicketRun(t *testing.T) {
	e, c, tok, _ := runsWorld(t)
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-m", "tickets": []string{"VAQ-1"}}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	ticket(t, e, mustProject(t, e), core.TicketInput{Title: "Alone"})
	r := c.API("GET", "/api/v1/tickets/VAQ-1", tok, nil)
	var in map[string]any
	decode(t, r.Body, &in)
	if in["run"] != "run-m" {
		t.Fatalf("%s", r.Body)
	}
	r = c.API("GET", "/api/v1/tickets/VAQ-2", tok, nil)
	in = nil
	decode(t, r.Body, &in)
	if _, has := in["run"]; has {
		t.Fatalf("a ticket in no run answers run: %s", r.Body)
	}
	var list []map[string]any
	decode(t, c.API("GET", "/api/v1/projects/VAQ/tickets", tok, nil).Body, &list)
	runs := map[string]any{}
	for _, tk := range list {
		runs[tk["key"].(string)] = tk["run"]
	}
	if runs["VAQ-1"] != "run-m" || runs["VAQ-2"] != nil {
		t.Fatalf("%v", runs)
	}
	// The run's tickets report the models their events carry.
	ctx := core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP, Model: "claude-sonnet-5-5"})
	if _, err := e.Deps.Core.AddComment(ctx, e.Deps.Actor.ID, mustTicketID(t, e, 1), "Working."); err != nil {
		t.Fatal(err)
	}
	var run api.Run
	decode(t, c.API("GET", "/api/v1/projects/VAQ/runs/run-m", tok, nil).Body, &run)
	if len(run.Tickets) != 1 || len(run.Tickets[0].Models) != 1 || run.Tickets[0].Models[0] != "claude-sonnet-5-5" {
		t.Fatalf("%+v", run)
	}
}

// VAQ-290: GET /api/v1/decisions?project=&run= lists only the decisions
// naming that run, by name in any case; a run needs its project.
func TestAPIDecisionsByRun(t *testing.T) {
	e, c, tok, _ := runsWorld(t)
	ticket(t, e, mustProject(t, e), core.TicketInput{Title: "Second"})
	for _, run := range []struct{ name, ticket string }{{"run-m", "VAQ-1"}, {"run-n", "VAQ-2"}} {
		if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": run.name, "tickets": []string{run.ticket}}); r.Status != 201 {
			t.Fatalf("%s: %d %s", run.name, r.Status, r.Body)
		}
		if r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": run.name, "question": "Merge " + run.name + "?"}); r.Status != 201 {
			t.Fatalf("%s: %d %s", run.name, r.Status, r.Body)
		}
	}
	ids := func(query string) []api.Decision {
		t.Helper()
		r := c.API("GET", "/api/v1/decisions?"+query, tok, nil)
		var out []api.Decision
		decode(t, r.Body, &out)
		if r.Status != 200 {
			t.Fatalf("%s: %d %s", query, r.Status, r.Body)
		}
		return out
	}
	if got := ids("project=VAQ&run=RUN-M"); len(got) != 1 || got[0].Run != "run-m" {
		t.Fatalf("run-m: %+v", got)
	}
	if got := ids("project=VAQ&kind=approval"); len(got) != 2 {
		t.Fatalf("without run: %d", len(got))
	}
	for _, q := range []string{"run=run-m", "project=VAQ&run=nope"} {
		if r := c.API("GET", "/api/v1/decisions?"+q, tok, nil); r.Status != 422 {
			t.Fatalf("%s: %d %s", q, r.Status, r.Body)
		}
	}
}
