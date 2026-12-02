package handlers

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// VAQ-345: a trail is read in a fixed number of queries, whatever its
// size: the decisions, the tickets they name and the brief's revisions.
func TestTrailReadBatched(t *testing.T) {
	count := func(n int) int {
		db := dbtest.New(t)
		now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time { now = now.Add(time.Second); return now }
		c := core.New(db.W, clock)
		ctx := context.Background()
		owner, err := c.EnsureOwner(ctx)
		if err != nil {
			t.Fatal(err)
		}
		agent, err := c.EnsureAgent(ctx, owner.ID, "builder")
		if err != nil {
			t.Fatal(err)
		}
		p, err := c.CreateProject(ctx, owner.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero"})
		if err != nil {
			t.Fatal(err)
		}
		var rev int64
		for i := range n {
			tk, err := c.CreateTicket(ctx, owner.ID, p.ID, core.TicketInput{Title: fmt.Sprintf("Ticket %d", i)})
			if err != nil {
				t.Fatal(err)
			}
			q, err := c.AskDecision(ctx, agent.ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionQuestion, Question: "Which?"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.AnswerDecision(ctx, owner.ID, q.ID, core.Answer{Text: "This."}); err != nil {
				t.Fatal(err)
			}
			if _, err := c.RecordRuling(ctx, agent.ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionRuling, Question: "Called?"}, core.Answer{Text: "Yes."}); err != nil {
				t.Fatal(err)
			}
			if _, err := c.AskDecision(ctx, agent.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Assumed.", Basis: core.BasisAssumed}); err != nil {
				t.Fatal(err)
			}
			b, err := c.SaveBrief(ctx, owner.ID, p.ID, fmt.Sprintf("Brief %d.", i), rev)
			if err != nil {
				t.Fatal(err)
			}
			rev = b.Revision
		}
		cdb := &countingDB{DBTX: db.R}
		d := Deps{R: gen.New(cdb), Logger: slog.New(slog.DiscardHandler), Now: clock}
		out, err := readTrail(ctx, d, p, "", trailLimit)
		if err != nil {
			t.Fatal(err)
		}
		if len(out) != 4*n {
			t.Fatalf("%d entries, want %d", len(out), 4*n)
		}
		for i := 1; i < len(out); i++ {
			if out[i].At < out[i-1].At {
				t.Fatalf("not oldest first at %d: %s before %s", i, out[i-1].At, out[i].At)
			}
		}
		return cdb.n
	}
	few, many := count(3), count(30)
	if few != many || many != 3 {
		t.Fatalf("%d queries for 3 of each, %d for 30, want 3", few, many)
	}
}
