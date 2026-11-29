package handlers_test

import (
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// X-R16: a session's line 1 names its claimed ticket's unmerged run and
// links the run page.
func TestFocusWorkingNowShowsRun(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	in := ticket(t, e, p, core.TicketInput{Title: "In a run"})
	out := ticket(t, e, p, core.TicketInput{Title: "In none"})
	if _, err := e.Deps.Core.CreateRun(bg, e.Deps.Actor.ID, p.ID, core.RunInput{Name: "run-x", TicketIDs: []string{in.ID}}); err != nil {
		t.Fatal(err)
	}
	a := sessionAs(t, e, "has-run", core.SessionInput{})
	b := sessionAs(t, e, "no-run", core.SessionInput{})
	claimIn(t, e, a, in)
	claimIn(t, e, b, out)
	blocks, _ := sessionBlocks(e.Client().Get("/p/VAQ").Body)
	contains(t, blocks["has-run"], `data-session-run`, `href="/p/VAQ/runs/run-x"`, ">run-x<")
	lacks(t, blocks["no-run"], "data-session-run")
}
