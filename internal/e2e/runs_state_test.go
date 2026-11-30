//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-262: a burst of changes to a runs page asks for its git states at most
// once at a time. Each held request is counted while it is open; a request
// the page replaces is cancelled, which the server sees as a done context.
// After release every chip shows its git state.
func TestE2ERunsStateOneInFlight(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("README.md", "# Readme\n", "first")
	r.Branch("run-long")
	r.WriteCommit("a.md", "a", "work on the run")
	r.Checkout("main")
	ctx := context.Background()
	env := webtest.New(t)
	rec := record(t, env)
	f := newProject(t, env, "RUN")
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Work", "")
	if _, err := env.Deps.Core.CreateRun(ctx, env.Deps.Actor.ID, f.project.ID, core.RunInput{Name: "run-a", Branch: "run-long", TicketIDs: []string{tk.ID}}); err != nil {
		t.Fatal(err)
	}

	// Every runs-state request is held. inProgress is the set still in progress on
	// the server, peak the most open at once, started every one that arrived.
	var mu sync.Mutex
	var peak, started atomic.Int64
	inProgress := map[*http.Request]<-chan struct{}{}
	count := func() int {
		for k, c := range inProgress {
			select {
			case <-c:
				delete(inProgress, k)
			default:
			}
		}
		return len(inProgress)
	}
	release := rec.holdWhen(t, func(req *http.Request) bool {
		if req.URL.Path != "/p/RUN/runs-state" {
			return false
		}
		started.Add(1)
		// A request the page replaces is aborted before the new one is sent,
		// but the server notices the closed connection a moment later. Wait
		// for the open ones to end (2 s at most) before counting this one, so
		// only a real overlap is counted.
		mu.Lock()
		prev := make([]<-chan struct{}, 0, len(inProgress))
		for _, c := range inProgress {
			prev = append(prev, c)
		}
		mu.Unlock()
		deadline := time.After(2 * time.Second)
		for _, c := range prev {
			select {
			case <-c:
			case <-deadline:
			}
		}
		mu.Lock()
		inProgress[req] = req.Context().Done()
		if n := int64(count()); n > peak.Load() {
			peak.Store(n)
		}
		mu.Unlock()
		return true
	})

	p := open(t, env, 1280, 900)
	p.goTo("/p/RUN/runs")
	rec.waitRequests(t, "GET /p/RUN/runs-state", 0)
	asks := started.Load()
	// Two sequential refreshes: each is a change through core, a refresh of
	// #runs, and a runs-state request the page asks for while the last one
	// is still held.
	for i := range 2 {
		before := rec.requests("GET /p/RUN/runs")
		if _, err := env.Deps.Core.AddWorkLog(ctx, env.Deps.Actor.ID, tk.ID, fmt.Sprint("note ", i)); err != nil {
			t.Fatal(err)
		}
		rec.waitRequests(t, "GET /p/RUN/runs", before)
	}
	waitUntil(t, "two more runs-state requests than the initial load", func() bool {
		return started.Load() >= asks+2
	})
	waitUntil(t, "one runs-state request open", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return count() == 1
	})
	if got := peak.Load(); got > 1 {
		t.Errorf("%d runs-state requests open at once, want at most 1", got)
	}
	release()
	p.until(`document.querySelectorAll("[data-run-state]").length === 1 && document.querySelector("[data-run-state]").textContent.trim() !== "…"`)
	if got := eval[string](p, `document.querySelector("[data-run-state]").textContent.trim()`); got != "In review" && got != "Working" {
		t.Errorf("state %q after release", got)
	}
}
