package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

// VAQ-182, V-R11: each session's newest work.logged event is joined to its
// entry, by the session's id through events_session; a session with none
// has no row, and other kinds of event don't count.
func TestListSessionLastWorkLog(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	claude, err := w.c.EnsureAgent(ctx, w.owner.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	tk := w.ticket(t, core.TicketInput{Title: "One"})
	start := func() (string, context.Context) {
		t.Helper()
		s, err := w.c.StartSession(ctx, claude.ID, core.SessionInput{})
		if err != nil {
			t.Fatal(err)
		}
		return s.Session.ID, core.WithOrigin(ctx, core.Origin{Surface: core.SurfaceMCP, Session: s.Session.Name, SessionID: s.Session.ID})
	}
	a, actx := start()
	b, bctx := start()
	none, _ := start()
	log := func(c context.Context, body string) {
		t.Helper()
		if _, err := w.c.AddWorkLog(c, claude.ID, tk.ID, body); err != nil {
			t.Fatal(err)
		}
	}
	log(actx, "a1")
	log(bctx, "b1")
	log(actx, "a2")
	log(bctx, "b2")
	// A later comment in a is not a work entry.
	if _, err := w.c.AddComment(actx, claude.ID, tk.ID, "later"); err != nil {
		t.Fatal(err)
	}
	rows, err := w.d.RQ.ListSessionLastWorkLog(ctx, []string{a, b, none})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.SessionID] = r.Body
		if r.At == "" {
			t.Errorf("row %+v", r)
		}
	}
	if len(got) != 2 || got[a] != "a2" || got[b] != "b2" {
		t.Fatalf("last entries %v", got)
	}

	q := strings.Replace(generatedQuery(t, "gen/worklog.sql.go", "listSessionLastWorkLog"), "/*SLICE:ids*/?", "?,?", 1)
	plan := explain(t, w, q, a, b)
	t.Logf("plan:\n%s", plan)
	if !strings.Contains(plan, "USING INDEX events_session (<expr>=?)") {
		t.Errorf("not looked up in events_session:\n%s", plan)
	}
	if bareEvents.MatchString(plan) {
		t.Errorf("walks or scans events:\n%s", plan)
	}
}
