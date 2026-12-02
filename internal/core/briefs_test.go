package core_test

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

func init() {
	ops = append(ops,
		coreOp{"SaveBrief",
			func(c *core.Core, f fixture) error {
				_, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "A tracker for agents.", 0)
				return err
			},
			func(c *core.Core, f fixture) error {
				_, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "   ", 0)
				return err
			}},
	)
}

// VAQ-344: a brief is written, revised with every revision kept, one
// project event each, carrying the revision and never the text.
func TestSaveBriefCreatesAndRevises(t *testing.T) {
	c, d, f := newFixture(t)
	before := eventCount(t, d)
	b, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "A tracker.\n\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	if b.Revision != 1 || b.Body != "A tracker." || b.ProjectID != f.Project.ID || b.UpdatedBy != f.Owner.ID {
		t.Fatalf("%+v", b)
	}
	kind, payload := lastEvent(t, d)
	if kind != core.EvBriefCreated || len(payload) != 1 || payload["revision"] != float64(1) {
		t.Fatalf("%s %v", kind, payload)
	}
	b, err = c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "A tracker, for agents.", 1)
	if err != nil || b.Revision != 2 || b.Body != "A tracker, for agents." {
		t.Fatalf("%+v %v", b, err)
	}
	kind, payload = lastEvent(t, d)
	if kind != core.EvBriefRevised || payload["revision"] != float64(2) {
		t.Fatalf("%s %v", kind, payload)
	}
	if n := eventCount(t, d); n != before+2 {
		t.Fatalf("%d events, want 2", n-before)
	}
	if n := count(t, d, `SELECT count(*) FROM events WHERE kind LIKE 'brief.%' AND project_id = ? AND ticket_id IS NULL`, f.Project.ID); n != 2 {
		t.Fatalf("%d project events", n)
	}
	if n := count(t, d, `SELECT count(*) FROM brief_revisions WHERE brief_id = ?`, b.ID); n != 2 {
		t.Fatalf("%d revisions", n)
	}
	var old string
	if err := d.R.QueryRow(`SELECT body FROM brief_revisions WHERE brief_id = ? AND revision = 1`, b.ID).Scan(&old); err != nil || old != "A tracker." {
		t.Fatalf("%q %v", old, err)
	}
	// The project itself is not changed by its brief.
	p, _ := d.RQ.GetProject(bg, f.Project.ID)
	if p.UpdatedAt != f.Project.UpdatedAt {
		t.Fatalf("project touched: %s", p.UpdatedAt)
	}
}

func TestSaveBriefStaleBaseConflicts(t *testing.T) {
	c, d, f := newFixture(t)
	if _, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "One.", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "Two, from agent A.", 1); err != nil {
		t.Fatal(err)
	}
	snap := snapshot(t, d)
	_, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "Two, from agent B.", 1)
	var bc *core.BriefConflict
	if !errors.As(err, &bc) {
		t.Fatalf("err = %v, want *core.BriefConflict", err)
	}
	if bc.Current.Revision != 2 || bc.Current.Body != "Two, from agent A." || !strings.Contains(bc.Error(), "VAQ") {
		t.Fatalf("%+v %q", bc.Current, bc.Error())
	}
	if _, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "Fresh.", 0); !errors.As(err, &bc) {
		t.Fatalf("create over a brief: %v", err)
	}
	if got := snapshot(t, d); !maps.Equal(got, snap) {
		t.Fatal("a stale save wrote")
	}
	_, err = c.SaveBrief(bg, f.Owner.ID, f.Other.ID, "Brief.", 3)
	fieldErr(t, err, "revision", "")
}

func TestSaveBriefUnchangedWritesNothing(t *testing.T) {
	c, d, f := newFixture(t)
	b, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "Same.", 0)
	if err != nil {
		t.Fatal(err)
	}
	snap := snapshot(t, d)
	got, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "Same.\n", 1)
	if err != nil || got.Revision != 1 || got.ID != b.ID {
		t.Fatalf("%+v %v", got, err)
	}
	if now := snapshot(t, d); !maps.Equal(now, snap) {
		t.Fatal("an unchanged save wrote")
	}
}

func TestSaveBriefRefusals(t *testing.T) {
	c, _, f := newFixture(t)
	_, err := c.SaveBrief(bg, f.Owner.ID, f.Project.ID, " \n", 0)
	fieldErr(t, err, "body", "Write the brief.")
	_, err = c.SaveBrief(bg, f.Owner.ID, f.Project.ID, strings.Repeat("é", 200001), 0)
	fieldErr(t, err, "body", "Keep the brief under 200,000 characters.")
	_, err = c.SaveBrief(bg, f.Owner.ID, f.Project.ID, "Brief.", -1)
	fieldErr(t, err, "revision", "")
	if _, err := c.SaveBrief(bg, f.Owner.ID, "nope", "Brief.", 0); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

// A project delete takes its brief and every revision with it.
func TestDeleteProjectRemovesBrief(t *testing.T) {
	c, d, f := newFixture(t)
	for _, s := range []struct {
		project string
		body    string
		base    int64
	}{{f.Project.ID, "One.", 0}, {f.Project.ID, "Two.", 1}, {f.Other.ID, "Elsewhere.", 0}} {
		if _, err := c.SaveBrief(bg, f.Owner.ID, s.project, s.body, s.base); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.DeleteProject(bg, f.Owner.ID, f.Project.ID, "VAQ"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM briefs`); n != 1 {
		t.Fatalf("briefs left: %d, want the other project's one", n)
	}
	if n := count(t, d, `SELECT count(*) FROM brief_revisions`); n != 1 {
		t.Fatalf("revisions left: %d", n)
	}
}
