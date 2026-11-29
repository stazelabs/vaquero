package handlers_test

import (
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

var ariaHiddenRe = regexp.MustCompile(`<span[^>]*aria-hidden="true"[^>]*>[^<]*</span>`)

var htmlTagRe = regexp.MustCompile(`<[^>]*>`)

// pageText is body without markup, white space collapsed.
func pageText(body string) string {
	body = ariaHiddenRe.ReplaceAllString(body, "")
	return strings.Join(strings.Fields(htmlTagRe.ReplaceAllString(body, " ")), " ")
}

// VAQ-105, AC-R8: the Runs page's Audits section, four rows in kind order.
func TestRunsPageAudits(t *testing.T) {
	e := webtest.New(t)
	e.Token(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "One"})
	ticket(t, e, p, core.TicketInput{Title: "Two"})
	var off atomic.Int64
	clock := func() time.Time { return time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC).Add(time.Duration(off.Load())) }
	e.Deps.Core.Now = clock
	e.Deps.Now = clock
	e.Rebuild()
	c := e.Client()
	owner := e.Deps.Actor.ID

	// Workflow off, no records: the page is as it was.
	r := c.Get("/p/VAQ/runs")
	if r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	lacks(t, r.Body, "data-audits", ">Audits<")

	// Workflow on, no records: four rows, each "Never run.", in kind order.
	workflowOn(t, e)
	r = c.Get("/p/VAQ/runs")
	contains(t, r.Body, "data-audits", "Audits", "History →", "/p/VAQ/activity?kind=runs")
	text := pageText(r.Body)
	if n := strings.Count(text, "Never run."); n != 4 {
		t.Errorf("%d never-run rows in %q", n, text)
	}
	last := -1
	for _, l := range []string{"QA", "Hygiene", "Continuity", "Docs"} {
		i := strings.Index(r.Body, `data-audit="`+strings.ToLower(l)+`"`)
		if i < 0 || i < last {
			t.Errorf("%s row at %d after %d", l, i, last)
		}
		last = i
	}

	// A record: "Last ran 2 days ago by claude · a1b2c3d · 2 tickets".
	agent, err := e.Deps.Core.EnsureAgent(bg, owner, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.RecordAudit(bg, agent.ID, p.ID, core.AuditInput{Kind: "hygiene", Commit: "a1b2c3d4e5", Tickets: []string{"VAQ-1", "VAQ-2"}}); err != nil {
		t.Fatal(err)
	}
	off.Add(int64(48 * time.Hour))
	live := c.GetHX("/p/VAQ/runs")
	text = pageText(live.Body)
	contains(t, text, "Hygiene Last ran 2 days ago by claude · a1b2c3d · 2 tickets")
	if n := strings.Count(text, "Never run."); n != 3 {
		t.Errorf("%d never-run rows", n)
	}
	lacks(t, live.Body, "a1b2c3d4e5")
	// The live refresh carries the section (it is inside #runs).
	if i, j := strings.Index(live.Body, `id="runs"`), strings.Index(live.Body, "data-audits"); i < 0 || j < i {
		t.Errorf("section outside #runs: %d %d", i, j)
	}

	// No commit, one ticket and none.
	if _, err := e.Deps.Core.RecordAudit(bg, owner, p.ID, core.AuditInput{Kind: "qa", Tickets: []string{"VAQ-1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.RecordAudit(bg, owner, p.ID, core.AuditInput{Kind: "docs"}); err != nil {
		t.Fatal(err)
	}
	text = pageText(c.Get("/p/VAQ/runs").Body)
	contains(t, text, "QA Last ran just now by", "· 1 ticket", "Docs Last ran just now by", "· no tickets")
}

// AC-R8: with the workflow off the section shows only once there is a record.
func TestRunsPageAuditsWorkflowOff(t *testing.T) {
	e := webtest.New(t)
	e.Token(t)
	p := project(t, e)
	c := e.Client()
	before := c.Get("/p/VAQ/runs").Body
	lacks(t, before, "data-audits")
	if _, err := e.Deps.Core.RecordAudit(bg, e.Deps.Actor.ID, p.ID, core.AuditInput{Kind: "docs"}); err != nil {
		t.Fatal(err)
	}
	after := c.Get("/p/VAQ/runs").Body
	contains(t, after, "data-audits")
	if n := strings.Count(pageText(after), "Never run."); n != 3 {
		t.Errorf("%d never-run rows", n)
	}
}
