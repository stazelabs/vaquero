package db_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

// VAQ-226, AA-R11: the keys a page names are found through the projects'
// key and the (project, number) indexes, never a scan of tickets; a key a
// ticket had before it moved resolves to it with via_old set.
func TestListTicketsByKeysPlan(t *testing.T) {
	w := newWorld(t)
	q := generatedQuery(t, "gen/tickets.sql.go", "listTicketsByKeys")
	plan := explain(t, w, q, `["VAQ-1","VAQ-2"]`)
	for line := range strings.SplitSeq(plan, "\n") {
		if strings.Contains(line, "SCAN tickets") || strings.Contains(line, "SCAN ticket_old_keys") {
			t.Errorf("a scan in the plan:\n%s", plan)
		}
	}
	one := w.ticket(t, core.TicketInput{Title: "One"})
	rows, err := w.d.RQ.ListTicketsByKeys(t.Context(), `["VAQ-1","VAQ-9"]`)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Typed != "VAQ-1" || rows[0].Number != one.Number || rows[0].ViaOld != 0 {
		t.Fatalf("%+v", rows)
	}
}
