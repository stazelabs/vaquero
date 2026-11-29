//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-226, AA-R4: the ticket page's paths, commits and tags link a moment
// after the page, where the repo has them; the route is asked once per load
// and swap; an answer whose href leaves the app makes no link.
func TestE2ETicketGitLinks(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("docs/a.md", "## Intro\n", "docs")
	h := r.WriteCommit("README.md", "# Readme\n", "readme")
	r.Tag("v0.1.0")
	const route = "GET /p/LNK/git-links"
	var evil atomic.Bool
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "LNK")
				ctx := context.Background()
				dir, main := r.Dir, "main"
				if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
					t.Fatal(err)
				}
				tk := f.ticket("Names", "", func(in *core.TicketInput) {
					in.Body = "See docs/a.md#intro, commit " + h[:8] + " and v0.1.0, but not docs/missing.md."
				})
				rec := record(t, env)
				env.Wrap(func(next http.Handler) http.Handler {
					return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
						if !evil.Load() || !strings.HasSuffix(req.URL.Path, "/git-links") {
							next.ServeHTTP(w, req)
							return
						}
						rw := httptest.NewRecorder()
						next.ServeHTTP(rw, req)
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write([]byte(strings.ReplaceAll(rw.Body.String(), `"href":"/`, `"href":"//evil/`)))
					})
				})
				p := open(t, env, w, 900)
				p.scheme(scheme)
				linked := func(text string) bool {
					return eval[bool](p, `[...document.querySelectorAll("#ticket-doc a[title]")].some(a => a.textContent === `+js(text)+`)`)
				}
				p.goTo("/t/LNK-1")
				p.until(`document.querySelector("#ticket-desc a[title]") !== null`)
				p.until(`[...document.querySelectorAll("#ticket-desc a[title]")].length === 3`)
				for _, name := range []string{"docs/a.md#intro", h[:8], "v0.1.0"} {
					if !linked(name) {
						t.Errorf("%q isn't a link", name)
					}
				}
				if linked("docs/missing.md") || !eval[bool](p, `document.querySelector("#ticket-desc").textContent.includes("docs/missing.md")`) {
					t.Error("a missing path is a link or lost its text")
				}
				if got := eval[string](p, `document.querySelector("#ticket-desc a[title]").getAttribute("href")`); got != "/p/LNK/files/docs/a.md#doc-intro" {
					t.Errorf("the path links %q", got)
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("page is %d px wide at %d px", sw, w)
				}
				if n := rec.requests(route); n != 1 {
					t.Errorf("%d git-links requests after load, want 1", n)
				}

				// A change from another context refreshes the live parts;
				// the names in them are asked and linked again, once.
				if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "Plan: README.md and "+h[:8], 0); err != nil {
					t.Fatal(err)
				}
				rec.waitRequests(t, route, 1)
				p.until(`[...document.querySelectorAll("#plan a[title]")].map(a => a.textContent).join() === "README.md,` + h[:8] + `"`)
				if n := rec.requests(route); n != 2 {
					t.Errorf("%d git-links requests after one swap, want 2", n)
				}

				// A part swapped out of band from the head (the work log) is
				// asked and linked too.
				if _, err := env.Deps.Core.AddWorkLog(ctx, env.Deps.Actor.ID, tk.ID, "Log: README.md"); err != nil {
					t.Fatal(err)
				}
				rec.waitRequests(t, route, 2)
				p.until(`[...document.querySelectorAll("#ticket-talk a[title]")].some(a => a.textContent === "README.md")`)

				// An answer that leaves the app makes no link.
				evil.Store(true)
				t.Cleanup(func() { evil.Store(false) })
				if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "Plan 2: README.md again", 1); err != nil {
					t.Fatal(err)
				}
				rec.waitRequests(t, route, 3)
				p.until(`document.querySelector("#plan").textContent.includes("Plan 2")`)
				p.until(`document.querySelector("#plan span[data-git-done]") !== null`)
				if eval[bool](p, `document.querySelector("#plan a[href^='//']") !== null || document.querySelector("#plan a[title]") !== null`) {
					t.Error("an off-site href made a link")
				}
				if !eval[bool](p, `document.querySelector("#plan").textContent.includes("README.md again")`) {
					t.Error("the plan lost its text")
				}
			})
		}
	}
}

// An answer that isn't JSON (the route's project gone: a redirect to a page)
// is final for the spans it asked about: later swaps don't ask again.
func TestE2ETicketGitLinksNotJSONAsksOnce(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("README.md", "# Readme\n", "readme")
	const route = "GET /p/LNK/git-links"
	env := webtest.New(t)
	f := newProject(t, env, "LNK")
	ctx := context.Background()
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Names", "")
	var html atomic.Bool
	env.Wrap(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if html.Load() && strings.HasSuffix(req.URL.Path, "/git-links") {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<p>moved</p>"))
				return
			}
			next.ServeHTTP(w, req)
		})
	})
	if _, err := env.Deps.Core.AddComment(ctx, env.Deps.Actor.ID, tk.ID, "See README.md"); err != nil {
		t.Fatal(err)
	}
	rec := record(t, env)
	p := open(t, env, 1280, 900)
	html.Store(true)
	p.goTo("/t/LNK-1")
	rec.waitRequests(t, route, 0)
	p.until(`document.querySelector("#ticket-talk span[data-git]") !== null`)
	n := rec.requests(route)
	// Swaps that bring no new name: the unanswered span isn't asked again.
	for i := range 2 {
		if _, err := env.Deps.Core.AddWorkLog(ctx, env.Deps.Actor.ID, tk.ID, fmt.Sprintf("plain words %d", i)); err != nil {
			t.Fatal(err)
		}
		p.until(fmt.Sprintf(`document.querySelector("#ticket-talk").textContent.includes("plain words %d")`, i))
	}
	if got := rec.requests(route); got != n {
		t.Errorf("%d git-links requests after more swaps, want %d", got, n)
	}
}

// A name in a part the owner is working in (unsent text in its panel) is
// left alone when its answer arrives, and linked at a later swap.
func TestE2ETicketGitLinksWaitForTheBusyRule(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("README.md", "# Readme\n", "readme")
	const route = "GET /p/LNK/git-links"
	env := webtest.New(t)
	f := newProject(t, env, "LNK")
	ctx := context.Background()
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Names", "")
	if _, err := env.Deps.Core.AddComment(ctx, env.Deps.Actor.ID, tk.ID, "See README.md"); err != nil {
		t.Fatal(err)
	}
	rec := record(t, env)
	release := rec.holdWhen(t, func(req *http.Request) bool { return strings.HasSuffix(req.URL.Path, "/git-links") })
	p := open(t, env, 1280, 900)
	p.goTo("/t/LNK-1#comments")
	p.until(`document.querySelector("#ticket-talk span[data-git-asked]") !== null`)
	p.typeInto(`#ticket-talk form textarea[name=body]`, "unsent")
	release()
	rec.waitRequests(t, route, 0)
	p.until(`document.querySelector("#ticket-talk span[data-git]") !== null && !document.querySelector("#ticket-talk span[data-git]").hasAttribute("data-git-asked")`)
	if eval[bool](p, `document.querySelector("#ticket-talk a[title]") !== null`) {
		t.Error("a name was linked under the owner's unsent text")
	}
	// The text is sent or cleared; the next swap asks again.
	eval[bool](p, `(function () { document.querySelector("#ticket-talk form textarea[name=body]").value = ""; document.activeElement.blur(); return true; })()`)
	if _, err := env.Deps.Core.AddWorkLog(ctx, env.Deps.Actor.ID, tk.ID, "plain words"); err != nil {
		t.Fatal(err)
	}
	p.until(`[...document.querySelectorAll("#ticket-talk a[title]")].some(a => a.textContent === "README.md")`)
}
