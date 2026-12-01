package handlers_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

var bg = context.Background()

func contains(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("page lacks %q", w)
		}
	}
}

// project makes project VAQ through core.
func project(t *testing.T, e *webtest.Env) gen.Project {
	t.Helper()
	p, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func statuses(t *testing.T, e *webtest.Env, p gen.Project) []gen.Status {
	t.Helper()
	ss, err := e.Deps.R.ListStatuses(bg, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ss
}

func TestEmptyHome(t *testing.T) {
	r := webtest.New(t).Client().Get("/")
	if r.Status != 200 {
		t.Fatal(r.Status)
	}
	contains(t, r.Body, "No projects yet.", `href="/projects/new"`)
}

func TestCreateProjectFlow(t *testing.T) {
	c := webtest.New(t).Client()
	if r := c.Get("/projects/new"); r.Status != 200 {
		t.Fatal(r.Status)
	}
	r := c.Post("/projects", url.Values{"key": {"vaq"}, "name": {"Vaquero"}, "description": {"Herds the chaos."}})
	if r.Status != 303 || r.Location != "/p/VAQ" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	page := c.Follow(r)
	contains(t, page.Body, "Project created.", "Vaquero", `id="focus"`, "Nothing ready.")
	contains(t, c.Get("/p/VAQ/board").Body, "Backlog", "Todo", "In progress", "In review", "Done", "Cancelled")
	home := c.Get("/")
	contains(t, home.Body, "VAQ", "Vaquero", `href="/p/VAQ"`)
}

func TestCreateProjectInvalidKeepsInput(t *testing.T) {
	r := webtest.New(t).Client().Post("/projects", url.Values{"key": {"9x"}, "name": {"My name"}})
	if r.Status != 422 {
		t.Fatal(r.Status)
	}
	contains(t, r.Body, "Use 2 to 10 capital letters or digits, starting with a letter.", `value="My name"`, `value="9X"`)
}

func TestProjectKeyCaseRedirect(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	r := e.Client().Get("/p/vaq/settings")
	if r.Status != 301 || r.Location != "/p/VAQ/settings" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
}

func TestProjectKeyCaseRedirectKeepsQuery(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	r := e.Client().Get("/p/vaq/new?parent=VAQ-1")
	if r.Status != 301 || r.Location != "/p/VAQ/new?parent=VAQ-1" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
}

func TestUnknownProjectRedirects(t *testing.T) {
	c := webtest.New(t).Client()
	r := c.Get("/p/NOPE")
	if r.Status != 303 || r.Location != "/" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "No project NOPE.")
}

func TestProjectUpdate(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	r := c.Post("/p/VAQ", url.Values{"name": {"Renamed"}, "description": {""}})
	if r.Status != 303 {
		t.Fatal(r.Status)
	}
	contains(t, c.Follow(r).Body, "Project saved.", "Renamed")
	if r := c.Post("/p/VAQ", url.Values{"name": {" "}}); r.Status != 422 {
		t.Fatal(r.Status)
	}
}

func TestStatusSettings(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()
	r := c.Post("/p/VAQ/statuses", url.Values{"name": {"Blocked"}, "category": {"in_progress"}})
	if r.Status != 303 || r.Location != "/p/VAQ/settings/statuses" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Status added.", "Blocked")

	ss := statuses(t, e, p)
	c.Post("/p/VAQ/statuses/"+ss[0].ID+"/rename", url.Values{"name": {"Icebox"}})
	c.Post("/p/VAQ/statuses/"+ss[0].ID+"/down", nil)
	ss = statuses(t, e, p)
	if ss[0].Name != "Todo" || ss[1].Name != "Icebox" {
		t.Fatalf("%s, %s", ss[0].Name, ss[1].Name)
	}

	// Deleting a status in use is refused with a toast.
	if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	r = c.Post("/p/VAQ/statuses/"+ss[0].ID+"/delete", nil)
	if r.Status != 303 {
		t.Fatal(r.Status)
	}
	contains(t, c.Follow(r).Body, "Move this status&#39;s tickets first.")
}

func TestMilestoneSettings(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()
	r := c.Post("/p/VAQ/milestones", url.Values{"name": {"Launch"}, "due_on": {"2026-12-31"}})
	contains(t, c.Follow(r).Body, "Milestone added.", "Launch", "Dec 31, 2026")
	ms, _ := e.Deps.R.ListMilestones(bg, p.ID)
	r = c.Post("/p/VAQ/milestones/"+ms[0].ID, url.Values{"name": {"Launch"}, "due_on": {"soon"}})
	contains(t, r.Body, "Use a date like 2026-12-31.")
	c.Post("/p/VAQ/milestones/"+ms[0].ID+"/close", nil)
	if m, _ := e.Deps.R.GetMilestone(bg, ms[0].ID); !m.ClosedAt.Valid {
		t.Fatal("not closed")
	}
	c.Post("/p/VAQ/milestones/"+ms[0].ID+"/reopen", nil)
	if m, _ := e.Deps.R.GetMilestone(bg, ms[0].ID); m.ClosedAt.Valid {
		t.Fatal("not reopened")
	}
}

// A refused status or milestone form re-renders settings with 422, the
// field's message and what was typed.
func TestSettingsFormsKeepTypedValues(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()
	m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Launch"})
	if err != nil {
		t.Fatal(err)
	}
	ss := statuses(t, e, p)

	r := c.Post("/p/VAQ/statuses", url.Values{"name": {"tODO"}, "category": {"in_review"}})
	if r.Status != 422 {
		t.Fatalf("new status: %d", r.Status)
	}
	contains(t, r.Body, "A status with that name exists.", `value="tODO"`, `value="in_review" selected`)
	// Each message is tied to its field, and the field says it is invalid.
	contains(t, r.Body, `aria-invalid="true" aria-describedby="f-status-name-error"`, `id="f-status-name-error"`)

	r = c.Post("/p/VAQ/statuses/"+ss[0].ID+"/rename", url.Values{"name": {"dOnE"}})
	if r.Status != 422 {
		t.Fatalf("rename: %d", r.Status)
	}
	contains(t, r.Body, "A status with that name exists.", `value="dOnE"`)
	contains(t, r.Body, `aria-describedby="s-`+ss[0].ID+`-error"`, `id="s-`+ss[0].ID+`-error"`)

	r = c.Post("/p/VAQ/milestones", url.Values{"name": {"Beta"}, "due_on": {"soon"}})
	if r.Status != 422 {
		t.Fatalf("new milestone: %d", r.Status)
	}
	contains(t, r.Body, "Use a date like 2026-12-31.", `value="Beta"`, `value="soon"`)

	r = c.Post("/p/VAQ/milestones/"+m.ID, url.Values{"name": {"Launch two"}, "due_on": {"later"}})
	if r.Status != 422 {
		t.Fatalf("edit milestone: %d", r.Status)
	}
	contains(t, r.Body, "Use a date like 2026-12-31.", `value="Launch two"`, `value="later"`)
}

func TestArchiveHidesFromList(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	r := c.Post("/p/VAQ/archive", nil)
	contains(t, c.Follow(r).Body, "Project archived.")
	home := c.Get("/")
	contains(t, home.Body, "Archived")
	c.Post("/p/VAQ/restore", nil)
	if p, _ := e.Deps.R.GetProjectByKey(bg, "VAQ"); p.ArchivedAt.Valid {
		t.Fatal("not restored")
	}
}

func TestProjectPageListsTicketsByStatus(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "Fix the gate", Priority: 2, Tags: []string{"ui"}}); err != nil {
		t.Fatal(err)
	}
	r := e.Client().Get("/p/VAQ/board")
	contains(t, r.Body, "VAQ-1", "Fix the gate", "High", "ui", `href="/t/VAQ-1"`, `href="/p/VAQ/new"`, "No tickets.")
}

func TestKeyChangeFlow(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	c := e.Client()
	contains(t, c.Get("/p/VAQ/settings").Body, `action="/p/VAQ/key"`, "will stop working", `data-confirm="Change the key of VAQ? Ticket links, branch names and commit messages that use VAQ stop working."`)
	r := c.Post("/p/VAQ/key", url.Values{"key": {"vq"}})
	if r.Status != 303 || r.Location != "/p/VQ/settings" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Key changed to VQ.")
	contains(t, c.Follow(c.Get("/t/VAQ-1")).Body, "No ticket VAQ-1.")
	if r := c.Get("/t/VQ-1"); r.Status != 200 {
		t.Fatalf("VQ-1: %d", r.Status)
	}
	// A refusal shows under the key box, with what was typed.
	r = c.Post("/p/VQ/key", url.Values{"key": {"9"}})
	if r.Status != 422 {
		t.Fatalf("refused key: %d", r.Status)
	}
	contains(t, r.Body, "Use 2 to 10 capital letters", `value="9"`)
}

func TestDeleteFlow(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	c := e.Client()
	contains(t, c.Get("/p/VAQ/settings/archive").Body, `action="/p/VAQ/delete"`, "Type VAQ to delete")
	r := c.Post("/p/VAQ/delete", url.Values{"confirm": {"VAQ"}})
	if r.Status != 303 || r.Location != "/" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Project VAQ deleted. A backup was saved first.")
	contains(t, c.Follow(c.Get("/p/VAQ")).Body, "No project VAQ.")
	entries, err := os.ReadDir(e.Deps.BackupDir)
	if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "vaquero-") {
		t.Fatalf("backups: %v %v", entries, err)
	}
}

func TestDeleteWrongConfirmation(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	r := c.Post("/p/VAQ/delete", url.Values{"confirm": {"nope"}})
	contains(t, c.Follow(r).Body, "Type VAQ to confirm.")
	if _, err := e.Deps.R.GetProjectByKey(bg, "VAQ"); err != nil {
		t.Fatal("deleted anyway")
	}
}

// Review Focus 5.
func TestDeleteWhenSnapshotFails(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.Deps.BackupDir = filepath.Join(blocker, "backups") // under a file: can't be created
	e.Rebuild()
	c := e.Client()
	r := c.Post("/p/VAQ/delete", url.Values{"confirm": {"VAQ"}})
	if r.Status != 303 || r.Location != "/p/VAQ/settings/archive" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Couldn&#39;t save a backup in ", ", so nothing was deleted.")
	if _, err := e.Deps.R.GetProjectByKey(bg, "VAQ"); err != nil {
		t.Fatal("deleted without a backup")
	}
}

// An open board or list whose project was deleted or re-keyed elsewhere
// reloads (and shows why) instead of swapping in another page.
func TestLiveRefreshOfMissingProject(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	for _, path := range []string{"/p/GONE/board", "/p/GONE/list"} {
		r := c.GetHX(path)
		if r.Status != 200 || r.Header.Get("HX-Refresh") != "true" {
			t.Errorf("%s: %d %v", path, r.Status, r.Header.Get("HX-Refresh"))
		}
		// Nothing is queued: a delete's own redirect could otherwise pick
		// the cookie up in place of its toast (VAQ-281).
		if strings.Contains(strings.Join(r.Header.Values("Set-Cookie"), ";"), "vq_flash") {
			t.Errorf("%s: the refresh queued a toast", path)
		}
	}
	// A gone ticket's live refresh reloads too, never swapping the home page in.
	r := c.GetHX("/t/GONE-9")
	if r.Status != 200 || r.Header.Get("HX-Refresh") != "true" || strings.Contains(strings.Join(r.Header.Values("Set-Cookie"), ";"), "vq_flash") {
		t.Errorf("gone ticket: %d %v", r.Status, r.Header.Get("HX-Refresh"))
	}
	if r := c.Get("/t/GONE-9"); r.Status != 303 || r.Location != "/" {
		t.Errorf("gone ticket page: %d %q", r.Status, r.Location)
	}
}

// Two deletes in the same second both get their own backup.
func TestTwoDeletesInOneSecond(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	if _, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	for _, key := range []string{"VAQ", "OTH"} {
		r := c.Post("/p/"+key+"/delete", url.Values{"confirm": {key}})
		if r.Status != 303 || r.Location != "/" {
			t.Fatalf("%s: %d %q", key, r.Status, r.Location)
		}
	}
	if entries, _ := os.ReadDir(e.Deps.BackupDir); len(entries) != 2 {
		t.Fatalf("%d backups", len(entries))
	}
}

// Each settings field has its own id on every section, so every label
// names one field.
func TestSettingsFieldIDsUnique(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	if _, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "x"}); err != nil {
		t.Fatal(err)
	}
	for _, sec := range []string{"", "/workflow", "/repository", "/statuses", "/milestones", "/tags", "/links", "/archive"} {
		page := e.Client().Get("/p/VAQ/settings" + sec).Body
		seen := map[string]bool{}
		for _, m := range regexp.MustCompile(` id="([^"]+)"`).FindAllStringSubmatch(page, -1) {
			if seen[m[1]] {
				t.Errorf("%s: id %q is used twice", sec, m[1])
			}
			seen[m[1]] = true
		}
	}
}

// VAQ-19: the settings form edits a milestone's description too.
func TestMilestoneSettingsEditDescription(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()
	m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Launch", Description: "The first cut."})
	if err != nil {
		t.Fatal(err)
	}
	page := c.Get("/p/VAQ/settings/milestones")
	contains(t, page.Body, `id="m-desc-`+m.ID+`"`, `name="description"`, "The first cut.</textarea>")

	seq := seqNow(t, e)
	r := c.Post("/p/VAQ/milestones/"+m.ID, url.Values{"name": {"Launch"}, "description": {"Board and list."}, "due_on": {""}})
	if r.Status != 303 {
		t.Fatalf("%d", r.Status)
	}
	contains(t, c.Follow(r).Body, "Milestone saved.", "Board and list.</textarea>")
	if got, _ := e.Deps.R.GetMilestone(bg, m.ID); got.Description != "Board and list." {
		t.Fatalf("%q", got.Description)
	}
	oneEvent(t, e, seq, "milestone.updated", "Owner")

	// A refused save keeps the typed description.
	r = c.Post("/p/VAQ/milestones/"+m.ID, url.Values{"name": {"Launch"}, "description": {"Typed, not saved."}, "due_on": {"soon"}})
	if r.Status != 422 {
		t.Fatalf("%d", r.Status)
	}
	contains(t, r.Body, "Typed, not saved.</textarea>")

	// A form without the field (a page from before it) keeps the description.
	c.Post("/p/VAQ/milestones/"+m.ID, url.Values{"name": {"Launch 1"}, "due_on": {""}})
	if got, _ := e.Deps.R.GetMilestone(bg, m.ID); got.Name != "Launch 1" || got.Description != "Board and list." {
		t.Fatalf("%+v", got)
	}
}

// VAQ-102: the projects page shows each project as a card, with its
// description, counts, open milestone and last change.
func TestProjectsPageCardsShowStats(t *testing.T) {
	e := webtest.New(t)
	p, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero", Description: "Herds the chaos."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	ss := statuses(t, e, p)
	byCat := map[string]string{}
	for _, s := range ss {
		if byCat[s.Category] == "" {
			byCat[s.Category] = s.ID
		}
	}
	m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Beta launch"})
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []core.TicketInput{
		{Title: "Ready one", MilestoneID: m.ID},
		{Title: "Under review", StatusID: byCat["in_review"]},
		{Title: "Shipped", StatusID: byCat["done"], MilestoneID: m.ID},
	} {
		if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, in); err != nil {
			t.Fatal(err)
		}
	}
	r := e.Client().Get("/")
	if r.Status != 200 {
		t.Fatal(r.Status)
	}
	card := regexp.MustCompile(`(?s)<li[^>]*data-project-card="VAQ".*?</li>`).FindString(r.Body)
	if card == "" {
		t.Fatalf("no VAQ card:\n%s", r.Body)
	}
	contains(t, r.Body, `data-projects-view="cards"`)
	contains(t, card, "Vaquero", "Herds the chaos.", "data-monogram", "1 ready", "1 in review", "2 open", "Beta launch", "1 of 2 done", "Just now", `href="/p/VAQ/settings"`, "All settings")
	other := regexp.MustCompile(`(?s)<li[^>]*data-project-card="OTH".*?</li>`).FindString(r.Body)
	contains(t, other, "No open milestone", "0 ready")
}

// VAQ-102: ?view=list switches to the list and the cookie remembers it;
// ?view=cards switches back, and an unknown view changes nothing.
func TestProjectsViewCookieRemembersList(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	if r := c.Get("/"); !strings.Contains(r.Body, `data-projects-view="cards"`) {
		t.Fatal("cards is not the default")
	}
	r := c.Get("/?view=list")
	if !strings.Contains(r.Body, `data-projects-view="list"`) || !strings.Contains(r.Body, `data-project-row="VAQ"`) {
		t.Fatal("?view=list shows no list")
	}
	if ck := r.Header.Get("Set-Cookie"); !strings.Contains(ck, "vq_projects_view=list") || !strings.Contains(ck, "HttpOnly") || !strings.Contains(ck, "SameSite=Lax") {
		t.Fatalf("cookie %q", ck)
	}
	if r := c.Get("/"); !strings.Contains(r.Body, `data-projects-view="list"`) {
		t.Fatal("the list is not remembered")
	}
	if r := c.Get("/?view=bogus"); !strings.Contains(r.Body, `data-projects-view="list"`) || r.Header.Get("Set-Cookie") != "" {
		t.Fatal("an unknown view changed the view")
	}
	c.Get("/?view=cards")
	if r := c.Get("/"); !strings.Contains(r.Body, `data-projects-view="cards"`) {
		t.Fatal("cards is not remembered")
	}
}

// VAQ-102: quick settings post to the settings handlers with ?return=/ and
// come back to the projects page with a toast; a refused name re-renders
// the projects page with its panel open and the message. Only "/" is
// honoured as a return address.
func TestQuickSettingsSavesAndReturns(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()
	contains(t, c.Get("/").Body, `action="/p/VAQ?return=/"`)
	contains(t, c.Get("/p/VAQ/icon/choices").Body, `action="/p/VAQ/icon?return=/"`)
	r := c.Post("/p/VAQ?return=/", url.Values{"name": {"Vaquero tracker"}, "description": {"Herds the chaos."}})
	if r.Status != 303 || r.Location != "/" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Project saved.", "Vaquero tracker", "Herds the chaos.")
	got, _ := e.Deps.R.GetProject(bg, p.ID)
	if got.Name != "Vaquero tracker" || got.Description != "Herds the chaos." {
		t.Fatalf("%+v", got)
	}

	r = c.Post("/p/VAQ?return=/", url.Values{"name": {"  "}, "description": {"Typed"}})
	if r.Status != 422 {
		t.Fatal(r.Status)
	}
	panel := regexp.MustCompile(`(?s)<details[^>]*data-quick-settings="VAQ"[^>]*>`).FindString(r.Body)
	if !strings.Contains(panel, " open") {
		t.Fatalf("the refused panel is not open: %q", panel)
	}
	contains(t, r.Body, "Enter a name.", ">Typed</textarea>", `data-projects-view="cards"`)

	r = c.Multipart("POST", "/p/VAQ/icon?return=/", "", url.Values{"icon": {"glyph:rocket"}}, "", "", nil)
	if r.Status != 303 || r.Location != "/" {
		t.Fatalf("icon: %d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Icon saved.", `data-glyph="rocket"`)

	// Any other return address goes to settings as before.
	for _, ret := range []string{"//evil.example", "https://evil.example/", "/p/OTH"} {
		r = c.Post("/p/VAQ?return="+url.QueryEscape(ret), url.Values{"name": {"Vaquero"}, "description": {""}})
		if r.Status != 303 || r.Location != "/p/VAQ/settings" {
			t.Fatalf("return %q: %d %q", ret, r.Status, r.Location)
		}
	}
}

// Final review: the quick settings icon grid (about 40 glyphs a project)
// loads when its part opens, from /p/{key}/icon/choices; a refused name
// re-renders it inline in the open panel. A stored image the project has
// switched away from is offered again.
func TestQuickSettingsIconLoadsOnDemand(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()
	home := c.Get("/").Body
	contains(t, home, `data-quick-icon`, `hx-get="/p/VAQ/icon/choices"`, `hx-trigger="toggle once"`)
	lacks(t, home, `value="glyph:rocket"`)
	r := c.Get("/p/VAQ/icon/choices")
	if r.Status != 200 || strings.Contains(r.Body, "<html") {
		t.Fatalf("%d %.80q", r.Status, r.Body)
	}
	contains(t, r.Body, `action="/p/VAQ/icon?return=/"`, `value="glyph:rocket"`, `value="monogram"`, `id="q-icon-VAQ"`)
	lacks(t, r.Body, `value="image"`)
	if r := c.Get("/p/vaq/icon/choices"); r.Status != 301 {
		t.Fatalf("lower case: %d", r.Status)
	}

	// An uploaded image, then back to the monogram: the image is offered.
	if _, err := e.Deps.Core.SetProjectIcon(bg, e.Deps.Actor.ID, p.ID, "image", "", &core.IconImage{Data: pngBytes}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.SetProjectIcon(bg, e.Deps.Actor.ID, p.ID, "monogram", "", nil); err != nil {
		t.Fatal(err)
	}
	contains(t, c.Get("/p/VAQ/icon/choices").Body, `value="image"`)

	// A refused name shows the grid inline in the open panel.
	r = c.Post("/p/VAQ?return=/", url.Values{"name": {""}})
	if r.Status != 422 {
		t.Fatal(r.Status)
	}
	contains(t, r.Body, `value="glyph:rocket"`, `value="image"`)
}

// VAQ-201: the workflow section says the gate is the owner's, as the
// repository section does.
func TestSettingsSaysWorkflowIsTheOwners(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	contains(t, e.Client().Get("/p/VAQ/settings/workflow").Body, "Only the owner turns the workflow on or off and changes the tier map.")
}
