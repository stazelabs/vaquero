package board_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
)

// A column stops at ColumnCap cards, its top ones, counting them all in
// Total; a done column keeps its newest within the week, in board order;
// the list is never capped (VAQ-367).
func TestBoardColumnsCapped(t *testing.T) {
	e := newEnv(t)
	for i := range board.ColumnCap + 5 {
		e.ticket(t, core.TicketInput{Title: fmt.Sprint("todo ", i+1)})
	}
	e.ticket(t, core.TicketInput{Title: "old done", StatusID: e.st["Done"].ID})
	e.now = t0.Add(8 * 24 * time.Hour)
	for i := range board.ColumnCap + 2 {
		e.now = e.now.Add(time.Minute)
		e.ticket(t, core.TicketInput{Title: fmt.Sprint("done ", i+1), StatusID: e.st["Done"].ID})
	}
	b := e.load(t, any_())
	todo, done := b.Active[0], b.Active[3]
	if got := titles(todo); len(got) != board.ColumnCap || got[0] != "todo 1" || got[board.ColumnCap-1] != "todo 20" || todo.Total != board.ColumnCap+5 || !todo.Capped() {
		t.Fatalf("todo: %v total %d", got, todo.Total)
	}
	if got := titles(done); len(got) != board.ColumnCap || got[0] != "done 3" || got[board.ColumnCap-1] != "done 22" || done.Total != board.ColumnCap+2 || done.Older != 1 {
		t.Fatalf("done: %v total %d older %d", got, done.Total, done.Older)
	}
	if ip := b.Active[1]; ip.Total != 0 || ip.Capped() {
		t.Fatalf("in progress: total %d", ip.Total)
	}
	list, _, err := board.LoadList(ctx, e.d.RQ, nil, e.p, e.owner, any_())
	if err != nil {
		t.Fatal(err)
	}
	if len(list[1].Cards) != board.ColumnCap+5 {
		t.Fatalf("the list caps %s: %d", list[1].Status.Name, len(list[1].Cards))
	}
}

// Core puts a card moved with a capped column's last shown card as before
// right after it, past the cut (VAQ-367); so the board, for a drop at a
// capped column's foot, sends that card as after instead (app.js,
// TestDragToFootOfCappedColumn).
func TestDropBelowCappedColumnLandsAfterLastShown(t *testing.T) {
	e := newEnv(t)
	for i := range board.ColumnCap + 3 {
		e.ticket(t, core.TicketInput{Title: fmt.Sprint("todo ", i+1)})
	}
	moved := e.ticket(t, core.TicketInput{Title: "moved", StatusID: e.st["In progress"].ID})
	last := e.load(t, any_()).Active[0].Cards[board.ColumnCap-1]
	lastTicket, _, err := e.c.ResolveTicket(ctx, e.d.RQ, core.TicketKey{Project: "VAQ", Number: 20})
	if err != nil || last.Key != "VAQ-20" {
		t.Fatalf("last shown %s: %v", last.Key, err)
	}
	if _, err := e.c.MoveTicket(ctx, e.owner.ID, moved.ID, e.st["Todo"].ID, lastTicket.ID, ""); err != nil {
		t.Fatal(err)
	}
	todo := e.load(t, any_()).Active[0]
	if got := titles(todo); got[board.ColumnCap-1] != "todo 20" || todo.Total != board.ColumnCap+4 {
		t.Fatalf("shown: %v", got)
	}
	list, _, err := board.LoadList(ctx, e.d.RQ, nil, e.p, e.owner, any_())
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(list[1]); got[board.ColumnCap-1] != "todo 20" || got[board.ColumnCap] != "moved" || got[board.ColumnCap+1] != "todo 21" {
		t.Fatalf("column: %v", got[board.ColumnCap-2:])
	}
}
