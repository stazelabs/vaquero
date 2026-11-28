package core_test

import (
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
)

// Task 1's review: two sessions outside any repo (no repo root) with the
// same branch name share nothing; the branch arm needs a root on both.
func TestSharedBranchNeedsARepoRoot(t *testing.T) {
	c, _, f := newFixture(t)
	claude := agent(t, c, f.Owner, "claude")
	startSession(t, c, claude.ID, core.SessionInput{Branch: "main"})
	if s := startSession(t, c, claude.ID, core.SessionInput{Branch: "main"}); len(s.Shared) != 0 {
		t.Fatalf("no root on either side: %v", s.Shared)
	}
	if s := startSession(t, c, claude.ID, core.SessionInput{RepoRoot: "/src/v", Branch: "main"}); len(s.Shared) != 0 {
		t.Fatalf("no root on one side: %v", s.Shared)
	}
}

// The sweep's prune: sessions ended before the cut go, without an event;
// live ones and later ends stay.
func TestPruneSessions(t *testing.T) {
	c, d, f := newFixture(t)
	k := newClock(c)
	claude := agent(t, c, f.Owner, "claude")
	old := startSession(t, c, claude.ID, core.SessionInput{}).Session
	if err := c.EndSession(bg, claude.ID, old.ID); err != nil {
		t.Fatal(err)
	}
	k.add(time.Hour)
	recent := startSession(t, c, claude.ID, core.SessionInput{}).Session
	if err := c.EndSession(bg, claude.ID, recent.ID); err != nil {
		t.Fatal(err)
	}
	live := startSession(t, c, claude.ID, core.SessionInput{}).Session
	before := snapshot(t, d)
	n, err := c.PruneSessions(bg, k.now().Add(-time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	if after := snapshot(t, d); after["events"] != before["events"] {
		t.Fatalf("an event: before %v after %v", before, after)
	}
	for id, want := range map[string]bool{old.ID: false, recent.ID: true, live.ID: true} {
		if _, err := d.RQ.GetSession(bg, id); (err == nil) != want {
			t.Errorf("%s kept %v, want %v", id, err == nil, want)
		}
	}
}
