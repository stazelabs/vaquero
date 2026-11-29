package handlers_test

import (
	"html"
	"net/url"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// TestRefAddWeb (VAQ-175): references are added from the References tab.
// Core's refusals show under their fields.
func TestRefAddWeb(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Refs"})
	c := e.Client()

	page := c.Get("/t/VAQ-1")
	contains(t, page.Body, "Add reference", `name="target"`, `name="anchor"`, `name="label"`, `name="kind"`,
		"Only URLs are taken until this project&#39;s repository is set.")

	// A URL is saved, and the part and the tab's count answer.
	r := c.PostHX("/t/VAQ-1/refs", url.Values{"kind": {"spec"}, "target": {"https://example.com/spec"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, `id="ref-part"`, "https://example.com/spec", `hx-swap-oob="true"`)

	// Userinfo is refused under Target.
	r = c.PostHX("/t/VAQ-1/refs", url.Values{"kind": {"spec"}, "target": {"https://u:p@example.com/x"}})
	contains(t, r.Body, "Leave the user name and password out of the URL.", `aria-invalid="true"`, "https://u:p@example.com/x")

	// A repo path with no repo set is refused under Target, the form open.
	before := eventCount(t, e)
	r = c.PostHX("/t/VAQ-1/refs", url.Values{"kind": {"design"}, "target": {"docs/a.md"}, "anchor": {"top"}})
	contains(t, html.UnescapeString(r.Body), "Set the project's repository first.", `aria-invalid="true"`, `<details data-ref-add open`)
	if eventCount(t, e) != before {
		t.Fatal("a refused reference wrote an event")
	}

	// A repeat is refused.
	r = c.PostHX("/t/VAQ-1/refs", url.Values{"kind": {"spec"}, "target": {"https://example.com/spec"}})
	contains(t, r.Body, "VAQ-1 already references https://example.com/spec.")

	// A bad anchor is refused.
	r = c.PostHX("/t/VAQ-1/refs", url.Values{"kind": {"spec"}, "target": {"https://example.com/y"}, "anchor": {"Bad Anchor"}})
	contains(t, r.Body, "Use a heading anchor")

	// With a repository, a repo path with an anchor is saved.
	repo := gittest.Repo(t)
	repo.WriteCommit("a.md", "a", "first")
	path, main := repo.Dir, "main"
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{RepoPath: &path, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	r = c.PostHX("/t/VAQ-1/refs", url.Values{"kind": {"design"}, "target": {"docs/a.md"}, "anchor": {"top"}, "label": {"The design"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, "The design", "#top")
	lacks(t, r.Body, "Only URLs are taken")
	contains(t, r.Body, "A path in the repository")
	refs, err := e.Deps.R.ListTicketRefs(bg, tk.ID)
	if err != nil || len(refs) != 2 {
		t.Fatalf("%v %v", refs, err)
	}

	// Without htmx: 303 to the tab; a refusal is the page, 422.
	r = c.Post("/t/VAQ-1/refs", url.Values{"kind": {"other"}, "target": {"https://example.com/z"}})
	if r.Status != 303 || r.Location != "/t/VAQ-1#references" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	r = c.Post("/t/VAQ-1/refs", url.Values{"kind": {"other"}, "target": {""}})
	if r.Status != 422 {
		t.Fatalf("%d", r.Status)
	}
	contains(t, r.Body, "Enter a repo path or a URL.")
}
