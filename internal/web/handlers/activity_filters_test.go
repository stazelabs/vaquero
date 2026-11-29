package handlers_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// rowCount is how many activity rows a page draws.
func rowCount(body string) int { return strings.Count(body, "data-event-row") }

// asAgent is a context and actor id for changes an agent makes over MCP.
func asAgent(t *testing.T, e *webtest.Env, name string) (context.Context, string) {
	t.Helper()
	a, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	return core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP, Harness: "claude-code", Model: "opus"}), a.ID
}

// activityWorld: VAQ with two tickets and OTH with one; the owner comments
// on VAQ-1, claude comments on VAQ-2 and logs work on OTH-1.
func activityWorld(t *testing.T) (*webtest.Env, *webtest.Client, gen.Project, gen.Project) {
	t.Helper()
	e := webtest.New(t)
	p := project(t, e)
	o, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	one := ticket(t, e, p, core.TicketInput{Title: "Board work"})
	two := ticket(t, e, p, core.TicketInput{Title: "Columns"})
	oth := ticket(t, e, o, core.TicketInput{Title: "Elsewhere"})
	if _, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, one.ID, "Looks good."); err != nil {
		t.Fatal(err)
	}
	ctx, aid := asAgent(t, e, "claude")
	if _, err := e.Deps.Core.AddComment(ctx, aid, two.ID, "On it."); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddWorkLog(ctx, aid, oth.ID, "Tried a thing."); err != nil {
		t.Fatal(err)
	}
	return e, e.Client(), p, o
}

func TestActivityFilters(t *testing.T) {
	_, c, _, _ := activityWorld(t)
	all := rowCount(c.Get("/activity").Body)
	if all < 8 {
		t.Fatalf("%d rows", all)
	}
	for _, tc := range []struct {
		q    string
		want []string
		not  []string
		chip string
	}{
		{"project=OTH", []string{"created OTH-1 Elsewhere"}, []string{"created VAQ-1 Board work"}, "OTH"},
		{"who=agents", []string{"logged work on OTH-1"}, []string{"created VAQ-1 Board work"}, "Agents"},
		{"who=agent:claude", []string{"commented on VAQ-2"}, []string{"created VAQ-1 Board work"}, "claude"},
		{"who=owner", []string{"created VAQ-1 Board work"}, []string{"logged work on OTH-1"}, "People"},
		{"kind=comments", []string{"commented on VAQ-1", "commented on VAQ-2"}, []string{"created VAQ-1 Board work"}, "Comments"},
		{"kind=comments&kind=work-log", []string{"commented on VAQ-2", "logged work on OTH-1"}, []string{"created VAQ-1 Board work"}, "Work log"},
		{"ticket=vaq-1", []string{"commented on VAQ-1"}, []string{"commented on VAQ-2"}, "VAQ-1"},
	} {
		body := c.Get("/activity?" + tc.q).Body
		contains(t, body, tc.want...)
		lacks(t, body, tc.not...)
		contains(t, body, "Remove filter "+tc.chip, "Clear filters")
		if n := rowCount(body); n >= all {
			t.Errorf("%s: %d rows of %d", tc.q, n, all)
		}
	}
	// A chip removes only its own filter.
	body := c.Get("/activity?who=agents&kind=comments").Body
	contains(t, body, `href="/activity?kind=comments"`, `href="/activity?who=agents"`)
	// Dates, inclusive, in UTC.
	body = c.Get("/activity?from=2026-11-18&to=2026-11-18").Body
	if rowCount(body) != all {
		t.Errorf("the day everything happened: %d rows", rowCount(body))
	}
	body = c.Get("/activity?to=2026-11-17").Body
	contains(t, body, "No events match these filters.")
}

func TestActivityProjectPage(t *testing.T) {
	_, c, _, _ := activityWorld(t)
	body := c.Get("/p/OTH/activity").Body
	contains(t, body, "created OTH-1 Elsewhere", "Activity")
	lacks(t, body, "created VAQ-1 Board work", `data-menu="project"`)
	if r := c.Get("/p/vaq/activity"); r.Status != 301 {
		t.Fatalf("%d", r.Status)
	}
	if body := c.Get("/p/OTH/activity?kind=work-log").Body; !strings.Contains(body, "logged work on OTH-1") || strings.Contains(body, "created OTH-1") {
		t.Fatal("kind on a project page")
	}
	if body := c.Get("/activity").Body; !strings.Contains(body, `data-menu="project"`) {
		t.Fatal("no project menu on the global page")
	}
}

func TestActivityTicketWholeHistory(t *testing.T) {
	e, c, p, o := activityWorld(t)
	one, _ := e.Deps.R.GetTicket(bg, mustTicketID(t, e, 1))
	moved, err := e.Deps.Core.MoveTicketToProject(bg, e.Deps.Actor.ID, one.ID, o.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = p
	key := fmt.Sprintf("OTH-%d", moved.Number)
	body := c.Get("/p/OTH/activity?ticket=vaq-1").Body
	contains(t, body, "Showing "+key+"&#39;s whole history, from every project.", "commented on "+key, "moved VAQ-1")
	// An old key resolves too.
	contains(t, c.Get("/activity?ticket=VAQ-001").Body, "commented on "+key)
	// Without a project there is no note.
	lacks(t, c.Get("/activity?ticket="+key).Body, "whole history")
}

func TestActivityUnknownValues(t *testing.T) {
	_, c, _, _ := activityWorld(t)
	for _, tc := range []struct{ q, notice, clear string }{
		{"project=NOPE&kind=comments", "No project NOPE.", "/activity?kind=comments"},
		{"who=agent:nobody&kind=comments", "Nobody called nobody has made a change.", "/activity?kind=comments"},
		{"kind=bogus&who=agents", "No kind of change called bogus.", "/activity?who=agents"},
		{"ticket=VAQ-99999&who=agents", "No ticket VAQ-99999.", "/activity?who=agents"},
		{"from=2026-13-01&who=agents", "2026-13-01 isn&#39;t a date; use YYYY-MM-DD.", "/activity?who=agents"},
		{"from=2026-11-19&to=2026-11-18", "From is after To.", "/activity"},
	} {
		r := c.Get("/activity?" + tc.q)
		if r.Status != 200 {
			t.Fatalf("%s: %d", tc.q, r.Status)
		}
		contains(t, r.Body, tc.notice, `href="`+tc.clear+`"`)
		if rowCount(r.Body) != 0 {
			t.Errorf("%s: rows under a notice", tc.q)
		}
	}
}

func TestActivityPaging(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	for i := range 249 {
		ticket(t, e, p, core.TicketInput{Title: fmt.Sprintf("T%d", i)})
	}
	c := e.Client()
	seqOf := func(body, rel string) string {
		i := strings.Index(body, `data-page="`+rel+`" href="`)
		if i < 0 {
			return ""
		}
		rest := body[i+len(`data-page="`+rel+`" href="`):]
		return strings.ReplaceAll(rest[:strings.Index(rest, `"`)], "&amp;", "&")
	}
	p1 := c.Get("/activity").Body
	if rowCount(p1) != 100 || strings.Contains(p1, "← Newer") || !strings.Contains(p1, "Older →") {
		t.Fatalf("page 1: %d rows", rowCount(p1))
	}
	p2 := c.Get(seqOf(p1, "older")).Body
	if rowCount(p2) != 100 || !strings.Contains(p2, "← Newer") || !strings.Contains(p2, "Older →") {
		t.Fatalf("page 2: %d rows", rowCount(p2))
	}
	p3 := c.Get(seqOf(p2, "older")).Body
	if rowCount(p3) != 51 || !strings.Contains(p3, "← Newer") || strings.Contains(p3, "Older →") {
		t.Fatalf("page 3: %d rows", rowCount(p3))
	}
	// Newer from page 3 lands on page 2's rows, no overlap with page 3.
	back := c.Get(seqOf(p3, "newer")).Body
	if rowCount(back) != 100 {
		t.Fatalf("newer from page 3: %d rows", rowCount(back))
	}
	// No overlap and no skip: the three pages together are every event
	// once (the fixed clock gives every event the same instant, so every
	// boundary is a tie in at), and newer from page 3 is page 2.
	keepRE := regexp.MustCompile(`data-keep="e(\d+)"`)
	seqs := func(body string) []string {
		var out []string
		for _, m := range keepRE.FindAllStringSubmatch(body, -1) {
			out = append(out, m[1])
		}
		return out
	}
	seen := map[string]bool{}
	for _, body := range []string{p1, p2, p3} {
		for _, s := range seqs(body) {
			if seen[s] {
				t.Fatalf("seq %s is on two pages", s)
			}
			seen[s] = true
		}
	}
	total, err := e.Deps.R.MaxEventSeq(bg)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(seen)) != total {
		t.Fatalf("%d events on the pages, %d in the history", len(seen), total)
	}
	if got, want := strings.Join(seqs(back), ","), strings.Join(seqs(p2), ","); got != want {
		t.Fatalf("newer from page 3 isn't page 2")
	}
	// Forward through oldest first reaches every event once, too.
	forward := map[string]bool{}
	next := "/activity?order=oldest"
	for pages := 0; next != "" && pages < 5; pages++ {
		body := c.Get(next).Body
		for _, s := range seqs(body) {
			if forward[s] {
				t.Fatalf("seq %s twice going forward", s)
			}
			forward[s] = true
		}
		next = seqOf(body, "newer")
	}
	if len(forward) != len(seen) {
		t.Fatalf("forward saw %d events, back %d", len(forward), len(seen))
	}
	// Oldest first reverses the order.
	o1 := c.Get("/activity?order=oldest").Body
	if strings.Index(o1, "created project VAQ") > strings.Index(o1, "created VAQ-1 T0") || !strings.Contains(o1, "← Newer") {
		t.Fatal("oldest first")
	}
	if strings.Contains(o1, "Older →") {
		t.Fatal("older link on the first oldest-first page")
	}
}

func TestActivityNewNote(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	for i := range 150 {
		ticket(t, e, p, core.TicketInput{Title: fmt.Sprintf("T%d", i)})
	}
	c := e.Client()
	seq, _ := e.Deps.R.MaxEventSeq(bg)
	page := fmt.Sprintf("/activity/new?since=%d", seq)
	if body := c.Get(page).Body; strings.Contains(body, "new event") || !strings.Contains(body, `id="feed-new"`) {
		t.Fatalf("nothing new: %q", body)
	}
	ticket(t, e, p, core.TicketInput{Title: "A"})
	contains(t, c.Get(page).Body, "1 new event · Show")
	ticket(t, e, p, core.TicketInput{Title: "B"})
	contains(t, c.Get(page).Body, "2 new events · Show")
	for range 99 {
		ticket(t, e, p, core.TicketInput{Title: "C"})
	}
	contains(t, c.Get(page).Body, "100+ new events · Show")
	// Counts only matching events.
	if body := c.Get(page + "&kind=comments").Body; strings.Contains(body, "new event") {
		t.Fatalf("filter ignored: %q", body)
	}
	contains(t, c.Get(fmt.Sprintf("/p/VAQ/activity/new?since=%d", seq)).Body, "100+ new events")
	// The page carries it, keeping filters.
	body := c.Get("/activity?before=99999&kind=tickets").Body
	contains(t, body, `id="feed-new"`, "/activity/new?", "kind=tickets")
	lacks(t, c.Get("/activity").Body, `id="feed-new"`)
}

func TestActivityExpanded(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Fix login"})
	ss := statuses(t, e, p)
	ctx := core.WithOrigin(bg, core.Origin{Surface: core.SurfaceCLI, Client: "vaquero-cli/1", Model: "opus"})
	if _, err := e.Deps.Core.PatchTicket(ctx, e.Deps.Actor.ID, tk.ID, core.TicketPatch{StatusID: &ss[2].ID}, 0); err != nil {
		t.Fatal(err)
	}
	secret := "SECRET BODY TEXT"
	if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, tk.ID, core.TicketPatch{Body: &secret}, 0); err != nil {
		t.Fatal(err)
	}
	body := e.Client().Get("/activity").Body
	contains(t, body, "Todo → In progress", "via cli", "seq ", "UTC", `href="/t/VAQ-1#history"`)
	lacks(t, body, secret)
	contains(t, body, "<details data-keep=")
}

func TestActivityFoldsWorkLog(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Fix login"})
	ctx, aid := asAgent(t, e, "claude")
	for i := range 5 {
		if _, err := e.Deps.Core.AddWorkLog(ctx, aid, tk.ID, fmt.Sprintf("step %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	body := e.Client().Get("/activity").Body
	contains(t, body, "logged 5 entries on VAQ-1")
	if n := strings.Count(body, "data-fold-entry"); n != 5 {
		t.Fatalf("%d entries", n)
	}
	for i := range 5 {
		contains(t, body, fmt.Sprintf("step %d", i))
	}
	// An agent shows with its harness and model.
	contains(t, body, "claude-code", "opus")
}
