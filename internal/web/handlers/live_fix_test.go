package handlers_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// A refresh draws each session's last event inline, so it never blanks and
// costs no request; only a session on a branch can have a commit to fetch
// (round 1, item 2). Focus gets the same.
func TestSessionLastIsInline(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Worked"})
	s := nowSession(t, e, "work")
	if _, err := e.Deps.Core.Claim(core.WithOrigin(bg, core.Origin{SessionID: s.ID}), s.ActorID, tk.ID, 0); err != nil {
		t.Fatal(err)
	}
	branch := "feature"
	nowTouch(t, e, s, core.SessionState{Branch: &branch})
	*at = at.Add(time.Minute)
	c := e.Client()
	for _, path := range []string{"/live", "/p/VAQ/live", "/p/VAQ"} {
		body := c.Get(path).Body
		lacks(t, body, `hx-trigger="load"`)
		contains(t, body, `data-now-url="/p/VAQ/now/`+s.ID+`/last"`, "last:")
	}
}

// Every project tab and Settings name themselves on hover (item 3).
func TestProjectTabsHaveTitles(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	body := e.Client().Get("/p/VAQ/board").Body
	for _, l := range []string{"Focus", "Board", "List", "Runs", "Docs", "Live", "Settings"} {
		contains(t, body, `title="`+l+`"`)
	}
}

// A quiet session's "quiet for" is warn on Live (item 4); Focus is as it was.
func TestQuietIsWarnOnLive(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Idle"})
	s := nowSession(t, e, "idle")
	if _, err := e.Deps.Core.Claim(core.WithOrigin(bg, core.Origin{SessionID: s.ID}), s.ActorID, tk.ID, 0); err != nil {
		t.Fatal(err)
	}
	for end := at.Add(40 * time.Minute); at.Before(end); {
		*at = at.Add(time.Minute)
		nowTouch(t, e, s, core.SessionState{})
	}
	c := e.Client()
	live := livePart(t, c.Get("/live").Body, "data-live-working")
	i := strings.Index(live, "quiet for")
	if i < 0 {
		t.Fatal("no quiet for on Live")
	}
	if pre := live[max(0, i-60):i]; !strings.Contains(pre, "text-warn") {
		t.Fatalf("quiet for isn't warn: %q", pre)
	}
	contains(t, c.Get("/p/VAQ").Body, "quiet for")
}
