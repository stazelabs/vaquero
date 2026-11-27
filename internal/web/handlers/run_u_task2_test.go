package handlers_test

import (
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-211: the button says how many rows the next press shows.
func TestListShowMoreSaysHowManyAreLeft(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	done := statusID(t, e, "Done")
	for i := range 51 {
		ticket(t, e, p, core.TicketInput{Title: fmt.Sprint("done ", i), StatusID: done})
	}
	m := showMore.FindStringSubmatch(e.Client().Get("/p/VAQ/list").Body)
	if m == nil || m[2] != "1" {
		t.Fatalf("51 done: %v, want Show 1 more", m)
	}
}

// VAQ-201: the workflow section says the gate is the owner's, as the
// repository section does.
func TestSettingsSaysWorkflowIsTheOwners(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	contains(t, e.Client().Get("/p/VAQ/settings").Body, "Only the owner turns the workflow on or off and changes the tier map.")
}
