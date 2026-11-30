package board_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
)

// epicReady is ListBoardTickets' epic_ready for the ticket numbered n.
func (e *env) epicReady(t *testing.T, n int64) bool {
	t.Helper()
	rows, err := e.d.RQ.ListBoardTickets(ctx, gen.ListBoardTicketsParams{ProjectID: e.p.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Number == n {
			return r.EpicReady
		}
	}
	t.Fatalf("no ticket %d", n)
	return false
}

func (e *env) done(t *testing.T, tk gen.Ticket) {
	t.Helper()
	if _, err := e.c.MoveTicket(ctx, e.owner.ID, tk.ID, e.st["Done"].ID, "", ""); err != nil {
		t.Fatal(err)
	}
}

// VAQ-256: a blocker outside the epic holds back a grandchild as it does a
// direct child.
func TestEpicReadyGrandchildBlockedFromOutside(t *testing.T) {
	e := newEnv(t)
	epic := e.ticket(t, core.TicketInput{Title: "Epic"})                      // 1
	child := e.ticket(t, core.TicketInput{Title: "Child", ParentID: epic.ID}) // 2
	e.ticket(t, core.TicketInput{Title: "Grand", ParentID: child.ID})         // 3
	blocker := e.ticket(t, core.TicketInput{Title: "Outside"})                // 4
	if !e.epicReady(t, 1) {
		t.Fatal("before: not epic_ready")
	}
	e.blocks(t, blocker, 3)
	if e.epicReady(t, 1) {
		t.Fatal("grandchild blocked from outside: epic_ready")
	}
	e.done(t, blocker)
	if !e.epicReady(t, 1) {
		t.Fatal("blocker done: not epic_ready")
	}
}

// A blocker inside the epic's subtree, at any depth, doesn't count.
func TestEpicReadyBlockerInsideSubtree(t *testing.T) {
	e := newEnv(t)
	epic := e.ticket(t, core.TicketInput{Title: "Epic"})                  // 1
	a := e.ticket(t, core.TicketInput{Title: "A", ParentID: epic.ID})     // 2
	b := e.ticket(t, core.TicketInput{Title: "B", ParentID: epic.ID})     // 3
	ga := e.ticket(t, core.TicketInput{Title: "GA", ParentID: a.ID})      // 4
	gb := e.ticket(t, core.TicketInput{Title: "GB", ParentID: b.ID})      // 5
	deep := e.ticket(t, core.TicketInput{Title: "Deep", ParentID: gb.ID}) // 6
	e.blocks(t, gb, 4)                                                    // a sibling grandchild blocks GA
	e.blocks(t, deep, 4)
	_ = ga
	if !e.epicReady(t, 1) {
		t.Fatal("blockers inside the subtree: not epic_ready")
	}
}

// The subtree is read down to readiness.MaxDepth; a blocked descendant past
// it is past the bound, so the epic counts as ready.
func TestEpicReadyDepthBound(t *testing.T) {
	for _, tc := range []struct {
		levels int
		ready  bool
	}{{readiness.MaxDepth, false}, {readiness.MaxDepth + 1, true}} {
		t.Run(fmt.Sprint(tc.levels), func(t *testing.T) {
			e := newEnv(t)
			top := e.ticket(t, core.TicketInput{Title: "Epic"}) // 1
			parent := top
			for i := range tc.levels {
				parent = e.ticket(t, core.TicketInput{Title: fmt.Sprint("L", i+1), ParentID: parent.ID})
			}
			blocker := e.ticket(t, core.TicketInput{Title: "Outside"})
			e.blocks(t, blocker, parent.Number)
			if got := e.epicReady(t, 1); got != tc.ready {
				t.Fatalf("blocked descendant %d levels down: epic_ready %v, want %v", tc.levels, got, tc.ready)
			}
		})
	}
}

// VAQ-259: an open sub-ticket, at any depth, that is assigned or claimed
// holds the epic back; a done one doesn't. (A cancelled blocker is
// TestTicketPageWorkThisEpicRule's.)
func TestEpicReadySubTicketAssignedOrClaimed(t *testing.T) {
	e := newEnv(t)
	epic := e.ticket(t, core.TicketInput{Title: "Epic"})                       // 1
	child := e.ticket(t, core.TicketInput{Title: "Child", ParentID: epic.ID})  // 2
	grand := e.ticket(t, core.TicketInput{Title: "Grand", ParentID: child.ID}) // 3
	if !e.epicReady(t, 1) {
		t.Fatal("before: not epic_ready")
	}
	if _, err := e.c.PatchTicket(ctx, e.owner.ID, grand.ID, core.TicketPatch{AssigneeID: &e.owner.ID}, 0); err != nil {
		t.Fatal(err)
	}
	if e.epicReady(t, 1) {
		t.Fatal("assigned grandchild: epic_ready")
	}
	e.done(t, grand)
	if !e.epicReady(t, 1) {
		t.Fatal("assigned grandchild done: not epic_ready")
	}
	ag, err := e.c.EnsureAgent(ctx, e.owner.ID, "builder")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.Claim(ctx, ag.ID, child.ID, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	if e.epicReady(t, 1) {
		t.Fatal("claimed child: epic_ready")
	}
}
