package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/handlers"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-226, AA-R4: git names link after the page, from GET /p/{key}/git-links.

type gitLinksAnswer struct {
	Links map[string]struct{ Href, Title string }
}

// gitLinks asks the route for names ("kind:value") and decodes the answer.
func gitLinks(t *testing.T, c *webtest.Client, names ...string) (gitLinksAnswer, string) {
	t.Helper()
	q := url.Values{"q": names}.Encode()
	r := c.Get("/p/VAQ/git-links?" + q)
	if r.Status != 200 {
		t.Fatalf("git-links: %d %s", r.Status, r.Body)
	}
	var a gitLinksAnswer
	if err := json.Unmarshal([]byte(r.Body), &a); err != nil {
		t.Fatalf("git-links answer %q: %v", r.Body, err)
	}
	return a, r.Body
}

func TestGitLinks(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	repo.WriteCommit("docs/a.md", "## Intro\n\ntext\n", "docs (VAQ-1)")
	h := repo.WriteCommit("b.txt", "b\n", "second")
	repo.Tag("v0.1.0")
	repo.Branch("vaq-1-x")

	a, body := gitLinks(t, c,
		"path:docs/a.md#intro", "path:docs/missing.md", "commit:"+h[:7], "commit:abcdef1",
		"tag:v0.1.0", "branch:vaq-1-x", "branch:main", "tag:v9.9.9", "branch:nosuch")
	want := map[string]string{
		"path:docs/a.md#intro": "/p/VAQ/files/docs/a.md#doc-intro",
		"commit:" + h[:7]:      "/p/VAQ/commits/" + h,
		"tag:v0.1.0":           "/p/VAQ/releases/v0.1.0",
		"branch:vaq-1-x":       "/p/VAQ/branches/vaq-1-x",
	}
	if len(a.Links) != len(want) {
		t.Fatalf("%d links, want %d: %s", len(a.Links), len(want), body)
	}
	for k, href := range want {
		if got := a.Links[k].Href; got != href {
			t.Errorf("%s: href %q, want %q", k, got, href)
		}
	}
	if got := a.Links["commit:"+h[:7]].Title; got != "second" {
		t.Errorf("commit title %q, want its subject", got)
	}
	r := c.Get("/p/VAQ/git-links?q=path:README.md")
	if cc := r.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
}

func TestGitLinksValues(t *testing.T) {
	_, c, _, _ := gitWorld(t)
	bad := []string{
		"path:../x", "path:-x", "path:/etc/passwd", "path:a\\b", "path:a.md#Bad Anchor",
		"branch:a:b", "branch:-x", "branch:a..b", "commit:" + strings.Repeat("a", 41), "commit:abc", "commit:XYZ1234",
		"tag:v1 2", "foo:bar", "nocolon", ":x", "path:", "",
	}
	a, body := gitLinks(t, c, bad...)
	if len(a.Links) != 0 || !strings.Contains(body, `"links":{}`) {
		t.Errorf("bad names answered: %s", body)
	}

	// 300 names: the first 200 are asked.
	_, c2, _, repo := gitWorld(t)
	for i := range 300 {
		repo.Write(fmt.Sprintf("f%03d.md", i), "x\n")
	}
	repo.Commit("many")
	var names []string
	for i := range 300 {
		names = append(names, fmt.Sprintf("path:f%03d.md", i))
	}
	a, _ = gitLinks(t, c2, names...)
	if len(a.Links) != 200 {
		t.Fatalf("%d links for 300 names, want 200", len(a.Links))
	}
	if _, ok := a.Links["path:f199.md"]; !ok {
		t.Error("the first 200 were not the ones asked")
	}
	if _, ok := a.Links["path:f200.md"]; ok {
		t.Error("name 201 was asked")
	}
}

// junkWord is a lower-case one-word name with no digit, hyphen or slash:
// what a code span like `nil` gives.
func junkWord(i int) string {
	s := ""
	for n := i; ; n /= 26 {
		s = string(rune('a'+n%26)) + s
		if n < 26 {
			break
		}
	}
	return "zz" + s
}

// TestGitLinksJunkSpansDontCrowdOutRealNames: one-word code spans are git
// candidates (AA-R3), so 250 of them must not push a real commit out of the
// 200 the route asks about.
func TestGitLinksJunkSpansDontCrowdOutRealNames(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	h := repo.WriteCommit("b.txt", "b\n", "second")
	repo.Tag("v0.2.0")
	var names []string
	for i := range 250 {
		names = append(names, "branch:"+junkWord(i))
	}
	names = append(names, "commit:"+h[:8], "tag:v0.2.0")
	a, _ := gitLinks(t, c, names...)
	if a.Links["commit:"+h[:8]].Href != "/p/VAQ/commits/"+h || a.Links["tag:v0.2.0"].Href == "" {
		t.Errorf("a real name was crowded out: %v", a.Links)
	}
}

func TestGitLinksNoRepo(t *testing.T) {
	// No repo path.
	_, c, _ := apiWorld(t)
	for _, q := range []string{"path:README.md", "commit:abcdef1"} {
		r := c.Get("/p/VAQ/git-links?q=" + q)
		if r.Status != 200 || strings.ReplaceAll(strings.TrimSpace(r.Body), " ", "") != `{"links":{}}` {
			t.Errorf("no repo: %d %s", r.Status, r.Body)
		}
	}

	// No git.
	e, c, _, _ := gitWorld(t)
	e.Deps.Git = nil
	e.Rebuild()
	r := c.Get("/p/VAQ/git-links?q=path:README.md")
	if r.Status != 200 || !strings.Contains(r.Body, `"links":{}`) {
		t.Errorf("no git: %d %s", r.Status, r.Body)
	}

	// A repo path git can't read now.
	_, c, _, repo := gitWorld(t)
	if err := os.Rename(filepath.Join(repo.Dir, ".git"), filepath.Join(repo.Dir, ".git-gone")); err != nil {
		t.Fatal(err)
	}
	r = c.Get("/p/VAQ/git-links?q=path:README.md")
	if r.Status != 200 || !strings.Contains(r.Body, `"links":{}`) {
		t.Errorf("unreadable: %d %s", r.Status, r.Body)
	}
	if r := c.Get("/p/NOPE/git-links?q=path:README.md"); r.Status != 303 {
		t.Errorf("unknown project: %d", r.Status)
	}
}

func TestGitLinksCache(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("docs/a.md", "## Intro\n", "docs")
	h := repo.WriteCommit("b.txt", "b\n", "second")
	repo.Tag("v0.1.0")
	names := []string{"path:docs/a.md", "commit:" + h[:7], "tag:v0.1.0"}
	if a, _ := gitLinks(t, c, names...); len(a.Links) != 3 {
		t.Fatalf("first: %v", a.Links)
	}

	// A repeat costs the repo's open and one rev-parse of main.
	rec := gittest.Record(e.Deps.Git)
	if a, _ := gitLinks(t, c, names...); len(a.Links) != 3 {
		t.Fatalf("second: %v", a.Links)
	}
	for _, call := range rec.Calls() {
		if sub := gitread.Subcommand(call); sub != "rev-parse" && sub != "remote" {
			t.Errorf("a repeat ran git %s: %v", sub, call)
		}
	}
	if n := rec.Count("rev-parse"); n != 2 {
		t.Errorf("%d rev-parse, want 2 (the open and main's head)", n)
	}

	// Main moves and drops the path: it stops linking on the next ask.
	repo.Remove("docs/a.md")
	repo.Commit("remove the doc")
	a, _ := gitLinks(t, c, names...)
	if _, ok := a.Links["path:docs/a.md"]; ok || len(a.Links) != 2 {
		t.Errorf("after removing the path: %v", a.Links)
	}

	// A tag with main unmoved links on the next ask.
	if _, ok := a.Links["tag:v0.2.0"]; ok {
		t.Fatal("v0.2.0 linked before it existed")
	}
	if a, _ = gitLinks(t, c, "tag:v0.2.0"); len(a.Links) != 0 {
		t.Fatalf("v0.2.0 before: %v", a.Links)
	}
	repo.Tag("v0.2.0")
	if a, _ = gitLinks(t, c, "tag:v0.2.0"); a.Links["tag:v0.2.0"].Href != "/p/VAQ/releases/v0.2.0" {
		t.Errorf("a new tag didn't link: %v", a.Links)
	}

	// A branch is never cached: a new one links at once.
	if a, _ = gitLinks(t, c, "branch:vaq-1-new"); len(a.Links) != 0 {
		t.Fatalf("branch before: %v", a.Links)
	}
	repo.Branch("vaq-1-new")
	if a, _ = gitLinks(t, c, "branch:vaq-1-new"); a.Links["branch:vaq-1-new"].Href != "/p/VAQ/branches/vaq-1-new" {
		t.Errorf("a new branch didn't link: %v", a.Links)
	}

	// A commit only on a side branch: unknown, then known with main unmoved.
	repo.Branch("side")
	repo.Checkout("side")
	off := repo.WriteCommit("s.txt", "s\n", "side only")
	repo.Checkout("main")
	if a, _ = gitLinks(t, c, "commit:"+off[:9]); a.Links["commit:"+off[:9]].Href != "/p/VAQ/commits/"+off {
		t.Errorf("a side-branch commit: %v", a.Links)
	}
}

// TestTicketPageTextsRunNoGit: every text of the ticket page names paths,
// hashes, branches and tags, and the page's render runs no git; the route
// after it does.
func TestTicketPageTextsRunNoGit(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("docs/a.md", "## Intro\n", "docs")
	h := repo.WriteCommit("b.txt", "b\n", "second")
	repo.Tag("v0.1.0")
	repo.Branch("run-x")
	p, err := e.Deps.R.GetProjectByKey(bg, "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	tk := ticket(t, e, p, core.TicketInput{Title: "Names", Body: "See docs/a.md#intro and " + h[:7] + " on run-x, released in v0.1.0, `README.md`.\n"})
	text := "docs/a.md " + h[:7] + " run-x v0.1.0 `README.md` `main`"
	if _, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, tk.ID, "Comment: "+text); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.SavePlan(bg, e.Deps.Actor.ID, tk.ID, "Plan: "+text, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddWorkLog(bg, e.Deps.Actor.ID, tk.ID, "Log: "+text); err != nil {
		t.Fatal(err)
	}

	rec := gittest.Record(e.Deps.Git)
	r := c.Get("/t/VAQ-" + fmt.Sprint(tk.Number))
	if r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	if calls := rec.Calls(); len(calls) != 0 {
		t.Errorf("the page ran git: %v", calls)
	}
	contains(t, r.Body, `data-git-links="/p/VAQ/git-links"`,
		`data-git="path" data-git-ref="docs/a.md#intro"`, `data-git="commit" data-git-ref="`+h[:7]+`"`,
		`data-git="branch" data-git-ref="run-x"`, `data-git="tag" data-git-ref="v0.1.0"`, `data-git="path" data-git-ref="README.md"`)
	if n := strings.Count(r.Body, `data-git-ref="`+h[:7]+`"`); n < 4 {
		t.Errorf("%d commit spans, want one per text (4)", n)
	}
	// Fragments for the page draw spans too, with no git.
	rec.Reset()
	if f := c.PostHX("/t/VAQ-"+fmt.Sprint(tk.Number)+"/fields", url.Values{"version": {fmt.Sprint(tk.Version)}, "body": {"Now docs/a.md"}}); f.Status != 200 || !strings.Contains(f.Body, `data-git="path"`) {
		t.Errorf("description save: %d %s", f.Status, f.Body)
	}
	if calls := rec.Calls(); len(calls) != 0 {
		t.Errorf("a fragment ran git: %v", calls)
	}
	g := c.Get("/p/VAQ/git-links?q=path:docs/a.md&q=commit:" + h[:7])
	if g.Status != 200 || rec.Count("rev-parse") == 0 {
		t.Errorf("git-links ran no git: %d %v", g.Status, rec.Calls())
	}
}

func TestTicketPageGitSpans(t *testing.T) {
	// No repo path: plain text, no root marker.
	e, c, _ := apiWorld(t)
	p, err := e.Deps.R.GetProjectByKey(bg, "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	tk := ticket(t, e, p, core.TicketInput{Title: "Plain", Body: "See docs/a.md and `v0.1.0`.\n"})
	r := c.Get("/t/VAQ-" + fmt.Sprint(tk.Number))
	contains(t, r.Body, "docs/a.md")
	lacks(t, r.Body, "data-git")

	// A repo, but git missing: the same.
	e, c, _, _ = gitWorld(t)
	p, _ = e.Deps.R.GetProjectByKey(bg, "VAQ")
	tk = ticket(t, e, p, core.TicketInput{Title: "Plain", Body: "See docs/a.md.\n"})
	e.Deps.Git = nil
	e.Rebuild()
	r = c.Get("/t/VAQ-" + fmt.Sprint(tk.Number))
	contains(t, r.Body, "docs/a.md")
	lacks(t, r.Body, "data-git")

	// A repo and git: the root carries the route.
	e, c, _, _ = gitWorld(t)
	p, _ = e.Deps.R.GetProjectByKey(bg, "VAQ")
	tk = ticket(t, e, p, core.TicketInput{Title: "Spans", Body: "See docs/a.md.\n"})
	r = c.Get("/t/VAQ-" + fmt.Sprint(tk.Number))
	contains(t, r.Body, `data-git-links="/p/VAQ/git-links"`, `data-git="path" data-git-ref="docs/a.md"`)
}

// VAQ-276: with every git slot taken, git-links and the commits routes
// refuse at once with 503 and Retry-After, and the page keeps plain text.
func TestGitRoutesRefuseWhenBusy(t *testing.T) {
	e, c, tok, repo := gitWorld(t)
	repo.WriteCommit("a.txt", "a\n", "a (VAQ-1)")
	e.Deps.GitGate = handlers.NewGitGate(0)
	e.Rebuild()

	r := c.Get("/p/VAQ/git-links?q=" + url.QueryEscape("path:a.txt"))
	if r.Status != 503 || r.Header.Get("Retry-After") != "2" || !strings.Contains(r.Body, `"links":{}`) {
		t.Fatalf("git-links: %d retry %q %s", r.Status, r.Header.Get("Retry-After"), r.Body)
	}
	r = c.Get("/t/VAQ-1/commits")
	if r.Status != 503 || r.Header.Get("Retry-After") != "2" || !strings.Contains(r.Body, "The repository is busy.") || strings.Contains(r.Body, "Reading commits") {
		t.Fatalf("commits: %d retry %q %s", r.Status, r.Header.Get("Retry-After"), r.Body)
	}
	r = c.API("GET", "/api/v1/tickets/vaq-1/commits", tok, nil)
	if r.Status != 503 || r.Header.Get("Retry-After") != "2" || !strings.Contains(r.Body, `"code": "busy"`) {
		t.Fatalf("api commits: %d %s", r.Status, r.Body)
	}

	// A free gate answers as before.
	e.Deps.GitGate = handlers.NewGitGate(handlers.MaxGitBatches)
	e.Rebuild()
	if r := c.Get("/p/VAQ/git-links?q=" + url.QueryEscape("path:a.txt")); r.Status != 200 {
		t.Fatalf("free gate: %d", r.Status)
	}

	// VAQ-325: with every slot taken again, a name the cache already holds
	// is answered with no git; one it lacks is still refused.
	e.Deps.GitGate = handlers.NewGitGate(0)
	e.Rebuild()
	rec := gittest.Record(e.Deps.Git)
	r = c.Get("/p/VAQ/git-links?q=" + url.QueryEscape("path:a.txt"))
	if r.Status != 200 || !strings.Contains(r.Body, "/p/VAQ/files/a.txt") {
		t.Fatalf("cached while busy: %d %s", r.Status, r.Body)
	}
	if len(rec.Calls()) != 0 {
		t.Fatalf("a cached answer ran git: %v", rec.Calls())
	}
	if r = c.Get("/p/VAQ/git-links?q=" + url.QueryEscape("path:a.txt") + "&q=" + url.QueryEscape("path:other.txt")); r.Status != 503 {
		t.Fatalf("uncached while busy: %d %s", r.Status, r.Body)
	}
}
