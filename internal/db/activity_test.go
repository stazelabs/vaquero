package db_test

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// rawEvent is an events row as the oracle reads it.
type rawEvent struct {
	seq                      int64
	at, actor, kind, project string
	ticket                   string
	actorKind                string
}

func insertEvent(t testing.TB, w *sql.DB, at time.Time, actor, kind, project, ticket string) int64 {
	t.Helper()
	res, err := w.Exec(`INSERT INTO events (at, actor_id, kind, project_id, ticket_id, payload, meta) VALUES (?, ?, ?, ?, ?, '{}', '{}')`,
		timefmt.Format(at), actor, kind, nullIf(project), nullIf(ticket))
	if err != nil {
		t.Fatal(err)
	}
	seq, _ := res.LastInsertId()
	return seq
}

func nullIf(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func allEvents(t *testing.T, d *sql.DB) []rawEvent {
	t.Helper()
	rows, err := d.Query(`SELECT e.seq, e.at, e.actor_id, e.kind, coalesce(e.project_id, ''), coalesce(e.ticket_id, ''), a.kind
		FROM events e JOIN actors a ON a.id = e.actor_id ORDER BY e.seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []rawEvent
	for rows.Next() {
		var r rawEvent
		if err := rows.Scan(&r.seq, &r.at, &r.actor, &r.kind, &r.project, &r.ticket, &r.actorKind); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// oracle is the filter written the obvious way, over every event, newest
// first (the ticket filter is checked apart).
func oracle(all []rawEvent, f appdb.EventFilter) []int64 {
	var out []int64
	for _, e := range slices.Backward(all) {
		switch {
		case f.ProjectID != "" && e.project != f.ProjectID:
		case f.ActorID != "" && e.actor != f.ActorID:
		case f.Agents && e.actorKind != "agent":
		case f.People && e.actorKind != "human":
		case len(f.Kinds) == 0 && e.kind == core.EvTicketReordered:
		case len(f.Kinds) > 0 && !slices.Contains(f.Kinds, e.kind):
		case f.From != "" && e.at < f.From:
		case f.To != "" && e.at >= f.To:
		case f.Before != 0 && e.seq >= f.Before:
		case f.After != 0 && e.seq <= f.After:
		default:
			out = append(out, e.seq)
		}
	}
	return out
}

type actWorld struct {
	world
	claude, codex gen.Actor
	other         gen.Project
	t1, t2        gen.Ticket
}

func newActWorld(t testing.TB) actWorld {
	t.Helper()
	w := newWorld(t)
	a := actWorld{world: w}
	var err error
	if a.claude, err = w.c.EnsureAgent(ctx, w.owner.ID, "claude"); err != nil {
		t.Fatal(err)
	}
	if a.codex, err = w.c.EnsureAgent(ctx, w.owner.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	if a.other, err = w.c.CreateProject(ctx, w.owner.ID, core.ProjectInput{Key: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	a.t1 = w.ticket(t, core.TicketInput{Title: "One"})
	a.t2 = w.ticket(t, core.TicketInput{Title: "Two"})
	if _, err := w.c.AddComment(ctx, a.claude.ID, a.t1.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.c.Claim(ctx, a.claude.ID, a.t1.ID, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := w.c.AddComment(ctx, w.owner.ID, a.t2.ID, "yo"); err != nil {
		t.Fatal(err)
	}
	// Volume, by direct inserts, in both projects, with reorders.
	base := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	kinds := []string{core.EvTicketUpdated, core.EvTicketReordered, core.EvCommentCreated, core.EvWorkLogged, core.EvTicketClaimed, core.EvRunCreated}
	actors := []string{w.owner.ID, a.claude.ID, a.codex.ID, a.claude.ID}
	for i := range 40 {
		p := w.p.ID
		if i%3 == 0 {
			p = a.other.ID
		}
		insertEvent(t, w.d.W, base.Add(time.Duration(i)*time.Minute), actors[i%len(actors)], kinds[i%len(kinds)], p, "")
	}
	return a
}

func (a actWorld) seqs(t testing.TB, f appdb.EventFilter) ([]int64, bool) {
	t.Helper()
	rows, more, err := appdb.ListEventsFiltered(ctx, a.d.R, f)
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, r := range rows {
		out = append(out, r.Seq)
	}
	return out, more
}

func TestEventFilter(t *testing.T) {
	a := newActWorld(t)
	all := allEvents(t, a.d.W)
	reorders, _ := core.KindGroupFor("reorders")
	claims, _ := core.KindGroupFor("claims")
	comments, _ := core.KindGroupFor("comments")
	cases := map[string]appdb.EventFilter{
		"none":             {},
		"project":          {ProjectID: a.p.ID},
		"other":            {ProjectID: a.other.ID},
		"people":           {People: true},
		"agents":           {Agents: true},
		"one agent":        {ActorID: a.codex.ID},
		"kind":             {Kinds: claims.Kinds},
		"two groups":       {Kinds: append(slices.Clone(claims.Kinds), comments.Kinds...)},
		"reorders":         {Kinds: reorders.Kinds},
		"project+who+kind": {ProjectID: a.p.ID, Agents: true, Kinds: comments.Kinds},
		"dates":            {From: timefmt.Format(time.Date(2026, 11, 18, 12, 10, 0, 0, time.UTC)), To: timefmt.Format(time.Date(2026, 11, 18, 12, 30, 0, 0, time.UTC))},
	}
	const limit = 7
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			want := oracle(all, f)
			if len(want) == 0 {
				t.Fatal("the case matches nothing")
			}
			// Walk the whole history by Before (newest first), then by After
			// (oldest first read, newest first shown, and oldest first).
			for _, oldest := range []bool{false, true} {
				var got []int64
				g := f
				g.Limit = limit
				g.Oldest = oldest
				for range 100 {
					rows, more := a.seqs(t, g)
					if len(rows) == 0 {
						break
					}
					got = append(got, rows...)
					if oldest {
						if !slices.IsSorted(rows) {
							t.Fatalf("oldest page not ascending: %v", rows)
						}
						g.After = rows[len(rows)-1]
						g.Before = 0
					} else {
						if !slices.IsSortedFunc(rows, func(x, y int64) int { return int(y - x) }) {
							t.Fatalf("newest page not descending: %v", rows)
						}
						g.Before = rows[len(rows)-1]
						g.After = 0
					}
					if !more {
						break
					}
				}
				exp := slices.Clone(want)
				if oldest {
					slices.Reverse(exp)
				}
				if !slices.Equal(got, exp) {
					t.Fatalf("oldest=%v: walked %v, want %v", oldest, got, exp)
				}
			}
			// The other pairing: Before in oldest order and After in newest
			// order give the page next to the bound, in the order asked.
			mid := want[len(want)/2]
			g := f
			g.Limit = 3
			g.Before = mid
			wantBelow := oracle(all, g)
			rows, more := a.seqs(t, g)
			if !slices.Equal(rows, wantBelow[:min(3, len(wantBelow))]) || more != (len(wantBelow) > 3) {
				t.Errorf("before %d: %v more=%v, want %v", mid, rows, more, wantBelow)
			}
			g.Before, g.After = 0, mid
			wantAbove := oracle(all, g) // newest first
			rows, more = a.seqs(t, g)
			nearest := wantAbove[max(0, len(wantAbove)-3):]
			if !slices.Equal(rows, nearest) || more != (len(wantAbove) > 3) {
				t.Errorf("after %d: %v more=%v, want %v", mid, rows, more, nearest)
			}
		})
	}
}

func TestEventFilterMore(t *testing.T) {
	a := newActWorld(t)
	n := len(oracle(allEvents(t, a.d.W), appdb.EventFilter{}))
	for _, c := range []struct {
		limit int
		more  bool
	}{{n - 1, true}, {n, false}, {n + 1, false}} {
		rows, more := a.seqs(t, appdb.EventFilter{Limit: c.limit})
		if more != c.more || len(rows) != min(c.limit, n) {
			t.Errorf("limit %d of %d: %d rows, more=%v", c.limit, n, len(rows), more)
		}
	}
	if _, _, err := appdb.ListEventsFiltered(ctx, a.d.R, appdb.EventFilter{Limit: 5, Before: 4, After: 2}); err == nil {
		t.Error("before and after together are allowed")
	}
}

func TestEventFilterTicket(t *testing.T) {
	a := newActWorld(t)
	for _, tk := range []gen.Ticket{a.t1, a.t2} {
		want, err := a.d.RQ.ListTicketEvents(ctx, sql.NullString{String: tk.ID, Valid: true})
		if err != nil {
			t.Fatal(err)
		}
		var ws []int64
		for _, e := range want {
			ws = append(ws, e.Seq)
		}
		got, more := a.seqs(t, appdb.EventFilter{TicketID: tk.ID, Kinds: allKinds(), Limit: 100})
		if more || !slices.Equal(got, ws) {
			t.Errorf("%s: %v, want %v", tk.ID, got, ws)
		}
	}
	got, _ := a.seqs(t, appdb.EventFilter{TicketID: a.t1.ID, Kinds: []string{core.EvCommentCreated}, Limit: 100})
	if len(got) != 1 {
		t.Errorf("ticket + kind: %v", got)
	}
	got, _ = a.seqs(t, appdb.EventFilter{TicketID: a.t1.ID, Kinds: allKinds(), Agents: true, Limit: 100})
	if len(got) != 2 { // claclaude's comment and claim
		t.Errorf("ticket + agents: %v", got)
	}
}

func allKinds() []string { return core.EventKinds() }

// A row carries what ListEvents does, and its actor's kind.
func TestEventFilterRows(t *testing.T) {
	a := newActWorld(t)
	rows, _, err := appdb.ListEventsFiltered(ctx, a.d.R, appdb.EventFilter{TicketID: a.t1.ID, Kinds: []string{core.EvCommentCreated}, Limit: 5})
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	r := rows[0]
	if r.ActorKind != "agent" || r.ActorName != "claude" || r.ProjectKey != "VAQ" || r.TicketTitle != "One" || r.TicketNumber != a.t1.Number || r.TicketProjectKey != "VAQ" {
		t.Errorf("%+v", r)
	}
}

// Ruling X-R12: from and to are UTC days; the bounds are exact, and an
// event whose at runs backwards against seq is in its day, still in seq order.
func TestEventFilterDates(t *testing.T) {
	a := newActWorld(t)
	day := func(d int) time.Time { return time.Date(2026, 3, d, 0, 0, 0, 0, time.UTC) }
	ms := time.Millisecond
	// seq order: 10th 12:00, 9th 23:59:59.999 (backwards), 10th 00:00:00.000,
	// 11th 00:00:00.000 (the end of the 10th), 10th 23:59:59.999.
	s1 := insertEvent(t, a.d.W, day(10).Add(12*time.Hour), a.owner.ID, core.EvTicketUpdated, a.p.ID, "")
	s2 := insertEvent(t, a.d.W, day(10).Add(-ms), a.owner.ID, core.EvTicketUpdated, a.p.ID, "")
	s3 := insertEvent(t, a.d.W, day(10), a.owner.ID, core.EvTicketUpdated, a.p.ID, "")
	s4 := insertEvent(t, a.d.W, day(11), a.owner.ID, core.EvTicketUpdated, a.p.ID, "")
	s5 := insertEvent(t, a.d.W, day(11).Add(-ms), a.owner.ID, core.EvTicketUpdated, a.p.ID, "")
	f := appdb.EventFilter{From: timefmt.Format(day(10)), To: timefmt.Format(day(11)), Limit: 50, Oldest: true}
	got, _ := a.seqs(t, f)
	if want := []int64{s1, s3, s5}; !slices.Equal(got, want) {
		t.Errorf("the 10th: %v, want %v", got, want)
	}
	f.From, f.To = timefmt.Format(day(11)), timefmt.Format(day(12))
	if got, _ = a.seqs(t, f); !slices.Equal(got, []int64{s4}) {
		t.Errorf("the 11th: %v, want %v", got, []int64{s4})
	}
	f.From, f.To = "", timefmt.Format(day(10))
	f.Oldest = false
	got, _ = a.seqs(t, f)
	if !slices.Contains(got, s2) || slices.Contains(got, s3) {
		t.Errorf("before the 10th: %v", got)
	}
}

// Review focus 5: every filter alone, project + who + kind, ticket + kind
// and from + to plan without a full scan of events.
func TestEventFilterNoScan(t *testing.T) {
	a := newActWorld(t)
	claims, _ := core.KindGroupFor("claims")
	cases := map[string]appdb.EventFilter{
		"project":          {ProjectID: a.p.ID},
		"people":           {People: true},
		"agents":           {Agents: true},
		"one agent":        {ActorID: a.claude.ID},
		"kind":             {Kinds: claims.Kinds},
		"ticket":           {TicketID: a.t1.ID},
		"dates":            {From: "2026-11-18T00:00:00.000Z", To: "2026-11-19T00:00:00.000Z"},
		"project+who+kind": {ProjectID: a.p.ID, Agents: true, Kinds: claims.Kinds},
		"ticket+kind":      {TicketID: a.t1.ID, Kinds: claims.Kinds},
		"before":           {ProjectID: a.p.ID, Before: 50},
	}
	for name, f := range cases {
		for _, oldest := range []bool{false, true} {
			f.Limit, f.Oldest = 100, oldest
			q, args := appdb.ActivityPlanSQL(t, f)
			rows, err := a.d.W.Query("EXPLAIN QUERY PLAN "+q, args...)
			if err != nil {
				t.Fatal(name, err)
			}
			var plan []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			rows.Close()
			all := strings.Join(plan, "\n")
			if scansEvents.MatchString(all) {
				t.Errorf("%s (oldest=%v) scans events:\n%s", name, oldest, all)
			}
			if testing.Verbose() {
				fmt.Printf("%s oldest=%v:\n%s\n", name, oldest, all)
			}
		}
	}
}
