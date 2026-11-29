package handlers_test

import (
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-252: the newest entry's line carries no Markdown marks.
func TestTicketPageWorkLogFirstLine(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Logged"})
	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddWorkLog(bg, agent.ID, tk.ID, "**done** the step"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, tk.ID, "A question"); err != nil {
		t.Fatal(err)
	}
	comments := panel(t, e.Client().Get("/t/VAQ-1").Body, "comments")
	latest, question := indexOf(comments, "data-latest-work"), indexOf(comments, "A question")
	if latest < 0 || question < 0 {
		t.Fatal("no latest line")
	}
	line := comments[latest:question]
	contains(t, line, "done the step")
	lacks(t, line, "**", "<strong>")
}

// VAQ-252: Working now's line 2 shows the newest work log entry without its
// Markdown marks.
func TestFocusNowLineStripped(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Being built"})
	s := sessionAs(t, e, "work", core.SessionInput{Branch: "b"})
	claimIn(t, e, s, tk)
	*at = at.Add(time.Minute)
	if _, err := e.Deps.Core.AddWorkLog(core.WithOrigin(bg, core.Origin{SessionID: s.ID}), s.ActorID, tk.ID, "**done** the step"); err != nil {
		t.Fatal(err)
	}
	blocks, _ := sessionBlocks(e.Client().Get("/p/VAQ").Body)
	block, ok := blocks["work"]
	if !ok {
		t.Fatal("no Working now block")
	}
	contains(t, block, "done the step")
	lacks(t, block, "**")
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
