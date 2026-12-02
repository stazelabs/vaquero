package handlers_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/handlers"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

const twoCriteria = "Export the project.\n\n## Acceptance criteria\n\n- Exports include attachments\n- Imports keep ids\n"

// criteriaOfAPI is GET /api/v1/tickets/{key}/criteria, decoded.
func criteriaOfAPI(t *testing.T, c *webtest.Client, tok, key string) []api.Criterion {
	t.Helper()
	r := c.API("GET", "/api/v1/tickets/"+key+"/criteria", tok, nil)
	if r.Status != 200 {
		t.Fatalf("criteria of %s: %d %s", key, r.Status, r.Body)
	}
	var out []api.Criterion
	decode(t, r.Body, &out)
	return out
}

func mark(t *testing.T, c *webtest.Client, tok, key, n string, body any) *webtest.Response {
	t.Helper()
	return c.API("POST", "/api/v1/tickets/"+key+"/criteria/"+n, tok, body)
}

func TestCriteriaAPI(t *testing.T) {
	e, c, tok := apiWorld(t)
	p := mustProject(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})

	got := criteriaOfAPI(t, c, tok, "vaq-4")
	if len(got) != 2 || got[0].Key != "AC-1" || got[0].Number != 1 || got[0].Text != "Exports include attachments" || got[0].State != "open" ||
		got[0].Form != "line" || got[0].Evidence == nil || len(got[0].Evidence) != 0 || got[1].Key != "AC-2" || got[0].UpdatedBy == "" {
		t.Fatalf("%+v", got)
	}
	var tk api.Ticket
	decode(t, c.API("GET", "/api/v1/tickets/VAQ-4", tok, nil).Body, &tk)
	if tk.Criteria == nil || *tk.Criteria != (api.CriteriaCount{Done: 0, Total: 2}) || !strings.Contains(tk.Body, "- AC-1: Exports include attachments") {
		t.Fatalf("ticket: %+v %q", tk.Criteria, tk.Body)
	}
	if r := c.API("GET", "/api/v1/tickets/VAQ-1", tok, nil); strings.Contains(r.Body, `"criteria"`) {
		t.Fatalf("a ticket with none shows criteria: %s", r.Body)
	}

	// Refusals, word for word.
	if r := mark(t, c, tok, "VAQ-4", "ac-1", map[string]any{"state": "met"}); r.Status != 422 || !strings.Contains(r.Body, "Add evidence: a test, a commit, a review or a note.") {
		t.Fatalf("no evidence: %d %s", r.Status, r.Body)
	}
	builder := e.Client()
	builder.Agent = "builder"
	r := mark(t, builder, tok, "VAQ-4", "AC-1", map[string]any{"state": "met", "evidence": []map[string]string{{"kind": "note", "target": "Checked by hand."}}})
	var cr api.Criterion
	decode(t, r.Body, &cr)
	if r.Status != 200 || cr.State != "met" || len(cr.Evidence) != 1 || cr.Evidence[0].Kind != "note" || !cr.Evidence[0].Checked ||
		cr.Evidence[0].By != "builder" || cr.Evidence[0].Check != "" || cr.UpdatedBy != "builder" {
		t.Fatalf("met: %d %s", r.Status, r.Body)
	}
	// A note alone is evidence for met, stored once.
	r = mark(t, c, tok, "VAQ-4", "AC-2", map[string]any{"state": "met", "note": "Seen it work."})
	decode(t, r.Body, &cr)
	if r.Status != 200 || cr.State != "met" || len(cr.Evidence) != 1 || cr.Evidence[0].Kind != "note" || cr.Evidence[0].Target != "Seen it work." {
		t.Fatalf("note alone: %d %s", r.Status, r.Body)
	}
	if r := mark(t, c, tok, "VAQ-4", "AC-2", map[string]any{"state": "open"}); r.Status != 200 {
		t.Fatalf("reopen: %d %s", r.Status, r.Body)
	}
	reviewer := e.Client()
	reviewer.Agent = "reviewer"
	if r := mark(t, reviewer, tok, "VAQ-4", "1", map[string]any{"state": "open"}); r.Status != 422 || !strings.Contains(r.Body, "Only the owner or the agent that marked it reopens a criterion.") {
		t.Fatalf("reopen by another: %d %s", r.Status, r.Body)
	}
	if r := mark(t, builder, tok, "VAQ-4", "AC-2", map[string]any{"state": "waived", "note": "Not needed."}); r.Status != 422 || !strings.Contains(r.Body, "Only the owner waives a criterion.") {
		t.Fatalf("agent waives: %d %s", r.Status, r.Body)
	}
	r = mark(t, c, tok, "VAQ-4", "AC-2", map[string]any{"state": "waived", "note": "Not needed."})
	decode(t, r.Body, &cr)
	if r.Status != 200 || cr.State != "waived" || len(cr.Evidence) != 2 || cr.Evidence[1].Target != "Not needed." {
		t.Fatalf("owner waives: %d %s", r.Status, r.Body)
	}
	if r := mark(t, c, tok, "VAQ-4", "AC-1", map[string]any{"state": "met", "nope": 1}); r.Status != 400 {
		t.Fatalf("unknown field: %d %s", r.Status, r.Body)
	}
	decode(t, c.API("GET", "/api/v1/tickets/VAQ-4", tok, nil).Body, &tk)
	if *tk.Criteria != (api.CriteriaCount{Done: 2, Total: 2}) {
		t.Fatalf("counts: %+v", tk.Criteria)
	}

	// No such criterion: 404 naming it.
	for n, want := range map[string]string{"9": "No criterion AC-9 on VAQ-4.", "AC-0": "No criterion AC-0 on VAQ-4.", "x": "No criterion x on VAQ-4."} {
		if r := mark(t, c, tok, "VAQ-4", n, map[string]any{"state": "open"}); r.Status != 404 || !strings.Contains(r.Body, want) {
			t.Errorf("%s: %d %s", n, r.Status, r.Body)
		}
	}
	if r := c.API("GET", "/api/v1/tickets/VAQ-99/criteria", tok, nil); r.Status != 404 {
		t.Fatalf("no ticket: %d", r.Status)
	}

	// A removed criterion is gone from the list and refused.
	body := "## Acceptance criteria\n\n- AC-1: Exports include attachments\n"
	if r := c.API("PATCH", "/api/v1/tickets/VAQ-4", tok, map[string]any{"body": body}); r.Status != 200 {
		t.Fatalf("patch: %d %s", r.Status, r.Body)
	}
	if got := criteriaOfAPI(t, c, tok, "VAQ-4"); len(got) != 1 || got[0].Key != "AC-1" {
		t.Fatalf("after removal: %+v", got)
	}
	if r := mark(t, c, tok, "VAQ-4", "AC-2", map[string]any{"state": "open"}); r.Status != 404 || !strings.Contains(r.Body, "No criterion AC-2 on VAQ-4.") {
		t.Fatalf("removed: %d %s", r.Status, r.Body)
	}

	// The list carries the counts too.
	var list []api.TicketSummary
	decode(t, c.API("GET", "/api/v1/projects/VAQ/tickets", tok, nil).Body, &list)
	for _, s := range list {
		if (s.Key == "VAQ-4") != (s.Criteria != nil) {
			t.Errorf("%s: %+v", s.Key, s.Criteria)
		}
	}
}

// evidenceOf is criterion i's evidence by target.
func evidenceOf(t *testing.T, cs []api.Criterion, i int) map[string]api.EvidenceItem {
	t.Helper()
	out := map[string]api.EvidenceItem{}
	for _, ev := range cs[i].Evidence {
		out[ev.Target] = ev
	}
	return out
}

// Review Focus 4: evidence on a branch is unchecked and still counts; once
// main has it, it is checked with no new save.
func TestEvidenceChecks(t *testing.T) {
	e, c, tok := apiWorld(t)
	p := mustProject(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})

	// No repository: unchecked, and still met.
	if r := mark(t, c, tok, "VAQ-4", "AC-2", map[string]any{"state": "met", "evidence": []map[string]string{{"kind": "test", "target": "pkg/a_test.go:TestA"}}}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if ev := evidenceOf(t, criteriaOfAPI(t, c, tok, "VAQ-4"), 1)["pkg/a_test.go:TestA"]; ev.Checked || ev.Check != "No repository set." {
		t.Fatalf("no repo: %+v", ev)
	}
	// Without a repository no git runs, so no git slot is taken.
	e.Deps.GitGate = handlers.NewGitGate(0)
	e.Rebuild()
	if ev := evidenceOf(t, criteriaOfAPI(t, c, tok, "VAQ-4"), 1)["pkg/a_test.go:TestA"]; ev.Checked || ev.Check != "No repository set." {
		t.Fatalf("no repo, gate full: %+v", ev)
	}
	e.Deps.GitGate = handlers.NewGitGate(handlers.MaxGitBatches)
	e.Rebuild()

	repo := gittest.Repo(t)
	repo.WriteCommit("pkg/a_test.go", "package pkg\n\nfunc TestA(t *testing.T) {}\n", "first")
	setRepo(t, e, repo.Dir)
	repo.Branch("feature")
	commit := repo.WriteCommit("pkg/b_test.go", "package pkg\n\nfunc TestB(t *testing.T) {}\n", "second")
	repo.Checkout("main")

	q, err := e.Deps.Core.AskDecision(bg, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Ship it?",
		Options: []core.Option{{Label: "Approve"}, {Label: "Not yet"}}})
	if err != nil {
		t.Fatal(err)
	}
	r := mark(t, c, tok, "VAQ-4", "AC-1", map[string]any{"state": "met", "evidence": []map[string]string{
		{"kind": "test", "target": "pkg/a_test.go:TestA"}, {"kind": "test", "target": "pkg/b_test.go:TestB"},
		{"kind": "test", "target": "pkg/a_test.go:TestMissing"}, {"kind": "test", "target": "pkg/a_test.go:Test"},
		{"kind": "commit", "target": commit[:10]}, {"kind": "review", "target": q.ID}, {"kind": "note", "target": "By hand."},
	}})
	var cr api.Criterion
	decode(t, r.Body, &cr)
	if r.Status != 200 || len(cr.Evidence) != 7 || !cr.Evidence[0].Checked {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	want := func(when string, checked map[string]string) {
		t.Helper()
		cs := criteriaOfAPI(t, c, tok, "VAQ-4")
		ev := evidenceOf(t, cs, 0)
		for target, check := range checked {
			got, ok := ev[target]
			if !ok {
				t.Fatalf("%s: no evidence %s in %+v", when, target, ev)
			}
			if got.Checked != (check == "") || got.Check != check {
				t.Errorf("%s: %s is %v %q, want %q", when, target, got.Checked, got.Check, check)
			}
		}
		if cs[0].State != "met" {
			t.Errorf("%s: %s", when, cs[0].State)
		}
	}
	want("before the merge", map[string]string{
		"pkg/a_test.go:TestA": "", "pkg/b_test.go:TestB": "Not on main yet.", "pkg/a_test.go:TestMissing": "Not on main yet.",
		"pkg/a_test.go:Test": "Not on main yet.", commit[:10]: "Not on main yet.", q.ID: "Not approved yet.", "By hand.": "",
	})
	var tk api.Ticket
	decode(t, c.API("GET", "/api/v1/tickets/VAQ-4", tok, nil).Body, &tk)
	if *tk.Criteria != (api.CriteriaCount{Done: 2, Total: 2}) {
		t.Fatalf("unchecked evidence doesn't count: %+v", tk.Criteria)
	}
	version := tk.Version

	repo.Merge("feature", "merge feature")
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, q.ID, core.Answer{Option: core.ApproveLabel}); err != nil {
		t.Fatal(err)
	}
	want("after the merge", map[string]string{
		"pkg/a_test.go:TestA": "", "pkg/b_test.go:TestB": "", "pkg/a_test.go:TestMissing": "Not on main yet.",
		commit[:10]: "", q.ID: "",
	})
	decode(t, c.API("GET", "/api/v1/tickets/VAQ-4", tok, nil).Body, &tk)
	if tk.Version != version {
		t.Fatalf("a check saved the ticket: %d, was %d", tk.Version, version)
	}

	// The git batch limit: busy is a 503, as the commits route's; the
	// write's own answer still goes through, its git evidence unchecked.
	e.Deps.GitGate = handlers.NewGitGate(0)
	e.Rebuild()
	if r := c.API("GET", "/api/v1/tickets/VAQ-4/criteria", tok, nil); r.Status != 503 || r.Header.Get("Retry-After") != "2" {
		t.Fatalf("busy: %d %s", r.Status, r.Body)
	}
	r = mark(t, c, tok, "VAQ-4", "AC-1", map[string]any{"state": "met", "note": "Again."})
	decode(t, r.Body, &cr)
	if r.Status != 200 {
		t.Fatalf("busy write: %d %s", r.Status, r.Body)
	}
	for _, ev := range cr.Evidence {
		if ev.Kind == "test" && (ev.Checked || ev.Check != "The repository is busy. Read the criteria again in a moment.") {
			t.Fatalf("busy write: %+v", ev)
		}
	}
}

// An answer that wasn't Approve leaves a review unchecked.
func TestReviewEvidenceNeedsApprove(t *testing.T) {
	e, c, tok := apiWorld(t)
	p := mustProject(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
	q, err := e.Deps.Core.AskDecision(bg, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Ship it?",
		Options: []core.Option{{Label: "Approve"}, {Label: "Not yet"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, q.ID, core.Answer{Option: "Not yet"}); err != nil {
		t.Fatal(err)
	}
	if r := mark(t, c, tok, "VAQ-4", "AC-1", map[string]any{"state": "met", "evidence": []map[string]string{{"kind": "review", "target": strings.ToLower(q.ID)}}}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if ev := evidenceOf(t, criteriaOfAPI(t, c, tok, "VAQ-4"), 0)[q.ID]; ev.Checked || ev.Check != "Not approved yet." {
		t.Fatalf("%+v", ev)
	}
}

// VAQ-337: after the ticket moves to another project its review evidence
// says the decision stayed behind, and the criterion stays met.
func TestReviewEvidenceAfterMove(t *testing.T) {
	e, c, tok := apiWorld(t)
	p := mustProject(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
	q, err := e.Deps.Core.AskDecision(bg, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Ship it?",
		Options: []core.Option{{Label: "Approve"}, {Label: "Not yet"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, q.ID, core.Answer{Option: "Approve"}); err != nil {
		t.Fatal(err)
	}
	if r := mark(t, c, tok, "VAQ-4", "AC-1", map[string]any{"state": "met", "evidence": []map[string]string{{"kind": "review", "target": q.ID}}}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if ev := evidenceOf(t, criteriaOfAPI(t, c, tok, "VAQ-4"), 0)[q.ID]; !ev.Checked || ev.Check != "" {
		t.Fatalf("before the move: %+v", ev)
	}
	o, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OPS", Name: "Ops"})
	if err != nil {
		t.Fatal(err)
	}
	cur, err := e.Deps.R.GetTicket(bg, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := e.Deps.Core.MoveTicketToProject(bg, e.Deps.Actor.ID, tk.ID, o.ID, cur.Version)
	if err != nil {
		t.Fatal(err)
	}
	cs := criteriaOfAPI(t, c, tok, "OPS-"+strconv.FormatInt(moved.Number, 10))
	if ev := evidenceOf(t, cs, 0)[q.ID]; ev.Checked || ev.Check != "Its decision is in another project." {
		t.Fatalf("after the move: %+v", ev)
	}
	if cs[0].State != "met" {
		t.Fatalf("state %q, want met", cs[0].State)
	}
}

func TestMoveWarnsOnOpenCriteria(t *testing.T) {
	e, c, tok := apiWorld(t)
	p := mustProject(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
	ticket(t, e, p, core.TicketInput{Title: "One", Body: "## Acceptance criteria\n\n- Only this\n"})
	warning := func(r *webtest.Response) string {
		t.Helper()
		if r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		var v struct{ Warning string }
		decode(t, r.Body, &v)
		return v.Warning
	}
	move := func(key, status, view string) string {
		path := "/api/v1/tickets/" + key + "/move"
		if view != "" {
			path += "?view=" + view
		}
		return warning(c.API("POST", path, tok, map[string]string{"status": status}))
	}
	if w := move("VAQ-4", "In review", ""); w != "2 of 2 acceptance criteria aren't met." {
		t.Fatalf("in review: %q", w)
	}
	if w := move("VAQ-5", "Done", "summary"); w != "1 of 1 acceptance criterion isn't met." {
		t.Fatalf("done, summary: %q", w)
	}
	if w := move("VAQ-4", "Todo", ""); w != "" {
		t.Fatalf("todo: %q", w)
	}
	if w := move("VAQ-1", "Done", ""); w != "" {
		t.Fatalf("no criteria: %q", w)
	}
	mark(t, c, tok, "VAQ-4", "AC-1", map[string]any{"state": "met", "evidence": []map[string]string{{"kind": "note", "target": "ok"}}})
	if w := move("VAQ-4", "Done", ""); w != "1 of 2 acceptance criteria isn't met." {
		t.Fatalf("one open: %q", w)
	}
	mark(t, c, tok, "VAQ-4", "AC-2", map[string]any{"state": "waived", "note": "Later."})
	if w := move("VAQ-4", "In review", ""); w != "" {
		t.Fatalf("all met or waived: %q", w)
	}

	// A status change through an update warns as a move does.
	if w := warning(c.API("PATCH", "/api/v1/tickets/VAQ-5", tok, map[string]any{"status": "In review"})); w != "1 of 1 acceptance criterion isn't met." {
		t.Fatalf("patch: %q", w)
	}
	if w := warning(c.API("PATCH", "/api/v1/tickets/VAQ-5", tok, map[string]any{"title": "One more"})); w != "" {
		t.Fatalf("patch without a move: %q", w)
	}
	move("VAQ-5", "Todo", "")

	// After a claim's warning, with a space.
	other := e.Client()
	other.Agent = "builder"
	if r := other.API("POST", "/api/v1/tickets/VAQ-5/claim", tok, map[string]any{}); r.Status != 200 {
		t.Fatalf("claim: %d %s", r.Status, r.Body)
	}
	w := move("VAQ-5", "In review", "")
	if !strings.HasPrefix(w, "Claimed by builder until ") || !strings.HasSuffix(w, ". 1 of 1 acceptance criterion isn't met.") {
		t.Fatalf("with a claim: %q", w)
	}

	// The bulk move and a move to another project say the same.
	var ans api.BulkAnswer
	decode(t, c.API("POST", "/api/v1/tickets/bulk", tok, map[string]any{"items": []map[string]any{
		{"key": "VAQ-4", "move": "Todo"}, {"key": "VAQ-4", "move": "Done"}, {"key": "VAQ-2", "move": "Done"},
	}}).Body, &ans)
	mark(t, c, tok, "VAQ-4", "AC-1", map[string]any{"state": "open"})
	decode(t, c.API("POST", "/api/v1/tickets/bulk", tok, map[string]any{"items": []map[string]any{
		{"key": "VAQ-4", "move": "Todo"}, {"key": "VAQ-4", "move": "Done"}, {"key": "VAQ-2", "move": "Done"},
	}}).Body, &ans)
	if ans.Items[0].Warning != "" || ans.Items[1].Warning != "1 of 2 acceptance criteria isn't met." || ans.Items[2].Warning != "" {
		t.Fatalf("bulk: %+v", ans.Items)
	}
	if _, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OPS", Name: "Ops"}); err != nil {
		t.Fatal(err)
	}
	if w := warning(c.API("POST", "/api/v1/tickets/VAQ-4/move-to", tok, map[string]any{"project": "OPS"})); w != "1 of 2 acceptance criteria isn't met." {
		t.Fatalf("move-to: %q", w)
	}
}

// Review Focus 5: one item naming a criterion that doesn't exist fails
// alone; the others go through.
func TestBulkCriteria(t *testing.T) {
	e, c, tok := apiWorld(t)
	p := mustProject(t, e)
	var items []map[string]any
	for i := range 30 {
		tk := ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
		n := "AC-1"
		if i == 17 {
			n = "AC-9"
		}
		items = append(items, map[string]any{"key": "VAQ-" + strconv.FormatInt(tk.Number, 10), "criteria": []map[string]any{
			{"criterion": n, "state": "met", "evidence": []map[string]string{{"kind": "note", "target": "Checked."}}},
		}, "move": "In review"})
	}
	r := c.API("POST", "/api/v1/tickets/bulk", tok, map[string]any{"items": items})
	var ans api.BulkAnswer
	decode(t, r.Body, &ans)
	if r.Status != 200 || len(ans.Items) != 30 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	for i, it := range ans.Items {
		if i == 17 {
			if it.OK || it.Error == nil || it.Error.Message != "No criterion AC-9 on "+it.Key+"." || strings.Join(it.Skipped, ",") != "move" {
				t.Errorf("bad item: %+v %+v", it, it.Error)
			}
			continue
		}
		if !it.OK || it.Status != "In review" || it.Warning != "1 of 2 acceptance criteria isn't met." {
			t.Errorf("item %d: %+v %+v", i, it, it.Error)
		}
		cs := criteriaOfAPI(t, c, tok, it.Key)
		if cs[0].State != "met" || cs[1].State != "open" {
			t.Errorf("item %d: %+v", i, cs)
		}
	}

	// A criterion that can't be named is refused before anything runs.
	r = c.API("POST", "/api/v1/tickets/bulk", tok, map[string]any{"items": []map[string]any{
		{"key": "VAQ-4", "criteria": []map[string]any{{"criterion": "", "state": "met"}}},
	}})
	if r.Status != 422 || !strings.Contains(r.Body, "Name item 1's criterion, like AC-3.") {
		t.Fatalf("no criterion: %d %s", r.Status, r.Body)
	}
	// A criteria-only item is something to do.
	r = c.API("POST", "/api/v1/tickets/bulk", tok, map[string]any{"items": []map[string]any{
		{"key": "VAQ-4", "criteria": []map[string]any{{"criterion": "ac-2", "state": "met", "evidence": []map[string]string{{"kind": "commit", "target": "abcdef1"}}}}},
	}})
	decode(t, r.Body, &ans)
	if r.Status != 200 || !ans.Items[0].OK {
		t.Fatalf("criteria only: %d %s", r.Status, r.Body)
	}
}

// update_criterion is the API's POST, and marks met or open only;
// bulk_update carries criteria; the read tools carry the counts.
func TestMCPUpdateCriterion(t *testing.T) {
	e, tok := agentEnv(t)
	p := mustProject(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
	cs := mcpConnect(t, e, tok, "builder")
	res, text := mcpCall(t, cs, "update_criterion", map[string]any{"ticket": "VAQ-2", "criterion": "AC-1", "state": "met",
		"evidence": []map[string]string{{"kind": "note", "target": "Checked."}}})
	var cr api.Criterion
	if err := json.Unmarshal([]byte(text), &cr); err != nil || res.IsError || cr.State != "met" || cr.UpdatedBy != "builder" {
		t.Fatalf("met: %v %s", err, text)
	}
	if res, text := mcpCall(t, cs, "update_criterion", map[string]any{"ticket": "VAQ-2", "criterion": "AC-2", "state": "waived", "note": "x"}); !res.IsError {
		t.Fatalf("waived accepted: %s", text)
	}
	if res, text := mcpCall(t, cs, "bulk_update", map[string]any{"items": []map[string]any{{"key": "VAQ-2", "criteria": []map[string]any{
		{"criterion": "AC-2", "state": "waived", "note": "x"}}}}}); !res.IsError {
		t.Fatalf("bulk waived accepted: %s", text)
	}
	// A note alone marks it met.
	res, text = mcpCall(t, cs, "update_criterion", map[string]any{"ticket": "VAQ-2", "criterion": "AC-2", "state": "met", "note": "Seen it."})
	if err := json.Unmarshal([]byte(text), &cr); err != nil || res.IsError || cr.State != "met" || len(cr.Evidence) != 1 || cr.Evidence[0].Target != "Seen it." {
		t.Fatalf("note alone: %v %s", err, text)
	}
	if res, text := mcpCall(t, cs, "update_criterion", map[string]any{"ticket": "VAQ-2", "criterion": "AC-2", "state": "open"}); res.IsError {
		t.Fatalf("reopen: %s", text)
	}
	if res, text := mcpCall(t, cs, "update_criterion", map[string]any{"ticket": "VAQ-2", "criterion": "AC-7", "state": "open"}); !res.IsError || text != "No criterion AC-7 on VAQ-2." {
		t.Fatalf("missing: %s", text)
	}
	res, text = mcpCall(t, cs, "bulk_update", map[string]any{"items": []map[string]any{{"key": "VAQ-2", "criteria": []map[string]any{
		{"criterion": "2", "state": "met", "evidence": []map[string]string{{"kind": "commit", "target": "abcdef1"}}}}, "move": "Done"}}})
	if res.IsError || !strings.Contains(text, `"ok": true`) || strings.Contains(text, "warning") {
		t.Fatalf("bulk: %s", text)
	}
	if _, text := mcpCall(t, cs, "get_ticket", map[string]any{"key": "VAQ-2"}); !strings.Contains(text, "\"criteria\": {\n    \"done\": 2,\n    \"total\": 2\n  }") {
		t.Fatalf("get_ticket: %s", text)
	}
}
