package board_test

import (
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// Each card carries its criteria count (VAQ-331): met or waived of all,
// nil for a ticket with none; the counts are one read however many cards.
func TestBoardCriteriaOneQuery(t *testing.T) {
	count := func(n int) (int, board.Board) {
		e := newEnv(t)
		e.ticket(t, core.TicketInput{Title: "Plain"})
		for i := range n {
			tk := e.ticket(t, core.TicketInput{Title: fmt.Sprintf("T%d", i), Body: "## Acceptance criteria\n\n- One\n- Two\n"})
			if i%2 == 0 {
				if _, err := e.c.SetCriterion(ctx, e.owner.ID, tk.ID, 1, core.CriterionMet, nil, "By hand."); err != nil {
					t.Fatal(err)
				}
			}
		}
		cdb := &countingDB{DBTX: e.d.R}
		b, err := board.Load(ctx, gen.New(cdb), nil, e.p, e.owner, board.Filter{}, e.now)
		if err != nil {
			t.Fatal(err)
		}
		return cdb.n, b
	}
	few, _ := count(5)
	many, b := count(50)
	if few != many {
		t.Fatalf("%d queries for 5 cards, %d for 50", few, many)
	}
	seen := 0
	for _, col := range b.Active {
		for _, k := range col.Cards {
			switch {
			case k.Title == "Plain":
				if k.Criteria != nil {
					t.Errorf("plain card: %+v", k.Criteria)
				}
			case k.Criteria == nil || k.Criteria.Total != 2:
				t.Errorf("%s: %+v", k.Title, k.Criteria)
			default:
				seen++
				var i int
				fmt.Sscanf(k.Title, "T%d", &i)
				if want := int64(1 - i%2); k.Criteria.Done != want {
					t.Errorf("%s: done %d, want %d", k.Title, k.Criteria.Done, want)
				}
			}
		}
	}
	// Todo shows ColumnCap cards (VAQ-367), Plain among them.
	if seen != board.ColumnCap-1 {
		t.Fatalf("%d cards with criteria, want %d", seen, board.ColumnCap-1)
	}
}
