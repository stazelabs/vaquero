package core_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

func init() {
	ops = append(ops,
		coreOp{"SetCriterion",
			func(c *core.Core, f fixture) error {
				_, err := c.SetCriterion(bg, f.Owner.ID, f.T2.ID, 1, "met", []core.Evidence{{Kind: "test", Target: "internal/core/criteria_test.go:TestSetCriterionRules"}}, "")
				return err
			},
			func(c *core.Core, f fixture) error {
				_, err := c.SetCriterion(bg, f.Owner.ID, f.T2.ID, 1, "met", nil, "")
				return err
			}},
	)
	opSetup["SetCriterion"] = func(t *testing.T, c *core.Core, f *fixture) {
		t.Helper()
		body := "## Acceptance criteria\n\n- Exports include attachments"
		var err error
		if f.T2, err = c.PatchTicket(bg, f.Owner.ID, f.T2.ID, core.TicketPatch{Body: &body}, 0); err != nil {
			t.Fatal(err)
		}
	}
}

const criteriaBody = "Intro.\n\n## Acceptance criteria\n\n- Exports include attachments\n- Import reads them back\n  Given an export with two files\n  When the owner imports it\n  Then both files are attached"

func setBody(t *testing.T, c *core.Core, by, ticketID, body string) gen.Ticket {
	t.Helper()
	tk, err := c.PatchTicket(bg, by, ticketID, core.TicketPatch{Body: &body}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func criteriaRows(t *testing.T, c *core.Core, ticketID string) []gen.Criterion {
	t.Helper()
	rows, err := gen.New(c.DB).ListCriteria(bg, ticketID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func nextAC(t *testing.T, c *core.Core, ticketID string) int64 {
	t.Helper()
	tk, err := gen.New(c.DB).GetTicket(bg, ticketID)
	if err != nil {
		t.Fatal(err)
	}
	return tk.NextAc
}

func states(rows []gen.Criterion) map[int64]string {
	out := map[int64]string{}
	for _, r := range rows {
		out[r.Number] = r.State
	}
	return out
}

func numbers(v any) []int64 {
	xs, _ := v.([]any)
	out := []int64{}
	for _, x := range xs {
		n, _ := x.(float64)
		out = append(out, int64(n))
	}
	return out
}

func TestDescriptionSaveMarksCriteria(t *testing.T) {
	c, _, f := newFixture(t)
	tk := setBody(t, c, f.Owner.ID, f.T1.ID, criteriaBody)
	want := "Intro.\n\n## Acceptance criteria\n\n- AC-1: Exports include attachments\n- AC-2: Import reads them back\n  Given an export with two files\n  When the owner imports it\n  Then both files are attached"
	if tk.Body != want {
		t.Fatalf("body %q", tk.Body)
	}
	rows := criteriaRows(t, c, f.T1.ID)
	if len(rows) != 2 || rows[0].Form != "line" || rows[1].Form != "gwt" || rows[0].State != "open" || rows[0].Text != "Exports include attachments" ||
		rows[0].UpdatedBy != f.Owner.ID || rows[0].MarkedBy.Valid {
		t.Fatalf("%+v", rows)
	}
	if n := nextAC(t, c, f.T1.ID); n != 3 {
		t.Fatalf("next_ac %d", n)
	}
	if lastKind(t, c) != core.EvTicketUpdated {
		t.Fatal(lastKind(t, c))
	}
	p := lastPayload(t, c)
	cr, _ := p["criteria"].(map[string]any)
	if !slices.Equal(numbers(cr["added"]), []int64{1, 2}) || len(numbers(cr["removed"])) != 0 || len(numbers(cr["reset"])) != 0 {
		t.Fatalf("payload %v", p)
	}
	if p["body_after"] != want {
		t.Fatalf("body_after %v", p["body_after"])
	}

	// The same text saved again (markers kept) changes nothing.
	again := setBody(t, c, f.Owner.ID, f.T1.ID, want)
	if again.Version != tk.Version {
		t.Fatalf("version %d → %d", tk.Version, again.Version)
	}
	// A title save leaves criteria alone and its payload has none.
	title := "Renamed"
	if _, err := c.PatchTicket(bg, f.Owner.ID, f.T1.ID, core.TicketPatch{Title: &title}, 0); err != nil {
		t.Fatal(err)
	}
	if _, ok := lastPayload(t, c)["criteria"]; ok {
		t.Fatal("a title save carries criteria")
	}
	// A body with no heading removes them (rows kept as removed).
	setBody(t, c, f.Owner.ID, f.T1.ID, "Nothing to check.")
	if s := states(criteriaRows(t, c, f.T1.ID)); s[1] != "removed" || s[2] != "removed" {
		t.Fatal(s)
	}
	cr, _ = lastPayload(t, c)["criteria"].(map[string]any)
	if !slices.Equal(numbers(cr["removed"]), []int64{1, 2}) {
		t.Fatal(cr)
	}
	// Numbers are never reused.
	tk = setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- AC-1: Exports include attachments")
	if tk.Body != "## Acceptance criteria\n\n- AC-3: Exports include attachments" {
		t.Fatalf("%q", tk.Body)
	}
}

// A ticket created with criteria has them marked, as does an imported one.
func TestCreateMarksCriteria(t *testing.T) {
	c, _, f := newFixture(t)
	tk, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "New", Body: criteriaBody})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := gen.New(c.DB).GetTicket(bg, tk.ID); got.Body != tk.Body || got.Version != 1 || got.NextAc != 3 {
		t.Fatalf("%+v / %+v", got, tk)
	}
	if len(criteriaRows(t, c, tk.ID)) != 2 || tk.Body == criteriaBody {
		t.Fatalf("%q", tk.Body)
	}
	im, err := c.ImportTicket(bg, f.Owner.ID, f.Project.ID, 50, core.TicketInput{Title: "Imported", Body: "## Acceptance criteria\n- [x] Done already"})
	if err != nil {
		t.Fatal(err)
	}
	if im.Body != "## Acceptance criteria\n- AC-1: Done already" || states(criteriaRows(t, c, im.ID))[1] != "met" {
		t.Fatalf("%q %v", im.Body, criteriaRows(t, c, im.ID))
	}
}

// A box ticked on a new ticket is dropped and the item starts open; only an
// import (history) or a first take-up on an old ticket honours it.
func TestCreateTickedBoxStartsOpen(t *testing.T) {
	c, _, f := newFixture(t)
	tk, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "New", Body: "## Acceptance criteria\n- [x] Foo"})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Body != "## Acceptance criteria\n- AC-1: Foo" || states(criteriaRows(t, c, tk.ID))[1] != "open" {
		t.Fatalf("%q %v", tk.Body, criteriaRows(t, c, tk.ID))
	}
}

// A save whose marked body equals the stored one writes no criteria rows.
func TestMarkedBodyUnchangedWritesNothing(t *testing.T) {
	c, _, f := newFixture(t)
	if _, err := c.DB.Exec(`UPDATE tickets SET body = ? WHERE id = ?`, "## Acceptance criteria\n- AC-1: a", f.T1.ID); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := c.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	next := nextAC(t, c, f.T1.ID)
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n- AC-0: a")
	var after int
	if err := c.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before || len(criteriaRows(t, c, f.T1.ID)) != 0 || nextAC(t, c, f.T1.ID) != next {
		t.Fatalf("events %d→%d rows %v next %d→%d", before, after, criteriaRows(t, c, f.T1.ID), next, nextAC(t, c, f.T1.ID))
	}
}

func TestStatusSaveNeverMarks(t *testing.T) {
	c, d, f := newFixture(t)
	// An unmarked body written before criteria were tracked.
	body := "## Acceptance criteria\n\n- Exports include attachments"
	if _, err := c.DB.Exec(`UPDATE tickets SET body = ? WHERE id = ?`, body, f.T1.ID); err != nil {
		t.Fatal(err)
	}
	before, _ := d.RQ.GetTicket(bg, f.T1.ID)
	hash := core.RequirementHash(before.Title, before.Body)
	st := f.Statuses[1].ID
	tk, err := c.PatchTicket(bg, f.Owner.ID, f.T1.ID, core.TicketPatch{StatusID: &st}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// A full-form save that sends the same text doesn't mark either.
	in := core.TicketInput{Title: tk.Title, Body: tk.Body, StatusID: f.Statuses[0].ID, Tags: []string{"bug"}}
	if tk, err = c.UpdateTicket(bg, f.Owner.ID, f.T1.ID, in); err != nil {
		t.Fatal(err)
	}
	if tk.Body != body || core.RequirementHash(tk.Title, tk.Body) != hash || len(criteriaRows(t, c, f.T1.ID)) != 0 || tk.NextAc != 1 {
		t.Fatalf("%q %v", tk.Body, criteriaRows(t, c, f.T1.ID))
	}
	if _, ok := lastPayload(t, c)["criteria"]; ok {
		t.Fatal("a status save carries criteria")
	}
}

func TestLegacyCheckedBecomesMet(t *testing.T) {
	c, d, f := newFixture(t)
	a := agent(t, c, f.Owner, "builder")
	tk := setBody(t, c, a.ID, f.T1.ID, "## Acceptance criteria\n\n- [x] Exports include attachments\n- [ ] Import reads them back")
	if tk.Body != "## Acceptance criteria\n\n- AC-1: Exports include attachments\n- AC-2: Import reads them back" {
		t.Fatalf("%q", tk.Body)
	}
	rows := criteriaRows(t, c, f.T1.ID)
	if rows[0].State != "met" || rows[0].MarkedBy.String != a.ID || rows[1].State != "open" {
		t.Fatalf("%+v", rows)
	}
	ev, err := d.RQ.ListCriterionEvidence(bg, f.T1.ID)
	if err != nil || len(ev) != 1 || ev[0].Number != 1 || ev[0].Kind != "note" || ev[0].Target != "Checked in the text before criteria were tracked." || ev[0].AddedBy != a.ID {
		t.Fatalf("%+v %v", ev, err)
	}
}

// Once a ticket tracks criteria, a checkbox is text: an agent appending
// "- [x] X" gets an open criterion with no evidence.
func TestCheckedAfterTakeUpIsOpen(t *testing.T) {
	c, d, f := newFixture(t)
	a := agent(t, c, f.Owner, "builder")
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- One")
	tk := setBody(t, c, a.ID, f.T1.ID, "## Acceptance criteria\n\n- AC-1: One\n- [x] New thing")
	if tk.Body != "## Acceptance criteria\n\n- AC-1: One\n- AC-2: New thing" {
		t.Fatalf("%q", tk.Body)
	}
	if s := states(criteriaRows(t, c, f.T1.ID)); s[2] != "open" {
		t.Fatal(s)
	}
	if ev, err := d.RQ.ListCriterionEvidence(bg, f.T1.ID); err != nil || len(ev) != 0 {
		t.Fatalf("%+v %v", ev, err)
	}
	// Removed rows count too: the ticket still tracks criteria.
	setBody(t, c, f.Owner.ID, f.T2.ID, "## Acceptance criteria\n\n- Gone")
	setBody(t, c, f.Owner.ID, f.T2.ID, "No criteria now.")
	setBody(t, c, a.ID, f.T2.ID, "## Acceptance criteria\n\n- [x] Back")
	if s := states(criteriaRows(t, c, f.T2.ID)); s[1] != "removed" || s[2] != "open" {
		t.Fatal(s)
	}
}

// A waived criterion reworded goes back to open too: its waiver was for the
// old text.
func TestRewordedWaivedGoesOpen(t *testing.T) {
	c, _, f := newFixture(t)
	a := agent(t, c, f.Owner, "builder")
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- One")
	if _, err := c.SetCriterion(bg, f.Owner.ID, f.T1.ID, 1, "waived", nil, "Not for v1."); err != nil {
		t.Fatal(err)
	}
	setBody(t, c, a.ID, f.T1.ID, "## Acceptance criteria\n\n- AC-1: One, reworded")
	rows := criteriaRows(t, c, f.T1.ID)
	if rows[0].State != "open" || rows[0].MarkedBy.Valid {
		t.Fatalf("%+v", rows[0])
	}
	cr, _ := lastPayload(t, c)["criteria"].(map[string]any)
	if !slices.Equal(numbers(cr["reset"]), []int64{1}) {
		t.Fatal(cr)
	}
}

// Review Focus 2: an agent rewrites the whole description with the markers
// stripped and one item reworded; a met item reworded with its marker kept
// goes back to open.
func TestRewordedMetGoesOpen(t *testing.T) {
	c, _, f := newFixture(t)
	a := agent(t, c, f.Owner, "builder")
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- One\n- Two\n- Three")
	for _, n := range []int64{1, 2} {
		if _, err := c.SetCriterion(bg, a.ID, f.T1.ID, n, "met", []core.Evidence{{Kind: "commit", Target: "abc1234"}}, ""); err != nil {
			t.Fatal(err)
		}
	}
	tk := setBody(t, c, a.ID, f.T1.ID, "Rewritten.\n\n## Acceptance criteria\n\n- One\n- Two, reworded\n- Three")
	if tk.Body != "Rewritten.\n\n## Acceptance criteria\n\n- AC-1: One\n- AC-4: Two, reworded\n- AC-3: Three" {
		t.Fatalf("%q", tk.Body)
	}
	s := states(criteriaRows(t, c, f.T1.ID))
	if s[1] != "met" || s[2] != "removed" || s[3] != "open" || s[4] != "open" {
		t.Fatal(s)
	}
	cr, _ := lastPayload(t, c)["criteria"].(map[string]any)
	if !slices.Equal(numbers(cr["added"]), []int64{4}) || !slices.Equal(numbers(cr["removed"]), []int64{2}) || len(numbers(cr["reset"])) != 0 {
		t.Fatal(cr)
	}

	// AC-1 reworded with its marker: back to open, in reset, text stored.
	setBody(t, c, a.ID, f.T1.ID, "## Acceptance criteria\n\n- AC-1: One, reworded\n- AC-4: Two, reworded\n- AC-3: Three")
	rows := criteriaRows(t, c, f.T1.ID)
	if rows[0].State != "open" || rows[0].Text != "One, reworded" || rows[0].MarkedBy.Valid {
		t.Fatalf("%+v", rows[0])
	}
	cr, _ = lastPayload(t, c)["criteria"].(map[string]any)
	if !slices.Equal(numbers(cr["reset"]), []int64{1}) || len(numbers(cr["added"])) != 0 {
		t.Fatal(cr)
	}
	// White space alone isn't a rewording.
	if _, err := c.SetCriterion(bg, a.ID, f.T1.ID, 3, "met", []core.Evidence{{Kind: "note", Target: "Checked by hand."}}, ""); err != nil {
		t.Fatal(err)
	}
	setBody(t, c, a.ID, f.T1.ID, "## Acceptance criteria\n\n- AC-1: One, reworded\n- AC-4: Two, reworded\n- AC-3:   Three ")
	if s := states(criteriaRows(t, c, f.T1.ID)); s[3] != "met" {
		t.Fatal(s)
	}
}

func TestStaleSaveRefusedBeforeMarking(t *testing.T) {
	c, _, f := newFixture(t)
	v := f.T1.Version
	b1 := "## Acceptance criteria\n\n- One"
	if _, err := c.PatchTicket(bg, f.Owner.ID, f.T1.ID, core.TicketPatch{Body: &b1}, v); err != nil {
		t.Fatal(err)
	}
	b2 := "## Acceptance criteria\n\n- Two\n- Three"
	_, err := c.PatchTicket(bg, f.Owner.ID, f.T1.ID, core.TicketPatch{Body: &b2}, v)
	if _, ok := errors.AsType[*core.Conflict](err); !ok {
		t.Fatalf("%v", err)
	}
	if n := nextAC(t, c, f.T1.ID); n != 2 {
		t.Fatalf("next_ac %d", n)
	}
	if rows := criteriaRows(t, c, f.T1.ID); len(rows) != 1 {
		t.Fatalf("%+v", rows)
	}
}

// A body that would pass the length limit only unmarked is refused.
func TestMarkedBodyStaysUnderTheLimit(t *testing.T) {
	c, _, f := newFixture(t)
	body := "## Acceptance criteria\n\n"
	for len(body) < 99990 {
		body += "- x\n"
	}
	body = body[:99990]
	_, err := c.PatchTicket(bg, f.Owner.ID, f.T1.ID, core.TicketPatch{Body: &body}, 0)
	fieldErr(t, err, "body", "Keep the description under 100,000 characters.")
	if n := nextAC(t, c, f.T1.ID); n != 1 {
		t.Fatal(n)
	}
}

func TestSetCriterionRules(t *testing.T) {
	c, d, f := newFixture(t)
	a := agent(t, c, f.Owner, "builder")
	other := agent(t, c, f.Owner, "reviewer")
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- One\n- Two\n- Gone")
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- AC-1: One\n- AC-2: Two")
	test := []core.Evidence{{Kind: "test", Target: "internal/core/criteria_test.go:TestSetCriterionRules"}}

	_, err := c.SetCriterion(bg, a.ID, f.T1.ID, 1, "met", nil, "")
	fieldErr(t, err, "evidence", "Add evidence: a test, a commit, a review or a note.")
	_, err = c.SetCriterion(bg, a.ID, f.T1.ID, 1, "waived", nil, "Not needed.")
	fieldErr(t, err, "state", "Only the owner waives a criterion.")
	// Who asks is checked before what was given.
	_, err = c.SetCriterion(bg, a.ID, f.T1.ID, 1, "waived", []core.Evidence{{Kind: "hunch", Target: "x"}}, "Not needed.")
	fieldErr(t, err, "state", "Only the owner waives a criterion.")
	// The owner over MCP isn't the owner acting directly. (The owner's token
	// with Vaquero-Agent acts as that agent, which the line above covers.)
	_, err = c.SetCriterion(core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP}), f.Owner.ID, f.T1.ID, 1, "waived", nil, "Not needed.")
	fieldErr(t, err, "state", "Only the owner waives a criterion.")
	_, err = c.SetCriterion(bg, f.Owner.ID, f.T1.ID, 1, "waived", nil, "")
	fieldErr(t, err, "note", "")
	_, err = c.SetCriterion(bg, a.ID, f.T1.ID, 1, "done", test, "")
	fieldErr(t, err, "state", "")
	if _, err := c.SetCriterion(bg, a.ID, f.T1.ID, 3, "met", test, ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("removed: %v", err)
	}
	if _, err := c.SetCriterion(bg, a.ID, f.T1.ID, 9, "met", test, ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	for _, bad := range []core.Evidence{
		{Kind: "commit", Target: "abc12"}, {Kind: "commit", Target: "not-hex-at-all"},
		{Kind: "test", Target: "TestNoPath"}, {Kind: "test", Target: "path: Name"},
		{Kind: "review", Target: "01JX0000000000000000000000"}, {Kind: "note", Target: "  "},
		{Kind: "hunch", Target: "x"},
	} {
		_, err := c.SetCriterion(bg, a.ID, f.T1.ID, 1, "met", []core.Evidence{bad}, "")
		fieldErr(t, err, "evidence", "")
	}

	row, err := c.SetCriterion(bg, a.ID, f.T1.ID, 1, "met", test, "")
	if err != nil || row.State != "met" || row.MarkedBy.String != a.ID || row.UpdatedBy != a.ID {
		t.Fatalf("%+v %v", row, err)
	}
	p := lastPayload(t, c)
	if lastKind(t, c) != core.EvCriterionUpdated || p["number"] != float64(1) || p["state"] != "met" {
		t.Fatalf("%v", p)
	}
	if ev, _ := p["evidence"].([]any); len(ev) != 1 || ev[0].(map[string]any)["kind"] != "test" {
		t.Fatalf("%v", p)
	}
	_, err = c.SetCriterion(bg, other.ID, f.T1.ID, 1, "open", nil, "")
	fieldErr(t, err, "state", "Only the owner or the agent that marked it reopens a criterion.")
	_, err = c.SetCriterion(bg, a.ID, f.T1.ID, 1, "open", test, "")
	fieldErr(t, err, "evidence", "Evidence is for met.")
	if row, err = c.SetCriterion(bg, a.ID, f.T1.ID, 1, "open", nil, "Found a gap."); err != nil || row.State != "open" || row.MarkedBy.Valid {
		t.Fatalf("%+v %v", row, err)
	}
	// A reopening's note is the event's, not evidence.
	if p := lastPayload(t, c); p["note"] != "Found a gap." || p["state"] != "open" {
		t.Fatal(p)
	}
	// Reopening an open one with nothing changes nothing; with evidence or
	// a note it is refused.
	n := eventCount(t, d)
	if _, err := c.SetCriterion(bg, a.ID, f.T1.ID, 1, "open", nil, ""); err != nil || eventCount(t, d) != n {
		t.Fatal(err)
	}
	_, err = c.SetCriterion(bg, a.ID, f.T1.ID, 1, "open", test, "")
	fieldErr(t, err, "evidence", "Evidence is for met.")
	_, err = c.SetCriterion(bg, a.ID, f.T1.ID, 1, "open", nil, "Again.")
	fieldErr(t, err, "note", "This criterion is open already.")
	// The owner reopens what an agent marked, and waives with a note.
	if _, err := c.SetCriterion(bg, other.ID, f.T1.ID, 2, "met", []core.Evidence{{Kind: "commit", Target: "ABCDEF0123"}}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetCriterion(bg, f.Owner.ID, f.T1.ID, 2, "open", nil, ""); err != nil {
		t.Fatal(err)
	}
	if row, err = c.SetCriterion(bg, f.Owner.ID, f.T1.ID, 2, "waived", nil, "Not needed for v1."); err != nil || row.State != "waived" || row.MarkedBy.String != f.Owner.ID {
		t.Fatalf("%+v %v", row, err)
	}
	if p := lastPayload(t, c); p["note"] != "Not needed for v1." || p["state"] != "waived" {
		t.Fatal(p)
	}
	ev, _ := d.RQ.ListCriterionEvidence(bg, f.T1.ID)
	var kinds []string
	for _, e := range ev {
		kinds = append(kinds, fmt.Sprint(e.Number)+e.Kind+":"+e.Target)
	}
	want := []string{"1test:internal/core/criteria_test.go:TestSetCriterionRules", "2commit:abcdef0123", "2note:Not needed for v1."}
	if !slices.Equal(kinds, want) {
		t.Fatalf("%v", kinds)
	}

	// A review is a decision in the ticket's project.
	q, err := c.AskDecision(bg, a.ID, core.DecisionInput{ProjectID: f.Project.ID, TicketIDs: []string{f.T1.ID}, Kind: core.DecisionQuestion, Question: "Which?"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetCriterion(bg, a.ID, f.T1.ID, 1, "met", []core.Evidence{{Kind: "review", Target: q.ID}}, ""); err != nil {
		t.Fatal(err)
	}
	oq, err := c.AskDecision(bg, a.ID, core.DecisionInput{ProjectID: f.Other.ID, Kind: core.DecisionQuestion, Question: "Elsewhere?"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.SetCriterion(bg, a.ID, f.T1.ID, 1, "met", []core.Evidence{{Kind: "review", Target: oq.ID}}, "")
	fieldErr(t, err, "evidence", "")
}

func TestSetCriterionKeepsVersion(t *testing.T) {
	c, _, f := newFixture(t)
	tk := setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- One")
	later := start.Add(time3h)
	c.Now = func() timeT { return later }
	row, err := c.SetCriterion(bg, f.Owner.ID, f.T1.ID, 1, "met", []core.Evidence{{Kind: "note", Target: "Looked."}}, "")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := gen.New(c.DB).GetTicket(bg, f.T1.ID)
	if got.Version != tk.Version || got.UpdatedAt != tk.UpdatedAt || row.UpdatedAt == tk.UpdatedAt {
		t.Fatalf("%+v / %+v / %+v", got, tk, row)
	}
}

// Criterion state is outside what an approval pins.
func TestApprovalHashIgnoresCriterionState(t *testing.T) {
	c, d, f := newFixture(t)
	a := builder(t, c, f)
	tk := setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- One")
	if _, err := c.SavePlan(bg, a.ID, f.T1.ID, "Do it.", 0); err != nil {
		t.Fatal(err)
	}
	q, err := c.AskDecision(bg, a.ID, planApproval(f, f.T1.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetCriterion(bg, a.ID, f.T1.ID, 1, "met", []core.Evidence{{Kind: "commit", Target: "abc1234"}}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: core.ApproveLabel}); err != nil {
		t.Fatalf("approve after a criterion was met: %v", err)
	}
	if _, err := c.SetCriterion(bg, a.ID, f.T1.ID, 1, "open", nil, ""); err != nil {
		t.Fatal(err)
	}
	var hash string
	if err := d.R.QueryRow(`SELECT requirement_hash FROM approvals WHERE decision_id = ?`, q.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	got, _ := d.RQ.GetTicket(bg, f.T1.ID)
	if hash != core.RequirementHash(got.Title, got.Body) || got.Body != tk.Body {
		t.Fatal("the requirement hash moved")
	}
}

func TestCriteriaCounts(t *testing.T) {
	c, d, f := newFixture(t)
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- One\n- Two\n- Three\n- Gone")
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- AC-1: One\n- AC-2: Two\n- AC-3: Three")
	if _, err := c.SetCriterion(bg, f.Owner.ID, f.T1.ID, 1, "met", []core.Evidence{{Kind: "note", Target: "Yes."}}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetCriterion(bg, f.Owner.ID, f.T1.ID, 2, "waived", nil, "No."); err != nil {
		t.Fatal(err)
	}
	rows, err := d.RQ.CriteriaCounts(bg, []string{f.T1.ID, f.T2.ID})
	if err != nil || len(rows) != 1 || rows[0].TicketID != f.T1.ID || rows[0].MetOrWaived != 2 || rows[0].Total != 3 {
		t.Fatalf("%+v %v", rows, err)
	}
}

// A note alone is evidence for met: stored once, as note evidence.
func TestSetCriterionNoteAloneMarksMet(t *testing.T) {
	c, d, f := newFixture(t)
	a := agent(t, c, f.Owner, "builder")
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- One")
	row, err := c.SetCriterion(bg, a.ID, f.T1.ID, 1, "met", nil, "Checked by hand.")
	if err != nil || row.State != "met" || row.MarkedBy.String != a.ID {
		t.Fatalf("%+v %v", row, err)
	}
	ev, _ := d.RQ.ListCriterionEvidence(bg, f.T1.ID)
	if len(ev) != 1 || ev[0].Kind != "note" || ev[0].Target != "Checked by hand." {
		t.Fatalf("%+v", ev)
	}
	if p := lastPayload(t, c); p["state"] != "met" || p["note"] != "Checked by hand." {
		t.Fatal(p)
	}
	// Blank is still nothing.
	setBody(t, c, f.Owner.ID, f.T1.ID, "## Acceptance criteria\n\n- AC-1: One\n- Two")
	_, err = c.SetCriterion(bg, a.ID, f.T1.ID, 2, "met", nil, "   ")
	fieldErr(t, err, "evidence", "Add evidence: a test, a commit, a review or a note.")
}
