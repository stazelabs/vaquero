package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// bulkForm is the bar's form: each ticket as KEY@version, one set.
func bulkForm(set string, ts ...gen.Ticket) url.Values {
	f := url.Values{"set": {set}, "return": {"/p/VAQ/list"}}
	for _, t := range ts {
		f.Add("ticket", fmt.Sprintf("VAQ-%d@%d", t.Number, t.Version))
	}
	return f
}

// webBulkEnv is VAQ with three tickets.
func webBulkEnv(t *testing.T) (*webtest.Env, gen.Project, []gen.Ticket) {
	t.Helper()
	e := webtest.New(t)
	p := project(t, e)
	var ts []gen.Ticket
	for _, title := range []string{"One", "Two", "Three"} {
		ts = append(ts, ticket(t, e, p, core.TicketInput{Title: title}))
	}
	return e, p, ts
}

// bulkDone is the vq:bulk-done trigger's detail.
type bulkDone struct {
	Message string   `json:"message"`
	Error   bool     `json:"error"`
	Failed  []string `json:"failed"`
}

func doneOf(t *testing.T, r *webtest.Response) bulkDone {
	t.Helper()
	var h map[string]bulkDone
	if err := json.Unmarshal([]byte(r.Header.Get("HX-Trigger")), &h); err != nil {
		t.Fatalf("HX-Trigger %q: %v", r.Header.Get("HX-Trigger"), err)
	}
	return h["vq:bulk-done"]
}

func reload(t *testing.T, e *webtest.Env, id string) gen.Ticket {
	t.Helper()
	tk, err := e.Deps.R.GetTicket(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func TestWebBulk(t *testing.T) {
	t.Run("status of three in one post", func(t *testing.T) {
		e, p, ts := webBulkEnv(t)
		c := e.Client()
		before := events(t, e)
		r := c.PostHX("/tickets/bulk", bulkForm("status:In review", ts...))
		if r.Status != 204 {
			t.Fatalf("status %d: %s", r.Status, r.Body)
		}
		if d := doneOf(t, r); d.Message != "Changed 3 tickets." || d.Error || len(d.Failed) != 0 {
			t.Fatalf("done %+v", d)
		}
		if got := events(t, e) - before; got != 3 {
			t.Fatalf("%d events, want 3", got)
		}
		for _, tk := range ts {
			if got := reload(t, e, tk.ID).StatusID; got != statusIn(t, e, p, "In review") {
				t.Fatalf("%d not moved", tk.Number)
			}
		}
	})
	t.Run("one ticket reads Changed 1 ticket.", func(t *testing.T) {
		e, _, ts := webBulkEnv(t)
		r := e.Client().PostHX("/tickets/bulk", bulkForm("priority:1", ts[0]))
		if d := doneOf(t, r); d.Message != "Changed 1 ticket." {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("each field changes only itself", func(t *testing.T) {
		e, p, ts := webBulkEnv(t)
		c := e.Client()
		agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "bot")
		if err != nil {
			t.Fatal(err)
		}
		m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Seat"})
		if err != nil {
			t.Fatal(err)
		}
		cur := func() gen.Ticket { return reload(t, e, ts[0].ID) }
		step := func(set string) gen.Ticket {
			t.Helper()
			r := c.PostHX("/tickets/bulk", bulkForm(set, cur()))
			if r.Status != 204 || doneOf(t, r).Error {
				t.Fatalf("%s: %d %s %+v", set, r.Status, r.Body, doneOf(t, r))
			}
			return cur()
		}
		start := cur()
		pr := step("priority:2")
		if pr.Priority != 2 || pr.StatusID != start.StatusID || pr.AssigneeID.Valid {
			t.Fatalf("priority: %+v", pr)
		}
		as := step("assignee:" + agent.ID)
		if as.AssigneeID.String != agent.ID || as.Priority != 2 {
			t.Fatalf("assignee agent: %+v", as)
		}
		as = step("assignee:" + e.Deps.Actor.ID)
		if as.AssigneeID.String != e.Deps.Actor.ID {
			t.Fatalf("assignee owner: %+v", as)
		}
		as = step("assignee:")
		if as.AssigneeID.Valid {
			t.Fatalf("assignee cleared: %+v", as)
		}
		ms := step("milestone:Seat")
		if ms.MilestoneID.String != m.ID {
			t.Fatalf("milestone: %+v", ms)
		}
		ms = step("milestone:none")
		if ms.MilestoneID.Valid {
			t.Fatalf("milestone none: %+v", ms)
		}
		step("add_tag:ui")
		tags := func() string {
			ns, err := e.Deps.R.ListTicketTags(bg, ts[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, n := range ns {
				out = append(out, n.Name)
			}
			return strings.Join(out, ",")
		}
		if tags() != "ui" {
			t.Fatalf("tags %q", tags())
		}
		step("remove_tag:ui")
		if tags() != "" {
			t.Fatalf("tags after remove %q", tags())
		}
		if cur().Priority != 2 {
			t.Fatal("priority lost")
		}
	})
	t.Run("a stale version fails alone", func(t *testing.T) {
		e, p, ts := webBulkEnv(t)
		c := e.Client()
		if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, ts[1].ID, core.TicketPatch{Title: new("Two, edited")}, 0); err != nil {
			t.Fatal(err)
		}
		r := c.PostHX("/tickets/bulk", bulkForm("status:In review", ts...))
		d := doneOf(t, r)
		if !strings.HasPrefix(d.Message, "Changed 2 of 3 tickets. VAQ-2: ") || !d.Error || len(d.Failed) != 1 || d.Failed[0] != "VAQ-2" {
			t.Fatalf("%+v", d)
		}
		if reload(t, e, ts[1].ID).StatusID == statusIn(t, e, p, "In review") {
			t.Fatal("the stale ticket was overwritten")
		}
		if reload(t, e, ts[0].ID).StatusID != statusIn(t, e, p, "In review") {
			t.Fatal("the fresh ticket didn't move")
		}
	})
	t.Run("a status one project lacks fails that ticket only", func(t *testing.T) {
		a := newAllEnv(t)
		v1, _ := a.e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: a.vaq.ID, Number: 1})
		o1, _ := a.e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: a.oth.ID, Number: 1})
		// Only VAQ has Parked.
		if _, err := a.e.Deps.Core.CreateStatus(bg, a.e.Deps.Actor.ID, a.vaq.ID, "Parked", "todo"); err != nil {
			t.Fatal(err)
		}
		f := url.Values{"set": {"status:Parked"}, "return": {"/list"}}
		f.Add("ticket", fmt.Sprintf("VAQ-1@%d", v1.Version))
		f.Add("ticket", fmt.Sprintf("OTH-1@%d", o1.Version))
		d := doneOf(t, a.e.Client().PostHX("/tickets/bulk", f))
		if !strings.HasPrefix(d.Message, "Changed 1 of 2 tickets. OTH-1: ") || len(d.Failed) != 1 || d.Failed[0] != "OTH-1" {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("101 tickets are refused before any write", func(t *testing.T) {
		e, _, ts := webBulkEnv(t)
		f := bulkForm("priority:1", ts...)
		for range 98 {
			f.Add("ticket", "VAQ-1@1")
		}
		before := events(t, e)
		r := e.Client().PostHX("/tickets/bulk", f)
		if r.Status != 204 || !doneOf(t, r).Error || !strings.Contains(doneOf(t, r).Message, "Select at most 100 tickets.") {
			t.Fatalf("%d %+v", r.Status, doneOf(t, r))
		}
		if events(t, e) != before {
			t.Fatal("something was written")
		}
	})
	t.Run("nothing selected, nothing chosen", func(t *testing.T) {
		e, _, ts := webBulkEnv(t)
		c := e.Client()
		before := events(t, e)
		if d := doneOf(t, c.PostHX("/tickets/bulk", url.Values{"set": {"priority:1"}})); d.Message != "Select tickets to change." || !d.Error {
			t.Fatalf("%+v", d)
		}
		if d := doneOf(t, c.PostHX("/tickets/bulk", bulkForm("colour:red", ts...))); d.Message != "Choose what to change." || !d.Error {
			t.Fatalf("%+v", d)
		}
		if d := doneOf(t, c.PostHX("/tickets/bulk", bulkForm("", ts...))); d.Message != "Choose what to change." {
			t.Fatalf("%+v", d)
		}
		if events(t, e) != before {
			t.Fatal("something was written")
		}
	})
	t.Run("a cross-site post is refused", func(t *testing.T) {
		e, _, ts := webBulkEnv(t)
		before := events(t, e)
		if r := e.Client().PostCrossSite("/tickets/bulk", bulkForm("priority:1", ts...)); r.Status != 403 {
			t.Fatalf("status %d", r.Status)
		}
		if events(t, e) != before {
			t.Fatal("something was written")
		}
	})
	t.Run("without htmx it is a 303 back with a toast", func(t *testing.T) {
		e, _, ts := webBulkEnv(t)
		c := e.Client()
		r := c.Post("/tickets/bulk", bulkForm("priority:1", ts...))
		if r.Status != 303 || r.Location != "/p/VAQ/list" {
			t.Fatalf("%d %q", r.Status, r.Location)
		}
		contains(t, c.Follow(r).Body, "Changed 3 tickets.")
		f := bulkForm("priority:1", ts...)
		f.Set("return", "//evil.example")
		if r := c.Post("/tickets/bulk", f); r.Location != "/" {
			t.Fatalf("return went to %q", r.Location)
		}
	})
}

func TestListCheckboxes(t *testing.T) {
	e, p, ts := webBulkEnv(t)
	body := e.Client().Get("/p/VAQ/list").Body
	for _, tk := range ts {
		contains(t, body, fmt.Sprintf(`value="VAQ-%d@%d"`, tk.Number, tk.Version))
	}
	contains(t, body, `form="vq-bulk"`, `data-select`, `aria-label="Select VAQ-1"`, `id="vq-bulk"`)
	if strings.Contains(sectionOf(body, "list"), `id="vq-bulk"`) {
		t.Fatal("the bulk bar is inside #list")
	}
	// Spanning lists carry them too, and the bar offers every project's
	// statuses by name.
	if _, err := e.Deps.Core.CreateStatus(bg, e.Deps.Actor.ID, p.ID, "Parked", "todo"); err != nil {
		t.Fatal(err)
	}
	oth, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	ticket(t, e, oth, core.TicketInput{Title: "Elsewhere"})
	all := e.Client().Get("/list").Body
	contains(t, all, `form="vq-bulk"`, `name="set" value="status:Parked"`)
}

// sectionOf is the markup of the element with the id, to its closing tag at
// the same depth (a rough one: it counts div tags).
func sectionOf(body, id string) string {
	i := strings.Index(body, `id="`+id+`"`)
	if i < 0 {
		return ""
	}
	start := strings.LastIndex(body[:i], "<div")
	depth, pos := 0, start
	for pos < len(body) {
		o, c := strings.Index(body[pos:], "<div"), strings.Index(body[pos:], "</div>")
		if c < 0 {
			return body[start:]
		}
		if o >= 0 && o < c {
			depth++
			pos += o + 4
			continue
		}
		depth--
		pos += c + 6
		if depth == 0 {
			return body[start:pos]
		}
	}
	return body[start:]
}

func TestRunBulkShared(t *testing.T) {
	src, err := os.ReadFile("api_bulk.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	i := strings.Index(s, "func APITicketsBulk(")
	body := s[i:]
	body = body[:strings.Index(body, "\n}\n")]
	if !strings.Contains(body, "runBulk(") || !strings.Contains(body, "checkBulk(") || strings.Contains(body, "runBulkItem(") || strings.Contains(body, "bulkStep(") {
		t.Fatalf("APITicketsBulk should only decode, checkBulk and runBulk:\n%s", body)
	}
}
