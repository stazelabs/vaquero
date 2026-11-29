package handlers_test

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// AA-R12: each section of a project's settings is its own page, in the one
// side list, with itself current; an unknown section is the 404 page.
func TestSettingsSections(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "T", Tags: []string{"ui"}}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	sections := []struct {
		path, label string
		want        []string
	}{
		{"/p/VAQ/settings", "General", []string{`action="/p/VAQ"`, `action="/p/VAQ/icon"`, `action="/p/VAQ/key"`}},
		{"/p/VAQ/settings/workflow", "Workflow", []string{`action="/p/VAQ/workflow"`}},
		{"/p/VAQ/settings/repository", "Repository", []string{`action="/p/VAQ/repo"`}},
		{"/p/VAQ/settings/statuses", "Statuses", []string{`action="/p/VAQ/statuses"`}},
		{"/p/VAQ/settings/milestones", "Milestones", []string{`action="/p/VAQ/milestones"`}},
		{"/p/VAQ/settings/tags", "Tags", []string{`/rename"`}},
		{"/p/VAQ/settings/links", "Links", []string{"No links yet."}},
		{"/p/VAQ/settings/archive", "Archive or delete", []string{`action="/p/VAQ/archive"`, `action="/p/VAQ/delete"`}},
	}
	all := []string{`action="/p/VAQ/icon"`, `action="/p/VAQ/key"`, `action="/p/VAQ/workflow"`, `action="/p/VAQ/repo"`, `action="/p/VAQ/statuses"`, `action="/p/VAQ/milestones"`, `action="/p/VAQ/archive"`, `action="/p/VAQ/delete"`}
	for _, s := range sections {
		r := c.Get(s.path)
		if r.Status != 200 {
			t.Errorf("%s: %d", s.path, r.Status)
			continue
		}
		contains(t, r.Body, append(s.want, "data-settings-nav", "<title>Vaquero settings · "+s.label+" · Vaquero</title>")...)
		// The side list names every section and marks this one current.
		for _, o := range sections {
			if !strings.Contains(r.Body, ">"+o.label+"\n") && !strings.Contains(r.Body, o.label) {
				t.Errorf("%s: side list lacks %s", s.path, o.label)
			}
		}
		cur := regexp.MustCompile(`<a[^>]*aria-current="page"[^>]*>`).FindAllString(r.Body, -1)
		var hit int
		for _, a := range cur {
			if strings.Contains(a, `href="`+s.path+`"`) {
				hit++
			}
		}
		if hit != 1 {
			t.Errorf("%s: %d current links in %q", s.path, hit, cur)
		}
		// A form of another section is not on this page.
		for _, a := range all {
			own := false
			for _, w := range s.want {
				own = own || w == a
			}
			if !own && s.path != "/p/VAQ/settings" && strings.Contains(r.Body, a) {
				t.Errorf("%s holds %s", s.path, a)
			}
		}
	}
	for _, path := range []string{"/p/VAQ/settings/bogus", "/p/VAQ/settings/Workflow/x"} {
		if r := c.Get(path); r.Status != 404 {
			t.Errorf("%s: %d", path, r.Status)
		}
	}
	// General has one address.
	if r := c.Get("/p/VAQ/settings/general"); r.Status != 301 || r.Location != "/p/VAQ/settings" {
		t.Errorf("general: %d %q", r.Status, r.Location)
	}
	// A key in any case redirects, keeping the section.
	if r := c.Get("/p/vaq/settings/tags"); r.Status != 301 || r.Location != "/p/VAQ/settings/tags" {
		t.Errorf("case: %d %q", r.Status, r.Location)
	}
}

// AA-R12: every settings post goes back to its own section, and a refusal
// shows there with its message.
func TestSettingsRedirects(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	oth, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	_ = oth
	for _, tags := range [][]string{{"bug", "extra"}, {"ui"}} {
		if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "T", Tags: tags}); err != nil {
			t.Fatal(err)
		}
	}
	ss := statuses(t, e, p)
	ms, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Launch"})
	if err != nil {
		t.Fatal(err)
	}
	tags, err := e.Deps.R.ListProjectTags(bg, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	tagID := map[string]string{}
	for _, tg := range tags {
		tagID[tg.Name] = tg.ID
	}
	c := e.Client()
	base := "/p/VAQ"
	section := func(s string) string { return base + "/settings/" + s }

	ok := []struct {
		name, path string
		form       url.Values
		to         string
	}{
		{"name", base, url.Values{"name": {"Vaquero 2"}, "description": {""}}, base + "/settings"},
		{"workflow", base + "/workflow", url.Values{"workflow": {"on"}}, section("workflow")},
		{"triage", base + "/triage-statuses", nil, section("workflow")},
		{"repo", base + "/repo", url.Values{"repo_path": {""}, "main_branch": {"main"}, "remote": {""}, "fetch_minutes": {"0"}}, section("repository")},
		{"fetch", base + "/repo/fetch", nil, section("repository")},
		{"status new", base + "/statuses", url.Values{"name": {"Parked"}, "category": {"backlog"}}, section("statuses")},
		{"status rename", base + "/statuses/" + ss[0].ID + "/rename", url.Values{"name": {"Fresh"}}, section("statuses")},
		{"status down", base + "/statuses/" + ss[0].ID + "/down", nil, section("statuses")},
		{"status up", base + "/statuses/" + ss[1].ID + "/up", nil, section("statuses")},
		{"milestone new", base + "/milestones", url.Values{"name": {"Beta"}}, section("milestones")},
		{"milestone edit", base + "/milestones/" + ms.ID, url.Values{"name": {"Launch 2"}, "due_on": {""}}, section("milestones")},
		{"milestone close", base + "/milestones/" + ms.ID + "/close", nil, section("milestones")},
		{"milestone reopen", base + "/milestones/" + ms.ID + "/reopen", nil, section("milestones")},
		{"tag rename", base + "/tags/" + tagID["bug"] + "/rename", url.Values{"name": {"defect"}}, section("tags")},
		{"tag delete", base + "/tags/" + tagID["extra"] + "/delete", nil, section("tags")},
		{"link new", base + "/links", url.Values{"kind": {"depends on"}, "project": {"OTH"}}, section("links")},
		{"archive", base + "/archive", nil, section("archive")},
		{"restore", base + "/restore", nil, section("archive")},
	}
	for _, tc := range ok {
		r := c.Post(tc.path, tc.form)
		if r.Status != 303 || r.Location != tc.to {
			t.Errorf("%s: %d %q, want %s", tc.name, r.Status, r.Location, tc.to)
		}
	}
	links, err := e.Deps.R.ListAllProjectLinks(bg)
	if err != nil || len(links) != 1 {
		t.Fatalf("%v %v", links, err)
	}
	if r := c.Post(base+"/links/"+links[0].ID+"/delete", nil); r.Status != 303 || r.Location != section("links") {
		t.Errorf("link delete: %d %q", r.Status, r.Location)
	}
	if r := c.Post(base+"/statuses/"+ss[0].ID+"/delete", nil); r.Status != 303 || r.Location != section("statuses") {
		t.Errorf("status delete: %d %q", r.Status, r.Location)
	}
	if r := c.Multipart("POST", base+"/icon", "", url.Values{"icon": {"glyph:rocket"}}, "", "", nil); r.Status != 303 || r.Location != base+"/settings" {
		t.Errorf("icon: %d %q", r.Status, r.Location)
	}

	// Refusals show their section again, with the message.
	refused := []struct {
		name, path string
		form       url.Values
		section    string
		msg        string
	}{
		{"status", base + "/statuses", url.Values{"name": {"Done"}, "category": {"done"}}, "statuses", "A status with that name exists."},
		{"milestone", base + "/milestones", url.Values{"name": {"Beta"}, "due_on": {"soon"}}, "milestones", "Use a date like 2026-12-31."},
		{"tag merge", base + "/tags/" + tagID["bug"] + "/rename", url.Values{"name": {"ui"}}, "tags", ""},
		{"link", base + "/links", url.Values{"kind": {"depends on"}, "project": {"VAQ"}}, "links", ""},
		{"repo", base + "/repo", url.Values{"repo_path": {""}, "main_branch": {"main"}, "remote": {""}, "fetch_minutes": {"lots"}}, "repository", "Fetch every 5 to 1440 minutes, or 0 for never."},
		{"workflow", base + "/workflow", url.Values{"workflow": {"on"}, "harness": {""}, "light": {"m"}, "design": {""}, "standard": {""}, "heavy": {""}}, "workflow", "Name the harness."},
		{"key", base + "/key", url.Values{"key": {"9"}}, "general", "Use 2 to 10 capital letters"},
		{"name", base, url.Values{"name": {" "}, "description": {""}}, "general", "Enter a name."},
	}
	for _, tc := range refused {
		r := c.Post(tc.path, tc.form)
		if tc.name == "tag merge" || tc.name == "link" {
			// These two have no field named in the table: the page is the check.
			if r.Status != 422 {
				t.Errorf("%s: %d", tc.name, r.Status)
			}
		} else if r.Status != 422 {
			t.Errorf("%s: %d", tc.name, r.Status)
			continue
		}
		if tc.msg != "" {
			contains(t, r.Body, tc.msg)
		}
		want := map[string]string{"general": "General", "statuses": "Statuses", "milestones": "Milestones", "tags": "Tags", "links": "Links", "repository": "Repository", "workflow": "Workflow"}[tc.section]
		contains(t, r.Body, "<title>Vaquero 2 settings · "+want+" · Vaquero</title>")
	}
	// The tag rename's merge offer and the link refusal keep their words.
	r := c.Post(base+"/tags/"+tagID["bug"]+"/rename", url.Values{"name": {"ui"}})
	contains(t, r.Body, "VAQ already has the tag ui.", `name="merge"`, `data-confirm="Merge`)
	_ = os.TempDir
	_ = filepath.Join
}

// AA-R12: admin and project settings draw the one side list.
func TestAdminSharesTheLayout(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	nav := regexp.MustCompile(`(?s)<nav[^>]*data-settings-nav[^>]*>.*?</nav>`)
	shape := func(body string) string {
		n := nav.FindString(body)
		n = regexp.MustCompile(`(?s)<svg.*?</svg>`).ReplaceAllString(n, "")
		n = regexp.MustCompile(`href="[^"]*"`).ReplaceAllString(n, `href=""`)
		n = regexp.MustCompile(`aria-label="[^"]*"`).ReplaceAllString(n, `aria-label=""`)
		n = regexp.MustCompile(`>[^<>]*<`).ReplaceAllString(n, `><`)
		return regexp.MustCompile(`\s+`).ReplaceAllString(n, "")
	}
	admin := c.Get("/admin").Body
	set := c.Get("/p/VAQ/settings").Body
	if nav.FindString(admin) == "" || nav.FindString(set) == "" {
		t.Fatal("a page has no data-settings-nav")
	}
	contains(t, nav.FindString(admin), `aria-label="Admin"`, "Overview", "MCP activity")
	contains(t, nav.FindString(set), `aria-label="Settings"`, "Archive or delete")
	// The same rows, whatever their count: compare one row's markup.
	row := regexp.MustCompile(`(?s)<li>.*?</li>`)
	a, s := row.FindString(nav.FindString(admin)), row.FindString(nav.FindString(set))
	if shape(`<nav data-settings-nav>`+a+`</nav>`) != shape(`<nav data-settings-nav>`+s+`</nav>`) {
		t.Errorf("rows differ:\n%s\n%s", a, s)
	}
	for _, p := range []string{"/admin/backups", "/admin/tokens", "/admin/mcp"} {
		contains(t, c.Get(p).Body, "data-settings-nav")
	}
}

// AA-R13: quick settings is the settings page's two forms.
func TestQuickSettingsComponents(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	home := c.Get("/").Body
	contains(t, home, `data-project-details-form`, `action="/p/VAQ?return=/"`)
	lacks(t, home, `data-project-icon-form`)
	icon := c.Get("/p/VAQ/icon/choices").Body
	contains(t, icon, `data-project-icon-form`, `action="/p/VAQ/icon?return=/"`, `value="glyph:rocket"`)
	// The settings page draws the same two forms, posting without a return.
	set := c.Get("/p/VAQ/settings").Body
	contains(t, set, `data-project-details-form`, `data-project-icon-form`, `action="/p/VAQ"`, `action="/p/VAQ/icon"`)
	// A refused name re-renders the projects page with the panel open.
	r := c.Post("/p/VAQ?return=/", url.Values{"name": {" "}, "description": {"Typed"}})
	if r.Status != 422 {
		t.Fatal(r.Status)
	}
	panel := regexp.MustCompile(`(?s)<details[^>]*data-quick-settings="VAQ"[^>]*>`).FindString(r.Body)
	if !strings.Contains(panel, " open") {
		t.Fatalf("panel not open: %q", panel)
	}
	contains(t, r.Body, "Enter a name.", ">Typed</textarea>", `data-project-icon-form`)
}

// AA-R12: no template or handler links to a settings anchor.
func TestNoSettingsAnchors(t *testing.T) {
	re := regexp.MustCompile(`/settings#`)
	for _, dir := range []string{".", "../templates"} {
		files, err := filepath.Glob(filepath.Join(dir, "*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, "_templ.go") || !(strings.HasSuffix(f, ".go") || strings.HasSuffix(f, ".templ")) {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if re.Match(b) {
				t.Errorf("%s links a settings anchor", f)
			}
		}
	}
}
