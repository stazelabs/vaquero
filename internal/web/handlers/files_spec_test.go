package handlers_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

const specDoc = "# Spec\n\n## Alpha\n\nText.\n\n## Beta\n\nText.\n\n## Gamma\n\nText.\n"

// VAQ-151: a Markdown file's page lists the tickets that reference it,
// by heading, with stray anchors last.
func TestFileViewSpecPanel(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("docs/spec.md", specDoc, "spec")
	p := mustProject(t, e)
	add := func(title, body, anchor string) {
		tk := ticket(t, e, p, core.TicketInput{Title: title, Body: body})
		if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, tk.ID, core.RefInput{Kind: "spec", Target: "docs/spec.md", Anchor: anchor}); err != nil {
			t.Fatal(err)
		}
		if body != "" {
			if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, tk.ID, 1, "met", nil, "checked"); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("Whole file work", "", "")
	add("Beta work", "## Acceptance criteria\n\n- One\n- Two\n- Three\n", "beta")
	add("Lost work", "", "gone-heading")
	r := c.Get("/p/VAQ/files/docs/spec.md")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, "data-spec-panel", "Tickets", "Whole file work", "Beta work", "Lost work", "No ticket", "Headings not in this file", "1/3", "VAQ-4", "/t/VAQ-5")
	if !strings.Contains(r.Body, "Backlog") && !strings.Contains(r.Body, "Todo") {
		t.Fatalf("no status name: %s", r.Body)
	}
	order := []string{"Whole file work", "Alpha", "Beta work", "Gamma", "Headings not in this file", "Lost work"}
	i := strings.Index(r.Body, "data-spec-panel")
	for _, s := range order {
		j := strings.Index(r.Body[i:], s)
		if j < 0 {
			t.Fatalf("%q missing or out of order", s)
		}
		i += j
	}
	if n := strings.Count(r.Body[strings.Index(r.Body, "data-spec-panel"):], "No ticket"); n != 3 {
		t.Fatalf("No ticket %d times, want 3", n)
	}
}

func TestFileViewSpecPanelAbsent(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("docs/spec.md", specDoc, "spec")
	repo.WriteCommit("docs/other.md", "# Other\n", "other")
	tk := ticket(t, e, mustProject(t, e), core.TicketInput{Title: "Spec work"})
	if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, tk.ID, core.RefInput{Kind: "spec", Target: "docs/spec.md"}); err != nil {
		t.Fatal(err)
	}
	lacks(t, c.Get("/p/VAQ/files/docs/other.md").Body, "data-spec-panel")
	lacks(t, c.Get("/p/VAQ/files/docs/spec.md?at=main").Body, "data-spec-panel")
	contains(t, c.Get("/p/VAQ/files/docs/spec.md").Body, "data-spec-panel")
}

// specPanelHTML is the page's Tickets panel, or "" when it has none.
func specPanelHTML(body string) string {
	i := strings.Index(body, "data-spec-panel")
	if i < 0 {
		return ""
	}
	j := strings.Index(body[i:], "</section>")
	return body[i : i+j]
}

// VAQ-336: a ticket that references the whole file and a heading is listed
// under both; each row carries the ticket's status.
func TestFileViewSpecPanelWholeAndHeading(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("docs/spec.md", specDoc, "spec")
	p := mustProject(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Both work"})
	for _, anchor := range []string{"", "beta"} {
		if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, tk.ID, core.RefInput{Kind: "spec", Target: "docs/spec.md", Anchor: anchor}); err != nil {
			t.Fatal(err)
		}
	}
	st, err := e.Deps.R.GetStatus(bg, tk.StatusID)
	if err != nil {
		t.Fatal(err)
	}
	panel := specPanelHTML(c.Get("/p/VAQ/files/docs/spec.md").Body)
	if n := strings.Count(panel, "Both work"); n != 2 {
		t.Fatalf("Both work %d times, want 2:\n%s", n, panel)
	}
	beta := panel[strings.Index(panel, `data-spec-heading="beta"`):]
	beta = beta[:strings.Index(beta, "</div>")]
	contains(t, beta, "Both work", st.Name)
	if n := strings.Count(panel, st.Name); n != 2 {
		t.Fatalf("status %q %d times in the panel, want 2", st.Name, n)
	}
}

// VAQ-336: a heading's text in the panel is the page's: escapes and entity
// references resolved, code kept as written.
func TestFileViewSpecPanelEscapedHeading(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("docs/spec.md", "# Spec\n\n## A \\& B\n\n## R&amp;D\n\n## Use `a\\&b`\n\n## Lit \\&amp;\n", "spec")
	tk := ticket(t, e, mustProject(t, e), core.TicketInput{Title: "Spec work"})
	if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, tk.ID, core.RefInput{Kind: "spec", Target: "docs/spec.md"}); err != nil {
		t.Fatal(err)
	}
	panel := specPanelHTML(c.Get("/p/VAQ/files/docs/spec.md").Body)
	// An escaped "\&amp;" shows "&amp;" on the page, so in the panel too.
	contains(t, panel, ">A &amp; B</a>", ">R&amp;D</a>", `>Use a\&amp;b</a>`, ">Lit &amp;amp;</a>")
	lacks(t, panel, `A \&amp; B`, "R&amp;amp;D")
}

// VAQ-336: the same path in another project's tickets is not this file's.
func TestFileViewSpecPanelOtherProject(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("docs/spec.md", specDoc, "spec")
	o, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, o.ID, core.ProjectPatch{RepoPath: &repo.Dir}); err != nil {
		t.Fatal(err)
	}
	other := ticket(t, e, o, core.TicketInput{Title: "Other project work"})
	if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, other.ID, core.RefInput{Kind: "spec", Target: "docs/spec.md"}); err != nil {
		t.Fatal(err)
	}
	lacks(t, c.Get("/p/VAQ/files/docs/spec.md").Body, "data-spec-panel", "Other project work")
	mine := ticket(t, e, mustProject(t, e), core.TicketInput{Title: "Own work"})
	if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, mine.ID, core.RefInput{Kind: "spec", Target: "docs/spec.md"}); err != nil {
		t.Fatal(err)
	}
	panel := specPanelHTML(c.Get("/p/VAQ/files/docs/spec.md").Body)
	contains(t, panel, "Own work")
	lacks(t, panel, "Other project work")
}
