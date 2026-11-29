package handlers_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
)

// VAQ-105, AC-R5: POST records an audit as the acting actor, GET answers the
// four kinds in order with days_since and runs_merged_since.
func TestAPIAudits(t *testing.T) {
	e, owner, tok, repo := runsWorld(t)
	var off atomic.Int64
	clock := func() time.Time { return time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC).Add(time.Duration(off.Load())) }
	e.Deps.Core.Now = clock
	e.Deps.Now = clock
	e.Rebuild()
	advance := func(d time.Duration) { off.Add(int64(d)) }
	bot := e.Client()
	bot.Agent = "builder"

	var never api.Audits
	decode(t, owner.API("GET", "/api/v1/projects/VAQ/audits", tok, nil).Body, &never)
	if len(never.Kinds) != 4 {
		t.Fatalf("%+v", never)
	}
	for i, k := range []string{"qa", "hygiene", "continuity", "docs"} {
		g := never.Kinds[i]
		if g.Kind != k || g.Last != nil || g.DaysSince != nil || g.RunsMergedSince != nil {
			t.Fatalf("%d: %+v", i, g)
		}
	}

	r := bot.API("POST", "/api/v1/projects/VAQ/audits", tok, map[string]any{"kind": "Hygiene", "commit": "ABCDEF1", "note": "swept", "tickets": []string{"vaq-1", "VAQ-1"}})
	var a api.Audit
	decode(t, r.Body, &a)
	if r.Status != 201 || a.ID == "" || a.Project != "VAQ" || a.Kind != "hygiene" || a.By != "builder" || a.Commit != "abcdef1" || a.Note != "swept" || len(a.Tickets) != 1 || a.Tickets[0] != "VAQ-1" || a.At == "" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	advance(48 * time.Hour)
	if r := owner.API("POST", "/api/v1/projects/VAQ/audits", tok, map[string]any{"kind": "qa"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// A run merges after the hygiene and qa audits; docs is recorded after it.
	advance(time.Hour)
	if r := owner.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-m"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var m api.Decision
	decode(t, owner.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": "run-m", "question": "Merge?"}).Body, &m)
	if r := owner.API("POST", "/api/v1/decisions/"+m.ID+"/answer", tok, map[string]any{"option": "Approve", "move_on": true}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	repo.Checkout("main")
	repo.Merge("run-m", "Merge run-m")
	if n, err := e.Deps.Core.FollowRuns(bg); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	advance(time.Hour)
	if r := owner.API("POST", "/api/v1/projects/VAQ/audits", tok, map[string]any{"kind": "docs"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	var got api.Audits
	decode(t, owner.API("GET", "/api/v1/projects/VAQ/audits", tok, nil).Body, &got)
	want := map[string][2]int{"qa": {0, 1}, "hygiene": {2, 1}, "docs": {0, 0}}
	for _, k := range got.Kinds {
		w, ok := want[k.Kind]
		if !ok {
			if k.Last != nil || k.DaysSince != nil {
				t.Fatalf("%s: %+v", k.Kind, k)
			}
			continue
		}
		if k.Last == nil || k.DaysSince == nil || k.RunsMergedSince == nil || *k.DaysSince != w[0] || *k.RunsMergedSince != w[1] {
			t.Fatalf("%s: %+v want %v", k.Kind, k, w)
		}
	}
	if got.Kinds[1].Last.By != "builder" || got.Kinds[1].Last.Tickets[0] != "VAQ-1" || got.History != nil {
		t.Fatalf("%+v", got.Kinds[1])
	}

	// A second hygiene record: ?kind adds the history, limit bounds it.
	if r := owner.API("POST", "/api/v1/projects/VAQ/audits", tok, map[string]any{"kind": "hygiene", "note": "again", "tickets": []string{"VAQ-1"}}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	got = api.Audits{}
	decode(t, owner.API("GET", "/api/v1/projects/VAQ/audits?kind=hygiene", tok, nil).Body, &got)
	if len(got.History) != 2 || got.History[0].Note != "again" || got.History[1].Note != "swept" || len(got.Kinds) != 4 {
		t.Fatalf("%+v", got)
	}
	// The latest record is also the history's first: both list its tickets.
	if l := got.Kinds[1].Last; l == nil || len(l.Tickets) != 1 || l.Tickets[0] != "VAQ-1" || len(got.History[0].Tickets) != 1 {
		t.Fatalf("last tickets with ?kind: %+v / %+v", got.Kinds[1].Last, got.History[0])
	}
	decode(t, owner.API("GET", "/api/v1/projects/VAQ/audits?kind=hygiene&limit=1", tok, nil).Body, &got)
	if len(got.History) != 1 || got.History[0].Note != "again" {
		t.Fatalf("limit: %+v", got)
	}

	// Refusals.
	refused(t, owner.API("GET", "/api/v1/projects/VAQ/audits?kind=nope", tok, nil), "kind", "Choose an audit kind: qa, hygiene, continuity or docs.")
	refused(t, owner.API("GET", "/api/v1/projects/VAQ/audits?kind=qa&limit=0", tok, nil), "limit", "limit is a number from 1 to 100.")
	refused(t, owner.API("GET", "/api/v1/projects/VAQ/audits?limit=101", tok, nil), "limit", "limit is a number from 1 to 100.")
	refused(t, owner.API("POST", "/api/v1/projects/VAQ/audits", tok, map[string]any{"kind": "lint"}), "kind", "Choose an audit kind: qa, hygiene, continuity or docs.")
	refused(t, owner.API("POST", "/api/v1/projects/VAQ/audits", tok, map[string]any{"kind": "qa", "commit": "xyz"}), "commit", "A commit is 7 to 64 hexadecimal characters.")
	refused(t, owner.API("POST", "/api/v1/projects/VAQ/audits", tok, map[string]any{"kind": "qa", "tickets": []string{"VAQ-99"}}), "tickets", "No ticket VAQ-99.")
	if r := owner.API("GET", "/api/v1/projects/NOPE/audits", tok, nil); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}

	// Recording works with the workflow on, and a ticket moved away shows its key now.
	on := true
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, mustProject(t, e).ID, core.ProjectPatch{Workflow: &on}); err != nil {
		t.Fatal(err)
	}
	if r := bot.API("POST", "/api/v1/projects/VAQ/audits", tok, map[string]any{"kind": "continuity", "tickets": []string{"VAQ-1"}}); r.Status != 201 {
		t.Fatalf("workflow on: %d %s", r.Status, r.Body)
	}
}
