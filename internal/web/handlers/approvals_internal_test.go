package handlers

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
)

// VAQ-222: a held plan approval reads on hold, with no Ask, and the view
// carries the decision to press Go on.
func TestReadinessViewCarriesHeldDecision(t *testing.T) {
	ctx := context.Background()
	db := dbtest.New(t)
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	c := core.New(db.W, func() time.Time { now = now.Add(time.Second); return now })
	owner, err := c.EnsureOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.CreateProject(ctx, owner.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero"})
	if err != nil {
		t.Fatal(err)
	}
	on := true
	if p, err = c.UpdateProject(ctx, owner.ID, p.ID, core.ProjectPatch{Workflow: &on}); err != nil {
		t.Fatal(err)
	}
	tk, err := c.CreateTicket(ctx, owner.ID, p.ID, core.TicketInput{Title: "Build it"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := c.AskDecision(ctx, owner.ID, core.DecisionInput{
		ProjectID: p.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionApproval, Subject: "plan", Question: "Approve?",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerDecision(ctx, owner.ID, d.ID, core.Answer{Option: core.ApproveLabel, Hold: true}); err != nil {
		t.Fatal(err)
	}
	st, err := db.RQ.GetStatus(ctx, tk.StatusID)
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{R: db.RQ, Core: c, Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return now }}
	cur, err := db.RQ.GetTicket(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := readinessView(httptest.NewRequest("GET", "/t/VAQ-1", nil), deps, cur, p, st, "VAQ-1")
	if err != nil {
		t.Fatal(err)
	}
	if v == nil || v.Ready || v.Ask || v.GoID != d.ID || v.Reason != "Approved, on hold. Press Go." {
		t.Fatalf("%+v", v)
	}
}
