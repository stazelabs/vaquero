package handlers_test

import (
	"html"
	"os"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

// The Docs page: Markdown files on main by folder (root first), then the
// repo paths tickets reference.
func TestDocsPage(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.Write("docs/a.md", "a\n")
	repo.Write("docs/sub/c.markdown", "c\n")
	repo.Write("docs/z.MD", "z\n")
	repo.Write("docs/notes.txt", "n\n")
	repo.Write("evil/<b>x.md", "x\n")
	repo.Commit("docs")
	t1, _, _ := e.Deps.Core.ResolveTicket(bg, e.Deps.R, core.TicketKey{Project: "VAQ", Number: 1})
	t2, _, _ := e.Deps.Core.ResolveTicket(bg, e.Deps.R, core.TicketKey{Project: "VAQ", Number: 2})
	for _, tk := range []string{t1.ID, t2.ID} {
		if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, tk, core.RefInput{Kind: "spec", Target: "docs/a.md"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, t1.ID, core.RefInput{Kind: "other", Target: "https://example.com/x"}); err != nil {
		t.Fatal(err)
	}
	r := c.Get("/p/VAQ/docs")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	b := r.Body
	contains(t, b, `href="/p/VAQ/files/README.md"`, `href="/p/VAQ/files/docs/a.md"`, `href="/p/VAQ/files/docs/sub/c.markdown"`,
		`href="/p/VAQ/files/docs/z.MD"`, "Top level", "Referenced by tickets", `href="/t/VAQ-1"`, `href="/t/VAQ-2"`)
	lacks(t, b, "notes.txt", "example.com", "<b>x", "Showing the first")
	if i, j := strings.Index(b, "Top level"), strings.Index(b, `href="/p/VAQ/files/docs/a.md"`); i < 0 || j < 0 || i > j {
		t.Fatalf("root not first: %d %d", i, j)
	}
	if i, j := strings.Index(b, `href="/p/VAQ/files/README.md"`), strings.Index(b, `href="/p/VAQ/files/docs/a.md"`); i > j {
		t.Fatalf("the top level's file after a folder's: %d %d", i, j)
	}
	if n := strings.Count(b, "data-docs-group"); n != 4 {
		t.Fatalf("%d groups, want 4 (top level, docs, docs/sub, evil)", n)
	}
	contains(t, b, "&lt;b&gt;x.md")
	if c.Get("/p/vaq/docs").Status != 301 {
		t.Fatal("lower-case key not redirected")
	}
}

func TestDocsPageEmptyStates(t *testing.T) {
	e, c, _ := apiWorld(t)
	contains(t, html.UnescapeString(c.Get("/p/VAQ/docs").Body), "Set this project's repository in settings to see its documents.", `href="/p/VAQ/settings/repository"`)

	r := gittest.Repo(t)
	r.WriteCommit("main.go", "package main\n", "code")
	setRepo(t, e, r.Dir)
	contains(t, c.Get("/p/VAQ/docs").Body, "No Markdown files on main.")

	// No git: the page says so.
	git := e.Deps.Git
	e.Deps.Git, e.Deps.Core.Git = nil, nil
	e.Rebuild()
	contains(t, html.UnescapeString(c.Get("/p/VAQ/docs").Body), "Git isn't installed.")
	e.Deps.Git, e.Deps.Core.Git = git, git
	e.Rebuild()

	// Main gone since the settings were saved (a branch with no commit
	// yet is no branch to git): no Markdown files on main.
	r.Git("branch", "-m", "main", "trunk")
	b := c.Get("/p/VAQ/docs").Body
	contains(t, b, "No Markdown files on main.")
	lacks(t, b, "Can&#39;t read")
	r.Git("branch", "-m", "trunk", "main")

	if err := os.RemoveAll(r.Dir); err != nil {
		t.Fatal(err)
	}
	contains(t, c.Get("/p/VAQ/docs").Body, "Can&#39;t read the repository at "+r.Dir)
}

// A project's Docs sits with its views in the sidebar, marked on its page.
func TestSidebarDocs(t *testing.T) {
	_, c, _ := apiWorld(t)
	page := c.Get("/p/VAQ/docs").Body
	side := sidebar(t, page)
	contains(t, side, `href="/p/VAQ/docs" data-nav-view="docs"`)
	if v := markedViews(side); len(v) != 1 || v[0] != "docs" {
		t.Fatalf("marked %v", v)
	}
	contains(t, page, `aria-current="page"`)
}
