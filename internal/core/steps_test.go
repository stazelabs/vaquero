package core_test

import (
	"slices"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

func TestStepForQuestion(t *testing.T) {
	q := gen.Decision{Kind: core.DecisionQuestion}
	backlog := []core.StepTicket{{ID: "t1", Category: "backlog"}}
	s := core.StepFor(q, true, "", backlog)
	if !s.Applies || s.Label != "move to Todo" || !slices.Equal(s.Move, []string{"t1"}) {
		t.Fatalf("%+v", s)
	}
	if s := core.StepFor(q, true, "By age", backlog); !s.Applies || s.Label != "move to Todo" {
		t.Fatalf("an option: %+v", s)
	}
	for name, tc := range map[string]struct {
		d       gen.Decision
		on      bool
		tickets []core.StepTicket
	}{
		"a todo ticket":       {q, true, []core.StepTicket{{ID: "t1", Category: "todo"}}},
		"another open":        {q, true, []core.StepTicket{{ID: "t1", Category: "backlog", OtherOpen: 1}}},
		"a ruling":            {gen.Decision{Kind: core.DecisionRuling}, true, backlog},
		"the workflow off":    {q, false, backlog},
		"no tickets":          {q, true, nil},
		"an in-review ticket": {q, true, []core.StepTicket{{ID: "t1", Category: "in_review"}}},
	} {
		if s := core.StepFor(tc.d, tc.on, "", tc.tickets); s.Applies || s.Label != "" || len(s.Move) != 0 {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

// Review Focus 3: with several tickets, the step is for each that
// qualifies, and applies when any does.
func TestStepForSeveralTickets(t *testing.T) {
	q := gen.Decision{Kind: core.DecisionQuestion}
	s := core.StepFor(q, true, "", []core.StepTicket{
		{ID: "a", Category: "backlog"},
		{ID: "b", Category: "todo"},
		{ID: "c", Category: "backlog", OtherOpen: 2},
		{ID: "d", Category: "backlog"},
	})
	if !s.Applies || s.Label != "move to Todo" || !slices.Equal(s.Move, []string{"a", "d"}) {
		t.Fatalf("%+v", s)
	}
	s = core.StepFor(q, true, "", []core.StepTicket{{ID: "b", Category: "todo"}, {ID: "c", Category: "backlog", OtherOpen: 1}})
	if s.Applies {
		t.Fatalf("none qualifies: %+v", s)
	}
}

func TestStepForApprovals(t *testing.T) {
	tickets := []core.StepTicket{{ID: "t1", Category: "backlog"}}
	for subject, label := range map[string]string{"plan": "build it", "merge": "merge", "release": "release"} {
		d := gen.Decision{Kind: core.DecisionApproval, Subject: subject}
		for _, opt := range []string{"Approve", "approve", ""} {
			s := core.StepFor(d, true, opt, tickets)
			if !s.Applies || s.Label != label || len(s.Move) != 0 {
				t.Errorf("%s %q: %+v", subject, opt, s)
			}
		}
		if s := core.StepFor(d, true, "Request changes", tickets); s.Applies {
			t.Errorf("%s Request changes: %+v", subject, s)
		}
		if s := core.StepFor(d, false, "Approve", tickets); s.Applies {
			t.Errorf("%s workflow off: %+v", subject, s)
		}
	}
}
