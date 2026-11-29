package handlers_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

func sessionAs(t *testing.T, e *webtest.Env, name string, in core.SessionInput) gen.Session {
	t.Helper()
	a, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.Deps.Core.StartSession(bg, a.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return s.Session
}

func claimIn(t *testing.T, e *webtest.Env, s gen.Session, tk gen.Ticket) {
	t.Helper()
	if _, err := e.Deps.Core.Claim(core.WithOrigin(bg, core.Origin{SessionID: s.ID}), s.ActorID, tk.ID, 2*time.Hour); err != nil {
		t.Fatal(err)
	}
}

var sessionBlockRe = regexp.MustCompile(`(?s)<li id="session-([^"]+)"(.*?)</li>`)

// sessionBlocks maps each Working now block's session name to its markup.
func sessionBlocks(body string) (map[string]string, []string) {
	out := map[string]string{}
	var order []string
	for _, m := range sessionBlockRe.FindAllStringSubmatch(body, -1) {
		out[m[1]] = m[2]
		order = append(order, m[1])
	}
	return out, order
}

func TestFocusWorkingNow(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	asked := ticket(t, e, p, core.TicketInput{Title: "Asked about"})                                           // VAQ-1
	built := ticket(t, e, p, core.TicketInput{Title: "Being built by work"})                                   // VAQ-2
	slow := ticket(t, e, p, core.TicketInput{Title: "Left quiet"})                                             // VAQ-3
	stuck := ticket(t, e, p, core.TicketInput{Title: "Stopped in the terminal"})                               // VAQ-4
	ticket(t, e, p, core.TicketInput{Title: "Nobody on it", StatusID: statusID(t, e, "In progress")})          // VAQ-5
	review := ticket(t, e, p, core.TicketInput{Title: "Up for review", StatusID: statusID(t, e, "In review")}) // VAQ-6
	c := e.Client()

	// No live session: #focus is exactly as it is without the Now read at
	// all (the read failing draws today's lanes), on the page and in the
	// fragment.
	plain := c.Get("/p/VAQ").Body
	lacks(t, plain, "data-live-sessions", "Working now", `id="session-`)
	contains(t, plain, "In flight")
	frag := c.Get("/p/VAQ/focus/fragment").Body
	if !strings.Contains(plain, strings.TrimSpace(frag)) {
		t.Fatal("the fragment isn't the page's #focus")
	}
	e.Deps.R = gen.New(&navCountingDB{DBTX: e.DB.R, name: "ListSessions", fail: true})
	e.Rebuild()
	without := c.Get("/p/VAQ").Body
	e.Deps.R = e.DB.RQ
	e.Rebuild()
	if !strings.Contains(without, strings.TrimSpace(frag)) {
		t.Fatalf("#focus with no session differs from #focus without the Now read:\n%s\n---\n%s", frag, without)
	}

	var live []gen.Session
	pass := func(d time.Duration) {
		for end := at.Add(d); at.Before(end); {
			*at = at.Add(time.Minute)
			for _, s := range live {
				nowTouch(t, e, s, core.SessionState{Active: s.Name != "quiet"})
			}
		}
	}
	quiet := sessionAs(t, e, "quiet", core.SessionInput{Branch: "slow-road"})
	claimIn(t, e, quiet, slow)
	live = append(live, quiet)
	pass(30 * time.Minute)
	work := sessionAs(t, e, "work", core.SessionInput{Branch: "move-on-or-hold"})
	claimIn(t, e, work, built)
	doing := "Task 1 of 5: schema"
	nowTouch(t, e, work, core.SessionState{Doing: &doing})
	term := sessionAs(t, e, "term", core.SessionInput{Branch: "stuck"})
	claimIn(t, e, term, stuck)
	input := core.WaitingInput
	nowTouch(t, e, term, core.SessionState{Waiting: &input})
	dec := sessionAs(t, e, "dec", core.SessionInput{})
	q, err := e.Deps.Core.AskDecision(bg, dec.ActorID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{asked.ID},
		Kind: core.DecisionQuestion, Question: "Which way?", Options: []core.Option{{Label: "Left"}, {Label: "Right"}}})
	if err != nil {
		t.Fatal(err)
	}
	waitDec, ids := core.WaitingDecision, []string{q.ID}
	nowTouch(t, e, dec, core.SessionState{Waiting: &waitDec, WaitingOn: &ids})
	live = append(live, work, term, dec)
	pass(4 * time.Minute) // quiet for 34m; the others live 4m, waiting 4m

	page := c.Get("/p/VAQ").Body
	contains(t, page, `id="focus"`, "data-live-sessions")
	// The lane heads Working now, then In review, then In progress for the
	// in-progress tickets no live session claims.
	w, r, ip := strings.Index(page, "Working now · 4"), strings.Index(page, "In review · 1"), strings.Index(page, "In progress · 1")
	if w < 0 || r < 0 || ip < 0 || !(w < r && r < ip) {
		t.Fatalf("Working now at %d, In review at %d, In progress at %d", w, r, ip)
	}
	lacks(t, page, "In flight")
	// Working now is the first lane.
	if n := strings.Index(page, `data-lane="next"`); n < w {
		t.Fatalf("Next at %d comes before Working now at %d", n, w)
	}
	rest := page[ip:]
	contains(t, rest, "Nobody on it")
	lacks(t, rest, "Being built by work", "Left quiet", "Stopped in the terminal")
	contains(t, page[r:ip], "Up for review")

	blocks, order := sessionBlocks(page)
	if strings.Join(order, " ") != "dec term quiet work" {
		t.Fatalf("blocks %v, want dec term quiet work", order)
	}
	wb := blocks["work"]
	contains(t, wb, ">work<", "VAQ-2", "Being built by work", ">4m<", "bg-muted",
		`<span class="font-mono">move-on-or-hold</span> · Task 1 of 5: schema`)
	lacks(t, wb, "Waiting on you", "quiet for")
	qb := blocks["quiet"]
	contains(t, qb, "bg-warn", `<span class="font-mono">slow-road</span>`, " · quiet for 34m")
	db := blocks["dec"]
	contains(t, db, "bg-accent", "VAQ-1", "Waiting on you: question VAQ-1", `href="/decisions/`+q.ID+`"`, ">Answer<")
	tb := blocks["term"]
	contains(t, tb, "bg-accent", "Waiting on you in the terminal")
	lacks(t, tb, "/decisions/", ">Answer<")
	// The wait's age is right-aligned.
	age := regexp.MustCompile(`<span data-wait-age class="([^"]*)">([^<]*)</span>`)
	for _, b := range []string{db, tb} {
		m := age.FindStringSubmatch(b)
		if m == nil || !strings.Contains(m[1], "ml-auto") || m[2] != "4m" {
			t.Fatalf("wait age %v in %s", m, b)
		}
	}
	// Line 3 loads after the page, shown from 1100 px.
	contains(t, wb, `hx-get="/p/VAQ/now/`+work.ID+`/last"`, `hx-trigger="load"`, "min-[1100px]:flex")

	// The fragment is the same lane.
	frag = c.Get("/p/VAQ/focus/fragment").Body
	if !strings.Contains(page, strings.TrimSpace(frag)) {
		t.Fatal("the fragment isn't the page's #focus")
	}

	// Nothing in review: no In review heading, as for In progress.
	done := statusID(t, e, "Done")
	if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, review.ID, core.TicketPatch{StatusID: &done}, 0); err != nil {
		t.Fatal(err)
	}
	page = c.Get("/p/VAQ").Body
	contains(t, page, "Working now · 4", "In progress · 1")
	lacks(t, page, "In review ·")
}

func TestNowLastPrefersNewer(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	*at = gittest.FixedTime.Add(time.Hour)
	repo := gittest.Repo(t)
	repo.WriteCommit("README.md", "hi\n", "First")
	repo.Git("checkout", "-q", "-b", "feat")
	repo.WriteCommit("a.txt", "a\n", "Core: an answer can hold") // a minute after the first
	p := project(t, e)
	setRepo(t, e, repo.Dir)
	stored, err := e.Deps.R.GetProjectByKey(bg, "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	tk := ticket(t, e, p, core.TicketInput{Title: "Hold"})
	s := sessionAs(t, e, "claude", core.SessionInput{Branch: "feat", RepoRoot: stored.RepoPath + "/"})
	claimIn(t, e, s, tk)
	c := e.Client()
	url := "/p/VAQ/now/" + s.ID + "/last"

	// The claim (an hour after the commits) is newer.
	for range 5 { // touched each minute, so it stays live
		*at = at.Add(time.Minute)
		nowTouch(t, e, s, core.SessionState{})
	}
	got := c.Get(url)
	if got.Status != http.StatusOK {
		t.Fatalf("%d %s", got.Status, got.Body)
	}
	contains(t, got.Body, "last:", "claimed VAQ-1", "5m ago")
	lacks(t, got.Body, "commit")

	// A commit after it wins.
	repo.WriteCommit("b.txt", "b\n", "Newer")
	repo.Git("commit", "--amend", "-q", "--no-edit", "--date", at.Add(-2*time.Minute).Format(time.RFC3339))
	got = c.Get(url)
	contains(t, got.Body, "last:", `commit "Newer"`, "2m ago")
	lacks(t, got.Body, "claimed")

	// A session tied to the project by its claim but working in another
	// repository: a branch of the same name here isn't its; the event
	// alone (VAQ-233).
	tk2 := ticket(t, e, p, core.TicketInput{Title: "Elsewhere"})
	away := sessionAs(t, e, "codex", core.SessionInput{Branch: "feat", RepoRoot: t.TempDir()})
	claimIn(t, e, away, tk2)
	for range 5 {
		*at = at.Add(time.Minute)
		nowTouch(t, e, s, core.SessionState{})
		nowTouch(t, e, away, core.SessionState{})
	}
	repo.WriteCommit("c.txt", "c\n", "Newest")
	repo.Git("commit", "--amend", "-q", "--no-edit", "--date", at.Add(-time.Minute).Format(time.RFC3339))
	// The session in this repository sees the commit, newer than its claim.
	contains(t, c.Get(url).Body, `commit "Newest"`)
	got = c.Get("/p/VAQ/now/" + away.ID + "/last")
	if got.Status != http.StatusOK {
		t.Fatalf("%d %s", got.Status, got.Body)
	}
	contains(t, got.Body, "last:", "claimed VAQ-2")
	lacks(t, got.Body, "commit")
}

func TestNowLastWithoutRepo(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	other, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	tk := ticket(t, e, p, core.TicketInput{Title: "Here"})
	elsewhere := ticket(t, e, other, core.TicketInput{Title: "There"})
	s := sessionAs(t, e, "claude", core.SessionInput{Branch: "feat"})
	claimIn(t, e, s, tk)
	o := sessionAs(t, e, "codex", core.SessionInput{})
	claimIn(t, e, o, elsewhere)
	*at = at.Add(time.Minute)
	nowTouch(t, e, s, core.SessionState{})
	nowTouch(t, e, o, core.SessionState{})
	c := e.Client()

	got := c.Get("/p/VAQ/now/" + s.ID + "/last")
	if got.Status != http.StatusOK {
		t.Fatalf("%d %s", got.Status, got.Body)
	}
	contains(t, got.Body, "last:", "claimed VAQ-1", "1m ago")

	for _, u := range []string{"/p/VAQ/now/01ARZ3NDEKTSV4RRFFQ69G5FAV/last", "/p/VAQ/now/" + o.ID + "/last", "/p/NOPE/now/" + s.ID + "/last"} {
		if r := c.Get(u); r.Status != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", u, r.Status)
		}
	}
}
