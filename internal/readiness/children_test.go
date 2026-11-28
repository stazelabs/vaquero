package readiness_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
)

// VAQ-238: an epic's own approval goes stale when a sub-ticket it pinned
// changes, in its requirement or its parent; one done, cancelled or gone
// since is skipped, and one added since changes nothing.
func TestEpicStaleWhenPinnedChildChanges(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(w *world) gen.Ticket // the epic
		want  func(w *world) want
	}{
		{"untouched", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			w.ticket(core.TicketInput{Title: "B", ParentID: e.ID})
			w.approve(e)
			return e
		}, func(*world) want { return ready }},
		{"grandchild edited", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			c := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			g := w.ticket(core.TicketInput{Title: "G", ParentID: c.ID})
			w.approve(e)
			w.edit(g, core.TicketPatch{Body: new("Rewritten.")})
			return e
		}, func(*world) want { return again(readiness.Changed("VAQ-3's description"), "") }},
		{"plan-less epic, child's title edited", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			c := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			w.approve(e)
			w.edit(c, core.TicketPatch{Title: new("A, renamed")})
			return e
		}, func(*world) want { return again(readiness.Changed("VAQ-2's description"), "") }},
		{"child re-parented within the epic", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			a := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			b := w.ticket(core.TicketInput{Title: "B", ParentID: e.ID})
			w.approve(e)
			w.parent(b, a.ID)
			return e
		}, func(*world) want { return again(readiness.Changed("VAQ-3's parent"), "") }},
		{"child detached", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			a := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			w.approve(e)
			w.parent(a, "")
			return e
		}, func(*world) want { return again(readiness.Changed("VAQ-2's parent"), "") }},
		{"the epic's own change first", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			a := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			w.approve(e)
			w.edit(a, core.TicketPatch{Body: new("Rewritten.")})
			w.plan(e, "1. Children.\n2. More.", 1)
			return e
		}, func(*world) want { return again(readiness.Changed(readiness.WhatPlan), "") }},
		{"done and cancelled children skipped", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			a := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			b := w.ticket(core.TicketInput{Title: "B", ParentID: e.ID})
			w.ticket(core.TicketInput{Title: "C", ParentID: e.ID})
			w.approve(e)
			w.edit(a, core.TicketPatch{Body: new("Rewritten.")})
			w.status(a, "done")
			w.parent(b, "")
			w.status(b, "cancelled")
			return e
		}, func(*world) want { return ready }},
		{"hard-deleted child skipped", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			a := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			w.approve(e)
			w.hardDelete(a)
			return e
		}, func(*world) want { return ready }},
		{"child added since", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			w.approve(e)
			w.ticket(core.TicketInput{Title: "B", ParentID: e.ID})
			return e
		}, func(*world) want { return ready }},
		{"first change in pin order", func(w *world) gen.Ticket {
			e := w.ticket(core.TicketInput{Title: "Epic"})
			w.plan(e, "1. Children.", 0)
			a := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
			b := w.ticket(core.TicketInput{Title: "B", ParentID: e.ID})
			w.approve(e)
			w.parent(b, a.ID)
			w.edit(a, core.TicketPatch{Body: new("Rewritten.")})
			return e
		}, func(w *world) want {
			// Pins are sorted by id: A, made first, comes first.
			return again(readiness.Changed("VAQ-2's description"), "")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			e := tc.setup(w)
			w.expect(e, tc.want(w))
		})
	}
}

// The VAQ-225/VAQ-183 case: an epic approved with its sub-tickets, then one
// sub-ticket's description edited. The epic reads stale, naming it; the
// edited sub-ticket keeps its own reason, and its sibling, read by its own
// chain (R-Q4), stays ready.
func TestEpicWithEditedSubTicket(t *testing.T) {
	w := newWorld(t)
	e := w.ticket(core.TicketInput{Title: "Board"})
	w.plan(e, "1. Columns and rails.", 0)
	a := w.ticket(core.TicketInput{Title: "Columns", ParentID: e.ID})
	b := w.ticket(core.TicketInput{Title: "Rails", ParentID: e.ID})
	w.approve(e)
	w.expect(e, ready)
	w.edit(a, core.TicketPatch{Body: new("Columns, sorted.")})
	w.expect(e, again("Changed since approval: VAQ-2's description. Ask again.", ""))
	w.expect(a, again(readiness.Changed(readiness.WhatDescription), w.key(e)))
	w.expect(b, ready)

	// Asked again and approved, the epic is ready.
	w.approve(e)
	w.expect(e, ready)
	w.expect(a, ready)
}

// A held epic approval with a changed sub-ticket reads changed, not held.
func TestHeldEpicWithChangedChild(t *testing.T) {
	w := newWorld(t)
	e := w.ticket(core.TicketInput{Title: "Epic"})
	a := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
	id := w.hold(e)
	w.expectHold(e, id, "")
	w.edit(a, core.TicketPatch{Body: new("Rewritten.")})
	got := w.check(e)
	expect(t, got, readiness.Changed("VAQ-2's description"))
	if got.Action != readiness.ActionAskAgain || got.Epic != "" || got.DecisionID != "" {
		t.Fatalf("%+v", got)
	}
}

// A sub-ticket detached and moved to another project: detached, the epic
// reads its parent changed; the move drops it from the epic's approval
// (core's clearApprovals), so the epic is read by what the approval still
// covers. A pin that still names it there (as no core path leaves one)
// reads its parent changed, by its key now.
func TestEpicWithChildMovedAway(t *testing.T) {
	w := newWorld(t)
	e := w.ticket(core.TicketInput{Title: "Epic"})
	w.plan(e, "1. Children.", 0)
	a := w.ticket(core.TicketInput{Title: "A", ParentID: e.ID})
	w.approve(e)
	pins := w.pins(e)
	w.parent(a, "")
	w.expect(e, again(readiness.Changed("VAQ-2's parent"), ""))
	w.moveTo(a, w.other())
	w.expect(e, ready)
	w.setPins(e, pins)
	w.expect(e, again(readiness.Changed("OTH-1's parent"), ""))
}

// pins is the pins of tk's approval rows, as stored.
func (w *world) pins(tk gen.Ticket) string {
	w.t.Helper()
	var p string
	if err := w.d.R.QueryRowContext(bg, `SELECT pins FROM approvals WHERE ticket_id = ?`, tk.ID).Scan(&p); err != nil {
		w.t.Fatal(err)
	}
	return p
}

// setPins writes tk's approval pins back, as no core operation would.
func (w *world) setPins(tk gen.Ticket, pins string) {
	w.t.Helper()
	if _, err := w.d.W.ExecContext(bg, `UPDATE approvals SET pins = ? WHERE ticket_id = ?`, pins, tk.ID); err != nil {
		w.t.Fatal(err)
	}
}

// hardDelete removes tk's row, as deleting its project would; core has no
// operation that deletes one ticket.
func (w *world) hardDelete(tk gen.Ticket) {
	w.t.Helper()
	for _, q := range []string{
		`DELETE FROM event_tickets WHERE ticket_id = ?`,
		`DELETE FROM events WHERE ticket_id = ?`,
		`DELETE FROM tickets WHERE id = ?`,
	} {
		if _, err := w.d.W.ExecContext(bg, q, tk.ID); err != nil {
			w.t.Fatal(err)
		}
	}
}

// countingDB counts the queries run through it.
type countingDB struct {
	gen.DBTX
	n atomic.Int64
}

func (c *countingDB) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	c.n.Add(1)
	return c.DBTX.QueryContext(ctx, q, args...)
}

func (c *countingDB) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	c.n.Add(1)
	return c.DBTX.QueryRowContext(ctx, q, args...)
}

// Checking epics with pinned sub-tickets reads the sub-tickets in one
// batch: the reads are the same for one epic with three as for four.
func TestReadinessChildrenBatched(t *testing.T) {
	reads := func(epics int) int64 {
		w := newWorld(t)
		var ids []string
		for i := range epics {
			e := w.ticket(core.TicketInput{Title: fmt.Sprintf("Epic %d", i)})
			w.plan(e, "1. Children.", 0)
			var kids []gen.Ticket
			for j := range 3 {
				kids = append(kids, w.ticket(core.TicketInput{Title: fmt.Sprintf("Child %d.%d", i, j), ParentID: e.ID}))
			}
			w.approve(e)
			w.edit(kids[2], core.TicketPatch{Body: new("Rewritten.")})
			ids = append(ids, e.ID)
		}
		c := &countingDB{DBTX: w.d.R}
		all, err := readiness.CheckAll(bg, gen.New(c), w.files, ids)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			if r := all[id]; r.Ready || len(r.Reasons) != 1 || !strings.HasSuffix(r.Reasons[0], "'s description. Ask again.") {
				t.Fatalf("%d epics: %s: %+v", epics, id, r)
			}
		}
		return c.n.Load()
	}
	one, four := reads(1), reads(4)
	// The tickets, the pinned sub-tickets, the plans, the approvals, the
	// references.
	if one != 5 || four != one {
		t.Fatalf("%d reads for one epic, %d for four; want 5 each", one, four)
	}
}
