package handlers_test

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

func paletteEnv(t *testing.T) *webtest.Env {
	t.Helper()
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "First"})
	ticket(t, e, p, core.TicketInput{Title: "Second <script>alert(1)</script>"})
	o, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Éclair"})
	if err != nil {
		t.Fatal(err)
	}
	_ = o
	if _, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: "Urgent bugs", Query: "tag=bug"}); err != nil {
		t.Fatal(err)
	}
	return e
}

func palette(e *webtest.Env, q url.Values) string {
	return e.Client().Get("/palette?" + q.Encode()).Body
}

func before(t *testing.T, body string, labels ...string) {
	t.Helper()
	last := -1
	for _, l := range labels {
		i := strings.Index(body, l)
		if i < 0 || i < last {
			t.Fatalf("%q at %d (after %d) in:\n%s", l, i, last, body)
		}
		last = i
	}
}

func TestPaletteEmpty(t *testing.T) {
	e := paletteEnv(t)
	body := palette(e, url.Values{"project": {"VAQ"}})
	before(t, body, ">Actions<", ">New ticket<", ">New project<", ">Pages<", "VAQ Focus", "VAQ Settings", ">Inbox<", ">Projects<", ">Vaquero<", ">Views<", ">Urgent bugs<")
	for _, no := range []string{"Change status", "Assign", "Save view", "Search for"} {
		if strings.Contains(body, no) {
			t.Errorf("%q shown with no target", no)
		}
	}
	body = palette(e, url.Values{"project": {"VAQ"}, "ticket": {"VAQ-1"}})
	before(t, body, "Change status…", "Change priority…", "Assign…", "Change milestone…", "Add tags…")
	for _, k := range []string{"s", "p", "a", "m", "l"} {
		if !strings.Contains(body, `data-palette-field="`+k+`"`) {
			t.Errorf("no field action %s", k)
		}
	}
	body = palette(e, url.Values{"project": {"VAQ"}, "selected": {"3"}, "list": {"1"}})
	before(t, body, "Change status of 3 tickets…", "Change priority of 3 tickets…", "Assign 3 tickets…", "Change milestone of 3 tickets…", "Add tags to 3 tickets…", "Save view…")
	if !strings.Contains(palette(e, url.Values{"selected": {"1"}, "list": {"1"}}), "Assign 1 ticket…") {
		t.Error("one ticket not named")
	}
	// Unknown contexts only drop themselves.
	body = palette(e, url.Values{"project": {"NOPE"}, "ticket": {"NOPE-9"}})
	if strings.Contains(body, "Change status") || strings.Contains(body, "NOPE Focus") || !strings.Contains(body, ">Inbox<") {
		t.Errorf("unknown context:\n%s", body)
	}
}

func TestPaletteQuery(t *testing.T) {
	e := paletteEnv(t)
	body := palette(e, url.Values{"q": {"VAQ-2"}})
	before(t, body, ">Tickets<", "/t/VAQ-2", `Search for &#34;VAQ-2&#34;`)
	if !strings.Contains(palette(e, url.Values{"q": {"inb"}}), `href="/inbox"`) {
		t.Error("inb doesn't match Inbox")
	}
	oth := palette(e, url.Values{"q": {"oth"}})
	if !strings.Contains(oth, `href="/p/OTH"`) {
		t.Error("oth doesn't match the key")
	}
	if !strings.Contains(palette(e, url.Values{"q": {"eclair"}}), `href="/p/OTH"`) || !strings.Contains(palette(e, url.Values{"q": {"Écl"}}), `href="/p/OTH"`) {
		t.Error("an accented name doesn't fold")
	}
	if !strings.Contains(palette(e, url.Values{"q": {"urg bu"}}), `href="/views/`) {
		t.Error("a view doesn't match by name")
	}
	last := palette(e, url.Values{"q": {"a b&c"}})
	if !strings.Contains(last, `href="/search?q=a+b%26c"`) {
		t.Errorf("search row:\n%s", last)
	}
	esc := palette(e, url.Values{"q": {"second"}})
	if strings.Contains(esc, "<script>") || !strings.Contains(esc, "&lt;script&gt;") {
		t.Errorf("title not escaped:\n%s", esc)
	}
	if !strings.Contains(palette(e, url.Values{"q": {"zzzz"}}), `Search for &#34;zzzz&#34;`) {
		t.Error("no search row for no match")
	}
}

func TestPaletteReads(t *testing.T) {
	e := paletteEnv(t)
	np := &navCountingDB{DBTX: e.DB.R, name: "ListNavProjects"}
	nv := &navCountingDB{DBTX: np, name: "ListViews"}
	e.Deps.R = gen.New(nv)
	e.Rebuild()
	c := e.Client()
	c.Get("/palette?q=first")
	if np.count() != 1 || nv.count() != 1 {
		t.Errorf("a query read projects %d times and views %d times", np.count(), nv.count())
	}
	r := c.Get("/palette")
	if np.count() != 2 || nv.count() != 2 {
		t.Errorf("an empty query: projects %d, views %d", np.count(), nv.count())
	}
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control %q", r.Header.Get("Cache-Control"))
	}
	if strings.Contains(r.Body, `uppercase">Tickets</li>`) {
		t.Error("an empty query searched")
	}
}

func TestPaletteHrefsLocal(t *testing.T) {
	e := paletteEnv(t)
	re := regexp.MustCompile(`href="([^"]*)"`)
	for _, q := range []url.Values{{}, {"q": {"a"}}, {"q": {"//evil.test"}}, {"q": {`"><x`}, "project": {"VAQ"}}} {
		for _, m := range re.FindAllStringSubmatch(palette(e, q), -1) {
			if !regexp.MustCompile(`^/[^/\\]`).MatchString(m[1]) {
				t.Errorf("href %q for %v", m[1], q)
			}
		}
	}
}

// TestPaletteGlobalHints: on a project's page g v and g a open the
// project's Live and Activity, so the global rows carry no key there.
func TestPaletteGlobalHints(t *testing.T) {
	e := paletteEnv(t)
	hint := regexp.MustCompile(`href="(/[a-z/A-Z]+)"[^>]*>[\s\S]*?(?:<span class="shrink-0 font-mono text-xs text-muted">([^<]*)</span>)?\s*</a>`)
	hints := func(body string) map[string]string {
		m := map[string]string{}
		for _, s := range hint.FindAllStringSubmatch(body, -1) {
			m[s[1]] = s[2]
		}
		return m
	}
	here := hints(palette(e, url.Values{"project": {"VAQ"}}))
	if here["/live"] != "" || here["/activity"] != "" || here["/p/VAQ/live"] != "g v" || here["/p/VAQ/activity"] != "g a" {
		t.Errorf("on a project: %v", here)
	}
	away := hints(palette(e, url.Values{}))
	if away["/live"] != "g v" || away["/activity"] != "g a" {
		t.Errorf("off a project: %v", away)
	}
}
