package core_test

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

func assumption(f fixture) core.DecisionInput {
	return core.DecisionInput{
		ProjectID: f.Project.ID, TicketIDs: []string{f.T1.ID}, Kind: core.DecisionQuestion,
		Question: "Assumed: one SQLite file per project.", Basis: core.BasisAssumed, Source: "brief rev 1",
	}
}

// VAQ-345: an assumption is a question asked as assumed, with Confirm as
// its one option; only the owner answers it, and confirming moves nothing.
func TestAskAssumption(t *testing.T) {
	c, d, f := newFixture(t)
	a := builder(t, c, f)
	q, err := c.AskDecision(bg, a.ID, assumption(f))
	if err != nil {
		t.Fatal(err)
	}
	if q.Basis != core.BasisAssumed || q.Source != "brief rev 1" || q.State != "open" {
		t.Fatalf("%+v", q)
	}
	var opts []core.Option
	if err := json.Unmarshal([]byte(q.Options), &opts); err != nil || len(opts) != 1 || opts[0].Label != core.ConfirmLabel {
		t.Fatalf("%s %v", q.Options, err)
	}
	if kind, p := lastEvent(t, d); kind != core.EvDecisionAsked || p["basis"] != "assumed" {
		t.Fatalf("%s %v", kind, p)
	}
	// The rule that only the owner answers holds.
	if _, err := c.AnswerDecision(bg, a.ID, q.ID, core.Answer{Option: "Confirm"}); err == nil {
		t.Fatal("an agent confirmed its own assumption")
	}
	if core.StepFor(q, true, "Confirm", []core.StepTicket{{ID: f.T1.ID, Category: "backlog"}}).Applies {
		t.Fatal("confirming an assumption has a step")
	}
	ans, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "confirm"})
	if err != nil || ans.Answer != "Confirm" || ans.Basis != core.BasisAssumed {
		t.Fatalf("%v %+v", err, ans)
	}
	// Changing it is a written answer.
	q2, err := c.AskDecision(bg, a.ID, assumption(f))
	if err != nil {
		t.Fatal(err)
	}
	if ans, err := c.AnswerDecision(bg, f.Owner.ID, q2.ID, core.Answer{Text: "Postgres."}); err != nil || ans.Answer != "Postgres." {
		t.Fatalf("%v %+v", err, ans)
	}
	// A source is optional on an assumption.
	in := assumption(f)
	in.Source = ""
	if _, err := c.AskDecision(bg, a.ID, in); err != nil {
		t.Fatal(err)
	}
}

// VAQ-345: a found decision is a ruling with its source.
func TestRecordFoundRuling(t *testing.T) {
	c, d, f := newFixture(t)
	a := builder(t, c, f)
	in := core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionRuling, Question: "Which licence?",
		Basis: core.BasisFound, Source: "docs/adr/0001-licence.md"}
	r, err := c.RecordRuling(bg, a.ID, in, core.Answer{Text: "Apache 2.0"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Basis != core.BasisFound || r.Source != "docs/adr/0001-licence.md" || r.State != "answered" || r.Answer != "Apache 2.0" {
		t.Fatalf("%+v", r)
	}
	if kind, p := lastEvent(t, d); kind != core.EvDecisionRuled || p["basis"] != "found" {
		t.Fatalf("%s %v", kind, p)
	}
	// A plain ruling's event carries no basis.
	plain := in
	plain.Basis, plain.Source = "", ""
	if _, err := c.RecordRuling(bg, a.ID, plain, core.Answer{Text: "MIT"}); err != nil {
		t.Fatal(err)
	}
	if _, p := lastEvent(t, d); p["basis"] != nil {
		t.Fatalf("%v", p)
	}
}

func TestDecisionBasisRefusals(t *testing.T) {
	c, _, f := newFixture(t)
	a := builder(t, c, f)
	ruling := func(basis, source string) core.DecisionInput {
		return core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionRuling, Question: "Which?", Basis: basis, Source: source}
	}
	cases := []struct {
		name, field, msg string
		run              func() error
	}{
		{"found question", "basis", "Only a ruling is recorded as found.", func() error {
			in := question(f)
			in.Basis, in.Source = core.BasisFound, "README.md"
			_, err := c.AskDecision(bg, a.ID, in)
			return err
		}},
		{"assumed ruling", "basis", "Only a question is asked as assumed.", func() error {
			_, err := c.RecordRuling(bg, a.ID, ruling(core.BasisAssumed, ""), core.Answer{Text: "Left"})
			return err
		}},
		{"assumed approval", "basis", "Only a question is asked as assumed.", func() error {
			_, err := c.AskDecision(bg, a.ID, core.DecisionInput{ProjectID: f.Project.ID, TicketIDs: []string{f.T1.ID}, Kind: core.DecisionApproval, Subject: "plan",
				Question: "Approve?", Basis: core.BasisAssumed})
			return err
		}},
		{"found approval", "basis", "Only a ruling is recorded as found.", func() error {
			_, err := c.AskDecision(bg, a.ID, core.DecisionInput{ProjectID: f.Project.ID, TicketIDs: []string{f.T1.ID}, Kind: core.DecisionApproval, Subject: "plan",
				Question: "Approve?", Basis: core.BasisFound, Source: "x"})
			return err
		}},
		{"unknown basis", "basis", "Choose a basis: assumed or found.", func() error {
			_, err := c.RecordRuling(bg, a.ID, ruling("guessed", ""), core.Answer{Text: "Left"})
			return err
		}},
		{"found without source", "source", "Say where it was found: a document, a ticket or a commit.", func() error {
			_, err := c.RecordRuling(bg, a.ID, ruling(core.BasisFound, " "), core.Answer{Text: "Left"})
			return err
		}},
		{"source without basis", "source", "Only an assumption or a found ruling has a source.", func() error {
			_, err := c.RecordRuling(bg, a.ID, ruling("", "README.md"), core.Answer{Text: "Left"})
			return err
		}},
		{"long source", "source", "Keep the source under 500 characters.", func() error {
			_, err := c.RecordRuling(bg, a.ID, ruling(core.BasisFound, strings.Repeat("x", 501)), core.Answer{Text: "Left"})
			return err
		}},
		{"source on two lines", "source", "Keep the source on one line.", func() error {
			_, err := c.RecordRuling(bg, a.ID, ruling(core.BasisFound, "a\nb"), core.Answer{Text: "Left"})
			return err
		}},
		{"assumption with options", "options", "An assumption is confirmed or changed; ask it without options.", func() error {
			in := assumption(f)
			in.Options = []core.Option{{Label: "Yes"}}
			_, err := c.AskDecision(bg, a.ID, in)
			return err
		}},
	}
	for _, tc := range cases {
		err := tc.run()
		got := fieldMsg(err, tc.field)
		if got == "" || (tc.msg != "" && got != tc.msg) {
			t.Errorf("%s: %v (field %s %q)", tc.name, err, tc.field, got)
		}
	}
	var n int
	if err := c.DB.QueryRow(`SELECT count(*) FROM decisions`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d decisions written, %v", n, err)
	}
}

// StepFor's view of a plain question is unchanged.
func TestStepForPlainQuestion(t *testing.T) {
	q := gen.Decision{Kind: core.DecisionQuestion}
	if !core.StepFor(q, true, "", []core.StepTicket{{ID: "t", Category: "backlog"}}).Applies {
		t.Fatal("a plain question lost its step")
	}
}

// VAQ-345: an assumption stays listed until a person confirms or changes
// it, so the agent that asked it can't withdraw it; the owner can.
func TestAssumptionWithdrawnOnlyByTheOwner(t *testing.T) {
	c, d, f := newFixture(t)
	a := builder(t, c, f)
	q, err := c.AskDecision(bg, a.ID, assumption(f))
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, d)
	if got := invalidMsg(c.WithdrawDecision(bg, a.ID, q.ID)); got != "An assumption stays until the owner confirms or changes it." {
		t.Fatalf("agent withdraw: %q", got)
	}
	if !maps.Equal(snapshot(t, d), before) {
		t.Fatal("a refused withdraw wrote")
	}
	if err := c.WithdrawDecision(bg, f.Owner.ID, q.ID); err != nil {
		t.Fatal(err)
	}
	// An ordinary question is still withdrawn by who asked it.
	in := assumption(f)
	in.Basis, in.Source, in.Options = "", "", []core.Option{{Label: "Yes"}, {Label: "No"}}
	plain, err := c.AskDecision(bg, a.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.WithdrawDecision(bg, a.ID, plain.ID); err != nil {
		t.Fatal(err)
	}
}
