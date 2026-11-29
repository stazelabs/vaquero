package core_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

func init() {
	ops = append(ops,
		coreOp{"AddWorkLog",
			func(c *core.Core, f fixture) error {
				_, err := c.AddWorkLog(bg, f.Owner.ID, f.T1.ID, "Wrote the parser.")
				return err
			},
			func(c *core.Core, f fixture) error {
				_, err := c.AddWorkLog(bg, f.Owner.ID, f.T1.ID, "   ")
				return err
			}},
	)
}

func TestAddWorkLog(t *testing.T) {
	c, d, f := newFixture(t)
	before := eventCount(t, d)
	// Decomposed e + combining acute: stored composed.
	w, err := c.AddWorkLog(bg, f.Owner.ID, f.T1.ID, "cafe\u0301 menu done \n")
	if err != nil {
		t.Fatal(err)
	}
	if w.Body != "caf\u00e9 menu done" || w.TicketID != f.T1.ID || w.ActorID != f.Owner.ID {
		t.Fatalf("%+v", w)
	}
	if eventCount(t, d) != before+1 || lastKind(t, c) != core.EvWorkLogged {
		t.Fatalf("events %d, last %s", eventCount(t, d)-before, lastKind(t, c))
	}
	if p := lastPayload(t, c); p["entry_id"] != w.ID {
		t.Fatalf("payload %v", p)
	}
	var tid string
	if err := c.DB.QueryRow(`SELECT ticket_id FROM events WHERE kind = 'work.logged'`).Scan(&tid); err != nil || tid != f.T1.ID {
		t.Fatalf("event's ticket %q %v", tid, err)
	}

	before = eventCount(t, d)
	_, err = c.AddWorkLog(bg, f.Owner.ID, f.T1.ID, " \n\t")
	fieldErr(t, err, "body", "Write what was done.")
	_, err = c.AddWorkLog(bg, f.Owner.ID, f.T1.ID, strings.Repeat("x", 4001))
	fieldErr(t, err, "body", "Keep an entry under 4,000 characters.")
	if _, err := c.AddWorkLog(bg, f.Owner.ID, f.T1.ID, strings.Repeat("é", 4000)); err != nil {
		t.Fatalf("4,000 characters refused: %v", err)
	}
	before++
	if _, err := c.AddWorkLog(bg, f.Owner.ID, "nope", "x"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown ticket: %v", err)
	}
	if eventCount(t, d) != before {
		t.Fatal("a refused entry wrote an event")
	}
}

func TestWorkLogSurvivesMove(t *testing.T) {
	c, d, f := newFixture(t)
	if _, err := c.AddWorkLog(bg, f.Owner.ID, f.T1.ID, "Before the move."); err != nil {
		t.Fatal(err)
	}
	cur, _ := resolve(t, c, d, "VAQ-1")
	moved, err := c.MoveTicketToProject(bg, f.Owner.ID, f.T1.ID, f.Other.ID, cur.Version)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := d.RQ.ListWorkLog(bg, gen.ListWorkLogParams{TicketID: moved.ID, Max: 10})
	if err != nil || len(rows) != 1 || rows[0].Body != "Before the move." {
		t.Fatalf("%+v %v", rows, err)
	}
}

func TestDeleteProjectRemovesWorkLog(t *testing.T) {
	c, d, f := newFixture(t)
	if _, err := c.AddWorkLog(bg, f.Owner.ID, f.T1.ID, "Goes."); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddWorkLog(bg, f.Owner.ID, f.O1.ID, "Stays."); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteProject(bg, f.Owner.ID, f.Project.ID, "VAQ"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM work_log`); n != 1 {
		t.Fatalf("%d entries left, want the other project's one", n)
	}
	if n := count(t, d, `SELECT count(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("%d foreign key violations", n)
	}
}
