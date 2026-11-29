package board_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// blocks records that from blocks the ticket numbered to in VAQ.
func (e *env) blocks(t *testing.T, from gen.Ticket, to int64) {
	t.Helper()
	if _, err := e.c.AddLink(ctx, e.owner.ID, from.ID, "blocks", core.TicketKey{Project: "VAQ", Number: to}); err != nil {
		t.Fatal(err)
	}
}

// readyKeys is the board's ready cards in VAQ, through LoadList.
func (e *env) readyKeys(t *testing.T) []string {
	t.Helper()
	p, err := e.d.RQ.GetProject(ctx, e.p.ID)
	if err != nil {
		t.Fatal(err)
	}
	cols, _, err := board.LoadList(ctx, e.d.RQ, nil, p, e.owner, any_())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cols {
		for _, k := range c.Cards {
			if k.Ready {
				out = append(out, k.Key)
			}
		}
	}
	slices.Sort(out)
	return out
}

// statsReady is VAQ's ready count in the projects page's stats.
func (e *env) statsReady(t *testing.T) int {
	t.Helper()
	got, err := board.LoadProjectStats(ctx, e.d.RQ, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got[e.p.ID].Ready
}

// Ruling S-R3 (VAQ-239): a ticket under an ancestor with an open blocker
// isn't ready, at any depth up to readiness.MaxDepth, on the board and in
// the stats alike; once the blocker is done it is.
func TestReadyNeedsUnblockedAncestors(t *testing.T) {
	e := newEnv(t)
	epic := e.ticket(t, core.TicketInput{Title: "Epic"})                  // VAQ-1
	mid := e.ticket(t, core.TicketInput{Title: "Mid", ParentID: epic.ID}) // VAQ-2
	e.ticket(t, core.TicketInput{Title: "Leaf", ParentID: mid.ID})        // VAQ-3
	blocker := e.ticket(t, core.TicketInput{Title: "Blocker"})            // VAQ-4
	e.ticket(t, core.TicketInput{Title: "Free"})                          // VAQ-5
	if got := e.readyKeys(t); !slices.Equal(got, []string{"VAQ-3", "VAQ-4", "VAQ-5"}) {
		t.Fatalf("before: %v", got)
	}
	e.blocks(t, blocker, 1)
	if got := e.readyKeys(t); !slices.Equal(got, []string{"VAQ-4", "VAQ-5"}) {
		t.Fatalf("epic blocked: %v, want the leaf left out", got)
	}
	if n := e.statsReady(t); n != 2 {
		t.Fatalf("stats: %d ready, the board has 2", n)
	}
	if _, err := e.c.MoveTicket(ctx, e.owner.ID, blocker.ID, e.st["Done"].ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if got := e.readyKeys(t); !slices.Equal(got, []string{"VAQ-3", "VAQ-5"}) {
		t.Fatalf("blocker done: %v", got)
	}
	if n := e.statsReady(t); n != 2 {
		t.Fatalf("stats after done: %d ready, the board has 2", n)
	}
}

// The walk goes up 16 levels (readiness.MaxDepth): a blocker 16 levels up
// counts; 17 up doesn't.
func TestReadyAncestorWalkIsBounded(t *testing.T) {
	for _, tc := range []struct {
		levels int
		ready  bool
	}{{16, false}, {17, true}} {
		t.Run(fmt.Sprint(tc.levels), func(t *testing.T) {
			e := newEnv(t)
			top := e.ticket(t, core.TicketInput{Title: "Top"}) // VAQ-1
			parent := top
			for i := range tc.levels {
				parent = e.ticket(t, core.TicketInput{Title: fmt.Sprint("L", i+1), ParentID: parent.ID})
			}
			blocker := e.ticket(t, core.TicketInput{Title: "Blocker"})
			e.blocks(t, blocker, 1)
			leaf := fmt.Sprintf("VAQ-%d", parent.Number)
			if got := slices.Contains(e.readyKeys(t), leaf); got != tc.ready {
				t.Fatalf("leaf %d levels down: ready %v, want %v", tc.levels, got, tc.ready)
			}
			want := 1 // the blocker
			if tc.ready {
				want = 2
			}
			if n := e.statsReady(t); n != want {
				t.Fatalf("stats: %d ready, want %d", n, want)
			}
		})
	}
}

// Focus names the nearest blocked ancestor's blockers: "Its epic is
// blocked by KEY".
func TestFocusEpicBlockedReason(t *testing.T) {
	e := newEnv(t)
	epic := e.ticket(t, core.TicketInput{Title: "Epic"})                  // VAQ-1
	mid := e.ticket(t, core.TicketInput{Title: "Mid", ParentID: epic.ID}) // VAQ-2
	e.ticket(t, core.TicketInput{Title: "Leaf", ParentID: mid.ID})        // VAQ-3
	far := e.ticket(t, core.TicketInput{Title: "Far"})                    // VAQ-4
	near := e.ticket(t, core.TicketInput{Title: "Near"})                  // VAQ-5
	e.blocks(t, far, 1)
	if got := reasonOf(e.focus(t, any_()), "VAQ-3"); got != "Its epic is blocked by VAQ-4" {
		t.Fatalf("leaf: %q", got)
	}
	e.blocks(t, near, 2)
	fo := e.focus(t, any_())
	if got := reasonOf(fo, "VAQ-3"); got != "Its epic is blocked by VAQ-5" {
		t.Fatalf("leaf with a nearer block: %q", got)
	}
	if got := reasonOf(fo, "VAQ-2"); got != "Blocked by VAQ-5 · Its epic is blocked by VAQ-4 · Has open sub-tickets" {
		t.Fatalf("mid: %q", got)
	}
}

// Focus reads blocked ancestors in one query, however deep the tree.
func TestFocusAncestorBlockersOneQuery(t *testing.T) {
	count := func(levels int) int {
		e := newEnv(t)
		parent := e.ticket(t, core.TicketInput{Title: "Top"}) // VAQ-1
		for i := range levels {
			parent = e.ticket(t, core.TicketInput{Title: fmt.Sprint("L", i), ParentID: parent.ID})
		}
		e.blocks(t, e.ticket(t, core.TicketInput{Title: "Blocker"}), 1)
		cdb := &countingDB{DBTX: e.d.R}
		if _, err := board.LoadFocus(ctx, gen.New(cdb), nil, e.p, e.owner, any_(), e.now); err != nil {
			t.Fatal(err)
		}
		return cdb.n
	}
	if two, ten := count(2), count(10); two != ten {
		t.Fatalf("%d queries for 2 levels, %d for 10", two, ten)
	}
}
