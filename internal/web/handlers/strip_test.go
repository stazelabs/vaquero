package handlers_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// stripOf is the lifecycle strip's markup in a page, through its list's end.
func stripOf(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, `id="ticket-strip"`)
	if i < 0 {
		t.Fatal("no strip in the page")
	}
	j := strings.Index(page[i:], "</dl>")
	if j < 0 {
		t.Fatal("strip never ends")
	}
	return page[i : i+j]
}

// remoteWorld is apiWorld with a repo cloned from a bare remote, its
// README pushed; VAQ-1 is the ticket the commits mention.
func remoteWorld(t *testing.T) (*webtest.Env, *webtest.Client, *gittest.R) {
	t.Helper()
	e, c, _ := apiWorld(t)
	bare := gittest.Bare(t)
	seed := gittest.Clone(t, bare)
	seed.WriteCommit("README.md", "# Readme\n", "first")
	seed.Git("push", "-q", "origin", "main")
	repo := gittest.Clone(t, bare)
	setRepo(t, e, repo.Dir)
	return e, c, repo
}

func TestStripCells(t *testing.T) {
	_, c, repo := remoteWorld(t)
	repo.WriteCommit("a.txt", "1\n", "one (VAQ-1)")
	repo.Git("push", "-q", "origin", "main")
	repo.WriteCommit("b.txt", "2\n", "two (VAQ-1)")
	repo.Tag("v0.2.0")

	// The page draws the git cells as placeholders; the fragment fills them.
	page := c.Get("/t/VAQ-1").Body
	contains(t, page, `id="strip-git"`, "…")
	lacks(t, page, "v0.2.0", "2 commits")
	// One request fills the cells and the Commits section, on the first
	// load and after every head refresh: the cells carry it, the section
	// has no trigger of its own.
	if n := strings.Count(page, `hx-get="/t/VAQ-1/commits"`); n != 1 {
		t.Fatalf("%d commits requests drawn, want 1", n)
	}
	i := strings.Index(page, `id="strip-git"`)
	contains(t, page[i:i+400], `hx-get="/t/VAQ-1/commits"`, `hx-trigger="load"`, `hx-target="#commits"`)

	frag := c.Get("/t/VAQ-1/commits").Body
	j := strings.Index(frag, `id="strip-git"`)
	lacks(t, frag[j:j+200], "hx-get")
	contains(t, frag, "2 commits", "main ✓ · origin not yet", "v0.2.0", `href="#commits"`)
	// A cell cut short at a narrow width keeps its whole text as a title.
	contains(t, frag, `title="main ✓ · origin not yet"`)
	lacks(t, frag, "data-commits-url")

	repo.Git("push", "-q", "origin", "main")
	contains(t, c.Get("/t/VAQ-1/commits").Body, "main ✓ · origin ✓")

	// No commits: none yet, not yet, a dash.
	frag = c.Get("/t/VAQ-2/commits").Body
	contains(t, frag, "none yet", "not yet", "—")
}

func TestStripNeverFetched(t *testing.T) {
	e, c, _ := apiWorld(t)
	bare := gittest.Bare(t)
	repo := gittest.Repo(t)
	repo.WriteCommit("README.md", "# Readme\n", "first (VAQ-1)")
	repo.Git("remote", "add", "origin", bare.Dir)
	setRepo(t, e, repo.Dir)
	contains(t, c.Get("/t/VAQ-1/commits").Body, "main ✓ · unknown until fetched")
}

func TestStripNoRemote(t *testing.T) {
	e, c, _ := apiWorld(t)
	repo := gittest.Repo(t)
	repo.WriteCommit("README.md", "# Readme\n", "first (VAQ-1)")
	setRepo(t, e, repo.Dir)
	frag := c.Get("/t/VAQ-1/commits").Body
	contains(t, frag, "1 commit", "main ✓")
	lacks(t, frag, "unknown until fetched", "origin")
}

func TestStripWorkflowOffNoRepo(t *testing.T) {
	_, c, _ := apiWorld(t)
	lacks(t, c.Get("/t/VAQ-1").Body, "ticket-strip", "strip-git", "data-strip")
}

func TestStripWorkflowOffRepo(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	repo.WriteCommit("a.txt", "1\n", "one (VAQ-1)")
	page := c.Get("/t/VAQ-1").Body
	contains(t, page, `id="ticket-strip"`, `id="strip-git"`)
	lacks(t, page, `data-strip-cell="plan"`, `data-strip-cell="spec"`)
}

func TestStripPlanCell(t *testing.T) {
	// None: no plan, with the readiness reason.
	e, c, _ := approvalWorld(t)
	s := stripOf(t, c.Get("/t/VAQ-1").Body)
	contains(t, s, `data-strip-cell="plan"`, "No plan", "Ask for plan approval.", `action="/t/VAQ-1/approval/ask"`)

	// Not approved.
	tk, _, _ := e.Deps.Core.ResolveTicket(bg, e.Deps.R, core.TicketKey{Project: "VAQ", Number: 1})
	savePlan(t, e, tk.ID, "The plan.", 0)
	s = stripOf(t, c.Get("/t/VAQ-1").Body)
	contains(t, s, "rev 1 · not approved", `href="#plan"`, "Ask for plan approval.")

	// Approved.
	approvePlan(t, e, tk.ID)
	s = stripOf(t, c.Get("/t/VAQ-1").Body)
	contains(t, s, "rev 1 · approved", "Ready")
	lacks(t, s, "on hold")
}

func TestStripPlanCellHeld(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Build it"})
	savePlan(t, e, tk.ID, "The plan.", 0)
	ap := planApproval(t, e, agent(t, e).ID, p, tk.ID)
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, ap.ID, core.Answer{Option: "Approve", Hold: true}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	s := stripOf(t, c.Get("/t/VAQ-1").Body)
	contains(t, s, "rev 1 · approved, on hold", `action="/inbox/`+ap.ID+`/go"`, `name="back" value="/t/VAQ-1"`)
	r := c.Post("/inbox/"+ap.ID+"/go", url.Values{"back": {"/t/VAQ-1"}})
	s = stripOf(t, c.Follow(r).Body)
	contains(t, s, "rev 1 · approved")
	lacks(t, s, "on hold")
}

func TestStripPlanCellCovered(t *testing.T) {
	e, c, epic := approvalWorld(t)
	p := mustProject(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID, Tier: "light"})
	savePlan(t, e, epic.ID, "One.", 0)
	savePlan(t, e, epic.ID, "Two.", 1)
	approvePlan(t, e, epic.ID)

	s := stripOf(t, c.Get("/t/VAQ-2").Body)
	contains(t, s, "VAQ-1 rev 2 · approved", `href="/t/VAQ-1#plan"`)

	title := "Epic, edited"
	if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, epic.ID, core.TicketPatch{Title: &title}, 0); err != nil {
		t.Fatal(err)
	}
	s = stripOf(t, c.Get("/t/VAQ-2").Body)
	contains(t, s, "VAQ-1 rev 2 · not approved", "Its epic changed since approval", "Ask again")
}

func TestStripPlanCellCantCheckFiles(t *testing.T) {
	e, c, _, _, _ := pinnedWorld(t)
	workflowOn(t, e)
	e.Deps.Git, e.Deps.Core.Git = nil, nil
	e.Rebuild()
	s := stripOf(t, c.Get("/t/VAQ-4").Body)
	contains(t, s, "approved, files unchecked", "Can&#39;t check its files: git isn&#39;t installed.")
	lacks(t, s, "not approved")
}

func TestStripPlanCellRepoChanged(t *testing.T) {
	e, c, tk := approvalWorld(t)
	r := gittest.Repo(t)
	r.WriteCommit("docs/a.md", "# A\n", "a")
	setRepo(t, e, r.Dir)
	if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, tk.ID, core.RefInput{Kind: "spec", Target: "docs/a.md"}); err != nil {
		t.Fatal(err)
	}
	savePlan(t, e, tk.ID, "The plan.", 0)
	approvePlan(t, e, tk.ID)
	clone := gittest.Repo(t)
	clone.WriteCommit("docs/a.md", "# A\n", "a")
	setRepo(t, e, clone.Dir)
	s := stripOf(t, c.Get("/t/VAQ-1").Body)
	contains(t, s, "rev 1 · approved, files unchecked", "Can&#39;t check its files: the repository settings changed since approval.", `action="/t/VAQ-1/approval/ask"`)
	lacks(t, s, "not approved")
}

func TestStripSpecCell(t *testing.T) {
	e, c, _, _ := gitWorld(t)
	workflowOn(t, e)
	tk, _, _ := e.Deps.Core.ResolveTicket(bg, e.Deps.R, core.TicketKey{Project: "VAQ", Number: 1})
	add := func(kind, target string) {
		t.Helper()
		if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, tk.ID, core.RefInput{Kind: kind, Target: target}); err != nil {
			t.Fatal(err)
		}
	}
	lacks(t, c.Get("/t/VAQ-1").Body, `data-strip-cell="spec"`)
	add("plan", "docs/plan.md")
	add("other", "docs/other.md")
	lacks(t, c.Get("/t/VAQ-1").Body, `data-strip-cell="spec"`)
	add("spec", "docs/a.md")
	s := stripOf(t, c.Get("/t/VAQ-1").Body)
	contains(t, s, `data-strip-cell="spec"`, "docs/a.md", `href="/p/VAQ/files/docs/a.md`)
	lacks(t, s, "+1")
	add("design", "docs/b.md")
	contains(t, stripOf(t, c.Get("/t/VAQ-1").Body), "docs/a.md", "+1")
}

func TestTicketPageRunsNoGit(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("a.txt", "1\n", "one (VAQ-1)")
	rec := gittest.Record(e.Deps.Git)
	if r := c.Get("/t/VAQ-1"); r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	if n := len(rec.Calls()); n != 0 {
		t.Fatalf("the page ran %d git commands: %v", n, rec.Calls())
	}
	if r := c.Get("/t/VAQ-1/commits"); r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	if len(rec.Calls()) == 0 {
		t.Fatal("the fragment ran no git")
	}
}

func TestCommitsAnswersStripOOB(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	repo.WriteCommit("a.txt", "1\n", "one (VAQ-1)")
	frag := c.Get("/t/VAQ-1/commits").Body
	contains(t, frag, `id="strip-git"`, `hx-swap-oob="true"`, `id="commits"`)
}

// V-R38: the commits answer is kept per repo and ticket keys while main's
// head and the repo's refs stay put. A head refresh then reads main's head, the branch tips
// (for-each-ref) and nothing else: no log, diff, tag or merge-base. A tag or a push with
// main unmoved, and a new commit on main, each read again.
func TestCommitsCachedWhileMainStays(t *testing.T) {
	e, c, repo := remoteWorld(t)
	repo.WriteCommit("a.txt", "1\n", "one (VAQ-1)")
	repo.Git("branch", "vaq-1-x") // a branch line: its count is cached, so a refresh runs no log
	contains(t, c.Get("/t/VAQ-1/commits").Body, "1 commit", "main ✓ · origin not yet", "—")
	rec := gittest.Record(e.Deps.Git)
	contains(t, c.Get("/t/VAQ-1/commits").Body, "1 commit", "main ✓ · origin not yet")
	for _, call := range rec.Calls() {
		if sub := gitread.Subcommand(call); sub != "rev-parse" && sub != "remote" && sub != "for-each-ref" { // for-each-ref: branch lines, no history walk
			t.Errorf("a refresh with main unmoved ran git %s", sub)
		}
	}
	if n := rec.Count("rev-parse"); n != 2 {
		t.Errorf("%d rev-parse, want 2 (the open and main's head)", n)
	}

	// A tag with main unmoved: Released reads again.
	repo.Tag("v0.3.0")
	contains(t, c.Get("/t/VAQ-1/commits").Body, "v0.3.0")
	// A push with main unmoved: Merged reads again.
	repo.Git("push", "-q", "origin", "main")
	contains(t, c.Get("/t/VAQ-1/commits").Body, "main ✓ · origin ✓")
	// A new commit on main.
	repo.WriteCommit("b.txt", "2\n", "two (VAQ-1)")
	before := rec.Count("log")
	contains(t, c.Get("/t/VAQ-1/commits").Body, "2 commits")
	if rec.Count("log") == before {
		t.Error("main moved and the commits weren't read again")
	}
}
