package db_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

// VAQ-233: a session's last event is found by its id, never its name, so
// a new session that took an ended one's name never shows the ended one's
// events; the read goes through events_session.
func TestLastEventByIDNotName(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	claude, err := w.c.EnsureAgent(ctx, w.owner.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	t1 := w.ticket(t, core.TicketInput{Title: "One"})
	t2 := w.ticket(t, core.TicketInput{Title: "Two"})
	start := func() string {
		t.Helper()
		s, err := w.c.StartSession(ctx, claude.ID, core.SessionInput{})
		if err != nil {
			t.Fatal(err)
		}
		return s.Session.ID
	}
	in := func(id, ticket string) {
		t.Helper()
		s, err := w.d.RQ.GetSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		sctx := core.WithOrigin(ctx, core.Origin{Surface: core.SurfaceMCP, Session: s.Name, SessionID: s.ID})
		if _, err := w.c.AddComment(sctx, claude.ID, ticket, "Working on it."); err != nil {
			t.Fatal(err)
		}
	}
	old := start()
	in(old, t1.ID)
	if err := w.c.EndSession(ctx, claude.ID, old); err != nil {
		t.Fatal(err)
	}
	now := start()
	quiet := start()
	// Before it does anything, the new claude has no last event: the ended
	// claude's is not its.
	if rows, err := w.d.RQ.ListSessionLastEvents(ctx, []string{now}); err != nil || len(rows) != 0 {
		t.Fatalf("new session's last events %+v %v", rows, err)
	}
	in(now, t2.ID)
	// The ended session's later events (none) and the new one's are apart,
	// though both are called claude.
	rows, err := w.d.RQ.ListSessionLastEvents(ctx, []string{old, now, quiet})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.SessionID] = r.Kind + " " + r.TicketKey
		if r.Seq == 0 || r.At == "" {
			t.Errorf("row %+v", r)
		}
	}
	if len(got) != 2 || got[old] != core.EvCommentCreated+" VAQ-1" || got[now] != core.EvCommentCreated+" VAQ-2" {
		t.Fatalf("last events %v", got)
	}

	// The query sqlc generated, with its slice expanded to two ids, reads
	// each session's newest event through events_session and never walks
	// or scans events.
	q := strings.Replace(generatedQuery(t, "gen/sessions.sql.go", "listSessionLastEvents"), "/*SLICE:ids*/?", "?,?", 1)
	plan := explain(t, w, q, now, quiet)
	t.Logf("plan:\n%s", plan)
	// Looked up by the id, not a walk of the whole index.
	if !strings.Contains(plan, "USING INDEX events_session (<expr>=?)") {
		t.Errorf("not looked up in events_session:\n%s", plan)
	}
	if bareEvents.MatchString(plan) {
		t.Errorf("walks or scans events:\n%s", plan)
	}
}

// bareEvents is a plan line that reads events without an index: a SCAN of
// it, or a bare SEARCH (MAX(seq) walking down by rowid from the newest).
var bareEvents = regexp.MustCompile(`(?m)\b(SCAN|SEARCH) (e|x|events)$`)

// generatedQuery is the text of a query constant in a generated file, so a
// plan test reads the query that runs, never a hand copy.
func generatedQuery(t *testing.T, file, name string) string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(raw), "const "+name+" = `")
	if !ok {
		t.Fatalf("no %s in %s", name, file)
	}
	q, _, ok := strings.Cut(rest, "`")
	if !ok {
		t.Fatalf("%s isn't closed", name)
	}
	return q
}

func explain(t *testing.T, w world, q string, args ...any) string {
	t.Helper()
	rows, err := w.d.R.Query("EXPLAIN QUERY PLAN "+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	return strings.Join(plan, "\n")
}
