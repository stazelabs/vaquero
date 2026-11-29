package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// AC-R5: the audits read is a fixed number of queries, whatever the
// number of records.
func TestAPIAuditsBatched(t *testing.T) {
	count := func(n int) int {
		db := dbtest.New(t)
		now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time { now = now.Add(time.Second); return now }
		c := core.New(db.W, clock)
		ctx := context.Background()
		owner, err := c.EnsureOwner(ctx)
		if err != nil {
			t.Fatal(err)
		}
		p, err := c.CreateProject(ctx, owner.ID, core.ProjectInput{Key: "VAQ", Name: "VAQ"})
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for i := range 5 {
			tk, err := c.CreateTicket(ctx, owner.ID, p.ID, core.TicketInput{Title: fmt.Sprintf("T%d", i)})
			if err != nil {
				t.Fatal(err)
			}
			keys = append(keys, fmt.Sprintf("VAQ-%d", tk.Number))
		}
		for i := range n {
			if _, err := c.RecordAudit(ctx, owner.ID, p.ID, core.AuditInput{Kind: core.AuditKinds[i%4], Tickets: keys}); err != nil {
				t.Fatal(err)
			}
		}
		cdb := &countingDB{DBTX: db.R}
		d := Deps{R: gen.New(cdb), Logger: slog.New(slog.DiscardHandler), Now: clock}
		r := chi.NewRouter()
		r.Get("/projects/{key}/audits", APIAudits(d))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/projects/VAQ/audits", nil))
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var out api.Audits
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Kinds) != 4 || (len(out.Kinds[0].Last.Tickets) != 5) {
			t.Fatalf("%+v", out)
		}
		return cdb.n
	}
	few, many := count(4), count(50)
	// The project, the latest per kind, the filed tickets and one count
	// for each of the four kinds.
	if few != many || many != 7 {
		t.Fatalf("%d queries for 4 records, %d for 50, want 7", few, many)
	}
}
