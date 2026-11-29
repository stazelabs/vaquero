package board_test

import (
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// AB-R7: a list over several projects reads a fixed number of queries per
// project (statuses, tickets, tags), never one per ticket or status.
func TestLoadSpanningReads(t *testing.T) {
	count := func(projects int) int {
		e := newEnv(t)
		var ps []gen.Project
		for i := range projects {
			p, err := e.c.CreateProject(ctx, e.owner.ID, core.ProjectInput{Key: fmt.Sprintf("P%d", i), Name: fmt.Sprintf("Project %d", i)})
			if err != nil {
				t.Fatal(err)
			}
			for j := range 3 {
				if _, err := e.c.CreateTicket(ctx, e.owner.ID, p.ID, core.TicketInput{Title: fmt.Sprintf("t%d", j)}); err != nil {
					t.Fatal(err)
				}
			}
			ps = append(ps, p)
		}
		cdb := &countingDB{DBTX: e.d.R}
		cards, tags, err := board.LoadSpanning(ctx, gen.New(cdb), nil, ps, e.owner, board.Filter{Priority: -1})
		if err != nil {
			t.Fatal(err)
		}
		if len(cards) != 3*projects || len(tags) != 0 {
			t.Fatalf("%d cards, %v tags", len(cards), tags)
		}
		for _, c := range cards {
			if !c.Spanning || c.ProjectKey == "" {
				t.Fatalf("card %+v", c)
			}
		}
		return cdb.n
	}
	two, five := count(2), count(5)
	if five-two != 3*3 {
		t.Fatalf("%d queries for 2 projects, %d for 5: want 3 more per project", two, five)
	}
}
