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
