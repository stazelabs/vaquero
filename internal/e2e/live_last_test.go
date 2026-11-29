//go:build e2e

package e2e

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// A session's last line is its newest event drawn by the server. The
// commit app.js fetched and cached for it never covers a newer event: a
// change that lands after the fetch shows at once (round 2).
func TestE2ELiveLastShowsNewEvent(t *testing.T) {
	env := webtest.New(t)
	ctx := context.Background()
	var secs atomic.Int64
	clock := func() time.Time { return webtest.Start.Add(time.Duration(secs.Load()) * time.Second) }
	env.Deps.Now, env.Deps.Core.Now = clock, clock
	env.Rebuild()
	f := newProject(t, env, "VAQ")
	one, two := f.ticket("First", ""), f.ticket("Second", "")
	agent, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	secs.Add(1)
	s, err := env.Deps.Core.StartSession(ctx, agent.ID, core.SessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	branch := "feature"
	secs.Add(1)
	if _, err := env.Deps.Core.TouchSession(ctx, env.Deps.Actor.ID, s.Session.ID, core.SessionState{Branch: &branch}); err != nil {
		t.Fatal(err)
	}
	as := core.WithOrigin(ctx, core.Origin{SessionID: s.Session.ID})
	secs.Add(1)
	if _, err := env.Deps.Core.Claim(as, agent.ID, one.ID, 0); err != nil {
		t.Fatal(err)
	}
	rec := record(t, env)
	pg := open(t, env, 640, 900)
	pg.goTo("/live")
	last := `document.querySelector("[data-live-working] [data-now-last]").textContent`
	pg.until(last + `.includes("VAQ-1")`)
	rec.waitRequests(t, "GET /p/VAQ/now/"+s.Session.ID+"/last", 0)

	secs.Add(1)
	if _, err := env.Deps.Core.Claim(as, agent.ID, two.ID, 0); err != nil {
		t.Fatal(err)
	}
	pg.until(last + `.includes("VAQ-2")`)
}

// One session start is one refresh of #live: the stream's change and
// sessions events together trigger a single request (X-R9).
func TestE2ELiveOneRefreshPerChange(t *testing.T) {
	env := webtest.New(t)
	ctx := context.Background()
	newProject(t, env, "VAQ")
	agent, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	rec := record(t, env)
	pg := open(t, env, 1280, 900)
	pg.goTo("/live")
	pg.until(visible(`[data-live-stream]`))
	// Let the page's own first requests settle before counting.
	time.Sleep(500 * time.Millisecond)
	before := rec.requests("GET /live/fragment")
	if _, err := env.Deps.Core.StartSession(ctx, agent.ID, core.SessionInput{}); err != nil {
		t.Fatal(err)
	}
	pg.until(`document.querySelector("[data-live-working]").textContent.includes("claude")`)
	time.Sleep(700 * time.Millisecond)
	if got := rec.requests("GET /live/fragment") - before; got != 1 {
		t.Fatalf("%d fragment requests for one session start, want 1", got)
	}
}

// With a repository, the last line is the newer of the session's event and
// its branch's newest commit (round 2's rule, app.js's apply): an older
// event gives way to the fetched commit, and an event newer than the cached
// commit is never put back under it.
func TestE2ELiveLastCommitVersusEvent(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("README.md", "# Readme\n", "first")
	r.Branch("feature")
	r.WriteCommit("a.md", "a", "work on the feature")
	r.Checkout("main")
	env := webtest.New(t)
	ctx := context.Background()
	var secs atomic.Int64
	// The commits are at FixedTime +1 and +2 minutes; the clock starts
	// before them and later passes them.
	clock := func() time.Time { return gittest.FixedTime.Add(time.Duration(secs.Load()) * time.Second) }
	env.Deps.Now, env.Deps.Core.Now = clock, clock
	env.Rebuild()
	f := newProject(t, env, "VAQ")
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	one, two := f.ticket("First", ""), f.ticket("Second", "")
	agent, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	secs.Store(10)
	s, err := env.Deps.Core.StartSession(ctx, agent.ID, core.SessionInput{RepoRoot: r.Dir, Worktree: r.Dir, Branch: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	as := core.WithOrigin(ctx, core.Origin{SessionID: s.Session.ID})
	secs.Store(30)
	if _, err := env.Deps.Core.Claim(as, agent.ID, one.ID, 0); err != nil {
		t.Fatal(err)
	}
	pg := open(t, env, 1280, 900)
	pg.goTo("/live")
	last := `document.querySelector("[data-live-working] [data-now-last]").textContent`
	// The commit (12:02:00) is newer than the event (12:00:30): it replaces it.
	pg.until(last + `.includes('commit "work on the feature"')`)

	// An event at 12:02:05 is newer than the cached commit: it shows and the
	// commit does not come back over it.
	secs.Store(125)
	if _, err := env.Deps.Core.Claim(as, agent.ID, two.ID, 0); err != nil {
		t.Fatal(err)
	}
	pg.until(last + `.includes("VAQ-2")`)
	if eval[bool](pg, last+`.includes("commit")`) {
		t.Error("the cached commit was put back over a newer event")
	}
}
