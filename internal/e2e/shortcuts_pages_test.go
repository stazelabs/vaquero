//go:build e2e

package e2e

import (
	"context"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-251: the g shortcuts work from a project's file view and settings
// page, which carry no project bar; outside a project g f goes home.
func TestShortcutsOnProjectPages(t *testing.T) {
	r := gittest.Repo(t)
	r.Write("README.md", "# Readme\n")
	r.Commit("docs")
	env := webtest.New(t)
	f := newProject(t, env, "DOC")
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(context.Background(), env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	p := open(t, env, 1280, 800)
	for _, from := range []string{"/p/DOC/files/README.md", "/p/DOC/settings", "/p/DOC/new"} {
		for _, c := range []struct{ key, to string }{{"f", "/p/DOC"}, {"b", "/p/DOC/board"}, {"l", "/p/DOC/list"}, {"d", "/p/DOC/docs"}} {
			p.goTo(from)
			p.reloaded(func() { p.key("g"); p.key(c.key) }, `location.pathname === "`+c.to+`"`)
		}
	}
	p.goTo("/about/licenses")
	p.reloaded(func() { p.key("g"); p.key("f") }, `location.pathname === "/"`)
}
