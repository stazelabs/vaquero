package handlers_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// part is the section of body from marker to its closing tag.
func livePart(t *testing.T, body, marker string) string {
	t.Helper()
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatalf("no %s in:\n%s", marker, body)
	}
	part := body[i:]
	if j := strings.Index(part, "</section>"); j >= 0 {
		part = part[:j]
	}
	return part
}

// The Live page, on its own and on a project (VAQ-176): every section,
// the empty states, the scope chips and the link to the full history.
func TestLivePage(t *testing.T) {
	e := webtest.New(t)
	nowClock(e)
	p := project(t, e)
	c := e.Client()

	for _, path := range []string{"/live", "/p/VAQ/live"} {
		r := c.Get(path)
		if r.Status != http.StatusOK {
			t.Fatalf("%s: %d", path, r.Status)
		}
		contains(t, r.Body, `id="live"`, "data-live-counts", "data-live-working", "data-live-stream", "data-live-waiting",
			"data-live-sessions", "Ready", "In flight", "Waiting on you", "Finished today", "This week",
			"Working now", "Stream", "Full history",
			"Nobody is working right now.", "Nothing waits on you.", "All projects", `href="/live"`, `href="/p/VAQ/live"`)
	}
	r := c.Get("/live")
	contains(t, r.Body, `href="/activity"`, "<title>Live")
	pr := c.Get("/p/VAQ/live")
	contains(t, pr.Body, `href="/p/VAQ/activity"`, `aria-current="page"`)

	// An agent's three log entries on one ticket fold into one line.
	tk := ticket(t, e, p, core.TicketInput{Title: "Fold me"})
	a, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"one", "two", "three"} {
		if _, err := e.Deps.Core.AddWorkLog(bg, a.ID, tk.ID, body); err != nil {
			t.Fatal(err)
		}
	}
	stream := livePart(t, c.Get("/live").Body, "data-live-stream")
	contains(t, stream, "3 log entries", "claude", "VAQ-1")
	lacks(t, stream, "Nothing has happened yet.")
}

func TestLiveFragment(t *testing.T) {
	e := webtest.New(t)
	nowClock(e)
	project(t, e)
	c := e.Client()
	for _, path := range []string{"/live/fragment", "/p/VAQ/live/fragment"} {
		r := c.Get(path)
		if r.Status != http.StatusOK {
			t.Fatalf("%s: %d", path, r.Status)
		}
		contains(t, r.Body, `id="live"`, "data-live-counts")
		lacks(t, r.Body, "<html", "vq-sidebar", "<footer")
	}
	if r := c.Get("/p/NOPE/live/fragment"); r.Status == http.StatusOK {
		t.Fatalf("unknown project fragment: %d, want an error", r.Status)
	}
}

func TestLiveWaiting(t *testing.T) {
	e := webtest.New(t)
	nowClock(e)
	p := project(t, e)
	a, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	t1 := ticket(t, e, p, core.TicketInput{Title: "Asked about"})
	ask := func(i int) {
		if _, err := e.Deps.Core.AskDecision(bg, a.ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{t1.ID},
			Kind: core.DecisionQuestion, Question: "Question " + string(rune('A'+i)), Options: []core.Option{{Label: "Yes"}, {Label: "No"}}}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 {
		ask(i)
	}
	part := livePart(t, e.Client().Get("/live").Body, "data-live-waiting")
	if n := strings.Count(part, "/decisions/"); n != 4 {
		t.Fatalf("%d decision links, want 4:\n%s", n, part)
	}
	contains(t, part, "Inbox →", `href="/inbox"`)
	lacks(t, part, "Nothing waits on you.")

	// Seven waiting: five show, and the count says seven.
	for i := 4; i < 7; i++ {
		ask(i)
	}
	body := e.Client().Get("/live").Body
	part = livePart(t, body, "data-live-waiting")
	if n := strings.Count(part, "/decisions/"); n != 5 {
		t.Fatalf("%d decision links, want 5", n)
	}
	contains(t, part, "Inbox →")
	contains(t, livePart(t, body, "data-live-counts"), ">7<")
}

// The last-action line shows at every width on Live (X-R4); Focus keeps
// its 1100 px gate.
func TestLiveLastEveryWidth(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Worked"})
	s := nowSession(t, e, "work")
	if _, err := e.Deps.Core.Claim(core.WithOrigin(bg, core.Origin{SessionID: s.ID}), s.ActorID, tk.ID, 0); err != nil {
		t.Fatal(err)
	}
	*at = at.Add(time.Minute)
	c := e.Client()

	live := c.Get("/live").Body
	contains(t, live, `data-now-last`)
	lacks(t, live, "min-[1100px]")
	focus := c.Get("/p/VAQ").Body
	contains(t, focus, `data-now-last`, "min-[1100px]:flex")
	if r := c.Get("/p/VAQ/now/" + s.ID + "/last"); r.Status != http.StatusOK {
		t.Fatalf("last line: %d", r.Status)
	}
}

func TestSidebarLive(t *testing.T) {
	e := webtest.New(t)
	nowClock(e)
	project(t, e)
	nowSession(t, e, "work")
	c := e.Client()
	side := sidebar(t, c.Get("/p/VAQ/board").Body)
	contains(t, side, `href="/live"`)
	lacks(t, side, `href="/activity"`)
	// Live takes Activity's place, before the Now group and Projects.
	if l, n, pr := strings.Index(side, `href="/live"`), strings.Index(side, `id="vq-now"`), strings.Index(side, ">Projects</h2>"); !(l >= 0 && l < n && n < pr) {
		t.Fatalf("Live at %d, Now at %d, Projects at %d", l, n, pr)
	}
	// The project's Live follows Docs.
	if d, l := strings.Index(side, `data-nav-view="docs"`), strings.Index(side, `data-nav-view="live"`); d < 0 || l < d {
		t.Fatalf("Docs at %d, Live at %d", d, l)
	}
	// Activity's pages mark Live.
	contains(t, sidebar(t, c.Get("/activity").Body), `href="/live" data-current aria-current="page"`)
	contains(t, sidebar(t, c.Get("/live").Body), `href="/live" data-current aria-current="page"`)
	contains(t, sidebar(t, c.Get("/p/VAQ/activity").Body), `data-nav-view="live"`)
	contains(t, sidebar(t, c.Get("/p/VAQ/live").Body), `aria-current="page"`)
}

// Wall mode (X-R11): the same live part without the sidebar, the top bar,
// the scope chips or This week; the footer stays and the fragment keeps
// wall=1 so a refresh stays a wall.
func TestLiveWall(t *testing.T) {
	e := webtest.New(t)
	nowClock(e)
	project(t, e)
	c := e.Client()
	for _, path := range []string{"/live?wall=1", "/p/VAQ/live?wall=1"} {
		r := c.Get(path)
		if r.Status != http.StatusOK {
			t.Fatalf("%s: %d", path, r.Status)
		}
		contains(t, r.Body, `id="live"`, "data-wall", "Ready", "In flight", "Waiting on you", "Finished today",
			"Working now", "Stream", "Nobody is working right now.", "<footer", "A Stazelabs project", "wall=1")
		lacks(t, r.Body, "vq-sidebar", "data-live-scope", "This week", "All projects", "Full history", "Inbox →")
		if n := strings.Count(livePart(t, r.Body, "data-live-counts"), "<dt"); n != 4 {
			t.Fatalf("%s: %d counts, want 4", path, n)
		}
	}
	r := c.Get("/live/fragment?wall=1")
	contains(t, r.Body, `hx-get="/live/fragment?wall=1"`, "data-wall")
	lacks(t, r.Body, "This week", "data-live-scope")
	// Without wall=1 nothing changes.
	contains(t, c.Get("/live").Body, "This week", "vq-sidebar")
}

// A session waiting on the owner is tinted on the wall (accent), a working
// one is not: the one state to read across a room.
func TestLiveWallTintsWaiting(t *testing.T) {
	e := webtest.New(t)
	nowClock(e)
	project(t, e)
	waiting := nowSession(t, e, "waiter")
	input := "input"
	nowTouch(t, e, waiting, core.SessionState{Waiting: &input})
	work := nowSession(t, e, "worker")
	nowTouch(t, e, work, core.SessionState{Active: true})
	c := e.Client()
	body := c.Get("/live?wall=1").Body
	row := func(name string) string {
		i := strings.Index(body, `data-session="`+name+`"`)
		if i < 0 {
			t.Fatalf("no row for %s", name)
		}
		return body[i : i+strings.Index(body[i:], ">")]
	}
	if r := row("waiter"); !strings.Contains(r, "text-accent") {
		t.Errorf("waiting row not tinted: %s", r)
	}
	if r := row("worker"); strings.Contains(r, "text-accent") || strings.Contains(r, "text-warn") {
		t.Errorf("working row tinted: %s", r)
	}
	// The class the shrink rule rides on (review M5b, VAQ-264): below xl
	// Working now shrinks and clips, so the stream keeps its floor.
	contains(t, livePart(t, body, "data-live-working"), "max-xl:shrink")
}
