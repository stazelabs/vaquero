package handlers_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// nowClock gives e a clock the test moves, for core and the handlers.
func nowClock(e *webtest.Env) *time.Time {
	at := webtest.Start
	e.Deps.Core.Now = func() time.Time { return at }
	e.Deps.Now = func() time.Time { return at }
	e.Rebuild()
	return &at
}

func nowSession(t *testing.T, e *webtest.Env, name string) gen.Session {
	t.Helper()
	a, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.Deps.Core.StartSession(bg, a.ID, core.SessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	return s.Session
}

func nowTouch(t *testing.T, e *webtest.Env, s gen.Session, st core.SessionState) {
	t.Helper()
	if _, err := e.Deps.Core.TouchSession(bg, e.Deps.Actor.ID, s.ID, st); err != nil {
		t.Fatal(err)
	}
}

var nowRowRe = regexp.MustCompile(`(?s)<(a|div) ([^>]*data-now-session="([^"]+)"[^>]*)>(.*?)</(?:a|div)>`)

// nowRows maps each Now row's session name to its tag, attributes and
// content.
func nowRows(side string) map[string][3]string {
	out := map[string][3]string{}
	for _, m := range nowRowRe.FindAllStringSubmatch(side, -1) {
		out[m[3]] = [3]string{m[1], m[2], m[4]}
	}
	return out
}

func TestSidebarNow(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	t1 := ticket(t, e, p, core.TicketInput{Title: "Asked about"})
	t2 := ticket(t, e, p, core.TicketInput{Title: "Claimed"})
	c := e.Client()

	// No live session: no group, and the sidebar is exactly as it is
	// without the Now read at all (the read failing draws nothing).
	plain := sidebar(t, c.Get("/p/VAQ").Body)
	lacks(t, plain, "vq-now", "data-now", ">Now<")
	if r := c.Get("/now/fragment"); r.Status != http.StatusOK || strings.TrimSpace(r.Body) != "" {
		t.Fatalf("fragment with no session: %d %q, want 200 and empty", r.Status, r.Body)
	}
	e.Deps.R = gen.New(&navCountingDB{DBTX: e.DB.R, name: "ListSessions", fail: true})
	e.Rebuild()
	without := sidebar(t, c.Get("/p/VAQ").Body)
	e.Deps.R = e.DB.RQ
	e.Rebuild()
	if plain != without {
		t.Fatalf("the sidebar with no session differs from one without the Now read:\n%s\n---\n%s", plain, without)
	}

	work := nowSession(t, e, "work")
	if _, err := e.Deps.Core.Claim(core.WithOrigin(bg, core.Origin{SessionID: work.ID}), work.ActorID, t2.ID, 0); err != nil {
		t.Fatal(err)
	}
	var live []gen.Session
	live = append(live, work)
	pass := func(d time.Duration) {
		for end := at.Add(d); at.Before(end); {
			*at = at.Add(time.Minute)
			for _, s := range live {
				nowTouch(t, e, s, core.SessionState{Active: s.Name != "quiet"})
			}
		}
	}
	pass(5 * time.Minute)
	live = append(live, nowSession(t, e, "quiet"))
	pass(5 * time.Minute)
	term := nowSession(t, e, "term")
	dec := nowSession(t, e, "dec")
	live = append(live, term, dec)
	q, err := e.Deps.Core.AskDecision(bg, dec.ActorID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{t1.ID},
		Kind: core.DecisionQuestion, Question: "Which way?", Options: []core.Option{{Label: "Left"}, {Label: "Right"}}})
	if err != nil {
		t.Fatal(err)
	}
	input, waitDec, ids := core.WaitingInput, core.WaitingDecision, []string{q.ID}
	nowTouch(t, e, term, core.SessionState{Waiting: &input})
	nowTouch(t, e, dec, core.SessionState{Waiting: &waitDec, WaitingOn: &ids})
	pass(35 * time.Minute) // work live 45m, quiet for 40m

	side := sidebar(t, c.Get("/p/VAQ").Body)
	contains(t, side, `id="vq-now"`, "data-live", "data-live-sessions", `hx-get="/now/fragment"`, `hx-trigger="vq:change"`,
		`<span data-now-count class="ml-auto font-mono tracking-normal">4</span>`)
	// The group sits between Activity and the Projects heading.
	if a, n, pr := strings.Index(side, `href="/activity"`), strings.Index(side, `id="vq-now"`), strings.Index(side, ">Projects</h2>"); !(a < n && n < pr) {
		t.Fatalf("Activity at %d, Now at %d, Projects at %d", a, n, pr)
	}
	rows := nowRows(side)
	var order []string
	for _, m := range nowRowRe.FindAllStringSubmatch(side, -1) {
		order = append(order, m[3])
	}
	if strings.Join(order, " ") != "dec term quiet work" {
		t.Fatalf("rows %v, want dec term quiet work", order)
	}
	for name, want := range map[string]struct{ tag, href, dot, number, end string }{
		"dec":   {"a", "/p/VAQ#session-dec", "bg-accent", "1", "you"},
		"term":  {"div", "", "bg-accent", "", "terminal"},
		"quiet": {"div", "", "bg-warn", "", "40m"},
		"work":  {"a", "/p/VAQ#session-work", "bg-muted", "2", "45m"},
	} {
		r := rows[name]
		if r[0] != want.tag {
			t.Errorf("%s: a %s, want a %s", name, r[0], want.tag)
		}
		if want.href != "" {
			contains(t, r[1], `href="`+want.href+`"`)
		} else {
			lacks(t, r[1], "href=")
		}
		contains(t, r[2], want.dot, ">"+name+"<", ">"+want.end+"</span>")
		if want.number != "" {
			contains(t, r[2], `data-now-ticket class="shrink-0 font-mono text-xs text-muted">`+want.number+`<`)
		} else {
			lacks(t, r[2], "data-now-ticket")
		}
	}

	// The fragment is the group alone.
	f := c.Get("/now/fragment")
	if f.Status != http.StatusOK || !strings.HasPrefix(strings.TrimSpace(f.Body), `<div id="vq-now"`) {
		t.Fatalf("fragment %d: %.80q", f.Status, f.Body)
	}
	lacks(t, f.Body, "<html", `id="vq-sidebar"`, ">Projects<")
	if len(nowRows(f.Body)) != 4 {
		t.Fatalf("fragment rows %v, want 4", nowRows(f.Body))
	}
}
