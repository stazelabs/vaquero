package search_test

import (
	"context"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/search"
)

func makeTickets(t *testing.T, c *core.Core, by, pid string, titles ...string) []gen.Ticket {
	t.Helper()
	var out []gen.Ticket
	for _, ti := range titles {
		tk, err := c.CreateTicket(context.Background(), by, pid, core.TicketInput{Title: ti, Body: "body of " + ti})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tk)
	}
	return out
}

func TestRunFindsByKey(t *testing.T) {
	c, d, by, pid := setup(t)
	makeTickets(t, c, by, pid, "one", "two", "three")
	for _, q := range []string{"VAQ-2", "vaq-2", "vaq-002", "  Vaq-2 "} {
		res, err := search.Run(context.Background(), d.R, q, 50)
		if err != nil || len(res.Hits) == 0 || res.Hits[0].Key != "VAQ-2" || res.Total != 1 {
			t.Errorf("%q: %s total %d %v", q, keys(res.Hits), res.Total, err)
		}
		if len(res.Hits) > 0 {
			if plain, _ := snippetText(res.Hits[0]); plain != "body of two" || res.Hits[0].ProjectKey != "VAQ" || res.Hits[0].Title != "two" {
				t.Errorf("%q: hit %+v", q, res.Hits[0])
			}
		}
	}
}

func TestRunFindsByOldKey(t *testing.T) {
	c, d, by, pid := setup(t)
	ctx := context.Background()
	other, err := c.CreateProject(ctx, by, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	tks := makeTickets(t, c, by, pid, "one", "two")
	if _, err := c.MoveTicketToProject(ctx, by, tks[1].ID, other.ID, 0); err != nil {
		t.Fatal(err)
	}
	res, err := search.Run(ctx, d.R, "vaq-2", 50)
	if err != nil || keys(res.Hits) != "OTH-1" || res.Total != 1 {
		t.Fatalf("%s total %d %v", keys(res.Hits), res.Total, err)
	}
}

func TestRunBareNumber(t *testing.T) {
	c, d, by, pid := setup(t)
	ctx := context.Background()
	zed, _ := c.CreateProject(ctx, by, core.ProjectInput{Key: "ZED", Name: "Zed"})
	arc, _ := c.CreateProject(ctx, by, core.ProjectInput{Key: "ARC", Name: "Arc"})
	makeTickets(t, c, by, zed.ID, "z1", "z2")
	makeTickets(t, c, by, pid, "v1", "v2")
	makeTickets(t, c, by, arc.ID, "a1", "a2")
	if err := c.SetProjectArchived(ctx, by, arc.ID, true); err != nil {
		t.Fatal(err)
	}
	res, err := search.Run(ctx, d.R, "2", 50)
	if err != nil || keys(res.Hits) != "VAQ-2,ZED-2" || res.Total != 2 {
		t.Fatalf("%s total %d %v", keys(res.Hits), res.Total, err)
	}
	// An explicit key finds the archived project's ticket, as a URL does.
	res, _ = search.Run(ctx, d.R, "ARC-2", 50)
	if keys(res.Hits) != "ARC-2" {
		t.Fatalf("archived: %s", keys(res.Hits))
	}
}

func TestRunUnknownKeySearchesText(t *testing.T) {
	c, d, by, pid := setup(t)
	makeTickets(t, c, by, pid, "ZZZ 9 widget", "other")
	for _, q := range []string{"ZZZ-9", "VAQ-99"} {
		res, err := search.Run(context.Background(), d.R, q, 50)
		want := map[string]string{"ZZZ-9": "VAQ-1", "VAQ-99": ""}[q]
		if err != nil || keys(res.Hits) != want || res.Total != len(res.Hits) {
			t.Errorf("%q: %s total %d %v", q, keys(res.Hits), res.Total, err)
		}
	}
}

func TestRunKeyHitCountedOnce(t *testing.T) {
	c, d, by, pid := setup(t)
	ctx := context.Background()
	makeTickets(t, c, by, pid, "first VAQ-2 mention", "VAQ-2 itself 2", "third 2")
	res, err := search.Run(ctx, d.R, "VAQ-2", 50)
	if err != nil || len(res.Hits) == 0 || res.Hits[0].Key != "VAQ-2" {
		t.Fatalf("%s %v", keys(res.Hits), err)
	}
	n := 0
	for _, h := range res.Hits {
		if h.Key == "VAQ-2" {
			n++
		}
	}
	if n != 1 || res.Total != len(res.Hits) {
		t.Fatalf("%s total %d", keys(res.Hits), res.Total)
	}
	// Bare number: tickets whose text holds 2 too.
	res, _ = search.Run(ctx, d.R, "2", 50)
	if res.Hits[0].Key != "VAQ-2" || res.Total != len(res.Hits) {
		t.Fatalf("%s total %d", keys(res.Hits), res.Total)
	}
	// The limit holds with a key hit on top.
	res, _ = search.Run(ctx, d.R, "2", 2)
	if len(res.Hits) != 2 || res.Hits[0].Key != "VAQ-2" || res.Total != 3 {
		t.Fatalf("%s total %d", keys(res.Hits), res.Total)
	}
}
