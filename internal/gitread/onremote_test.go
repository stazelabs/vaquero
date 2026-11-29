package gitread_test

import (
	"errors"
	"testing"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

// OnRemoteMain says whether a commit is on the remote's main as of the last
// fetch; with no remote or no remote-tracking ref it isn't known.
func TestOnRemoteMain(t *testing.T) {
	bare := gittest.Bare(t)
	seed := gittest.Clone(t, bare)
	seed.WriteCommit("a.md", "1\n", "one")
	pushed := seed.Head()
	seed.Git("push", "-q", "origin", "main")
	r := gittest.Clone(t, bare)
	r.WriteCommit("b.md", "2\n", "two")
	local := r.Head()

	_, g := open(t, r)
	for _, c := range []struct {
		name, hash string
		on         bool
	}{{"pushed", pushed, true}, {"unpushed", local, false}} {
		on, known, err := g.OnRemoteMain(t.Context(), c.hash)
		if err != nil || !known || on != c.on {
			t.Fatalf("%s: on %v known %v err %v", c.name, on, known, err)
		}
	}
	if _, _, err := g.OnRemoteMain(t.Context(), "--output=x"); !errors.Is(err, gitread.ErrInvalid) {
		t.Fatalf("a bad revision: %v", err)
	}

	// No remote at all.
	solo := gittest.Repo(t)
	solo.WriteCommit("a.md", "1\n", "one")
	_, g = open(t, solo)
	if on, known, err := g.OnRemoteMain(t.Context(), solo.Head()); err != nil || known || on {
		t.Fatalf("no remote: %v %v %v", on, known, err)
	}

	// A remote that was never fetched has no remote-tracking ref.
	never := gittest.Repo(t)
	never.WriteCommit("a.md", "1\n", "one")
	never.Git("remote", "add", "origin", bare.Dir)
	_, g = open(t, never)
	if on, known, err := g.OnRemoteMain(t.Context(), never.Head()); err != nil || known || on {
		t.Fatalf("never fetched: %v %v %v", on, known, err)
	}
}
