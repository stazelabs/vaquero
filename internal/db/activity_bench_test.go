package db_test

import (
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// BenchmarkEventFilter is the desk benchmark of ruling W-R10, not a gate:
// 100,000 events, about 97% by one agent and a fifth of them claims, the
// first page of each filter and of project + who + kind. Run it with
// go test ./internal/db -run '^$' -bench EventFilter.
func BenchmarkEventFilter(b *testing.B) {
	t := b
	a := newActWorld(t)
	tx, err := a.d.W.Begin()
	if err != nil {
		b.Fatal(err)
	}
	st, err := tx.Prepare(`INSERT INTO events (at, actor_id, kind, project_id, payload, meta) VALUES (?, ?, ?, ?, '{}', '{}')`)
	if err != nil {
		b.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	kinds := []string{core.EvTicketClaimed, core.EvWorkLogged, core.EvCommentCreated, core.EvTicketUpdated, core.EvTicketReordered}
	for i := range 100000 {
		actor := a.claude.ID
		if i%33 == 0 {
			actor = a.owner.ID
		}
		kind := kinds[i%5] // a fifth are claims
		p := a.p.ID
		if i%4 == 0 {
			p = a.other.ID
		}
		if _, err := st.Exec(timefmt.Format(base.Add(time.Duration(i)*time.Minute)), actor, kind, p); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	if _, err := a.d.W.Exec("ANALYZE"); err != nil {
		b.Fatal(err)
	}
	claims, _ := core.KindGroupFor("claims")
	cases := []struct {
		name string
		f    appdb.EventFilter
	}{
		{"none", appdb.EventFilter{}},
		{"project", appdb.EventFilter{ProjectID: a.p.ID}},
		{"people", appdb.EventFilter{People: true}},
		{"agents", appdb.EventFilter{Agents: true}},
		{"agent", appdb.EventFilter{ActorID: a.claude.ID}},
		{"kind", appdb.EventFilter{Kinds: claims.Kinds}},
		{"dates", appdb.EventFilter{From: timefmt.Format(base.AddDate(0, 0, 30)), To: timefmt.Format(base.AddDate(0, 0, 31))}},
		{"project+who+kind", appdb.EventFilter{ProjectID: a.p.ID, People: true, Kinds: claims.Kinds}},
		{"project+agents+kind", appdb.EventFilter{ProjectID: a.p.ID, Agents: true, Kinds: claims.Kinds}},
	}
	for _, c := range cases {
		c.f.Limit = 100
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				if _, _, err := appdb.ListEventsFiltered(ctx, a.d.R, c.f); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
