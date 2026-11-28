package gitread_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

func realDir(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Run Y: a session's worktree, repo root and branch, from a directory.
func TestPlaceOf(t *testing.T) {
	r := gittest.Repo(t)
	rs := gitread.New()
	rec := gittest.Record(rs)
	ctx := t.Context()
	root := realDir(t, r.Dir)

	// No commit yet: no branch.
	p, err := rs.PlaceOf(ctx, r.Dir)
	if err != nil || p.TopLevel != root || p.RepoRoot != root || p.Branch != "" {
		t.Fatalf("unborn: %+v %v", p, err)
	}
	r.WriteCommit("a/b.md", "x", "one")
	if err := os.MkdirAll(filepath.Join(r.Dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err = rs.PlaceOf(ctx, filepath.Join(r.Dir, "a"))
	if err != nil || p.TopLevel != root || p.RepoRoot != root || p.Branch != "main" {
		t.Fatalf("subdirectory: %+v %v", p, err)
	}

	// A linked worktree names the main work tree as its root.
	wt := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-q", "-b", "feature/y", wt)
	p, err = rs.PlaceOf(ctx, wt)
	if err != nil || p.TopLevel != realDir(t, wt) || p.RepoRoot != root || p.Branch != "feature/y" {
		t.Fatalf("worktree: %+v %v", p, err)
	}

	// Detached: no branch.
	r.Git("checkout", "-q", "--detach")
	if p, err = rs.PlaceOf(ctx, r.Dir); err != nil || p.Branch != "" {
		t.Fatalf("detached: %+v %v", p, err)
	}

	// Every command ran with the guards and only rev-parse.
	if len(rec.Calls()) == 0 {
		t.Fatal("nothing recorded")
	}
	for _, c := range rec.Calls() {
		if gitread.Subcommand(c) != "rev-parse" || !slices.Contains(c, "core.hooksPath=/dev/null") {
			t.Fatalf("%q", c)
		}
	}

	if _, err := rs.PlaceOf(ctx, t.TempDir()); !errors.Is(err, gitread.ErrNotRepo) {
		t.Fatalf("not a repo: %v", err)
	}
	if _, err := rs.PlaceOf(ctx, "relative"); !errors.Is(err, gitread.ErrInvalid) {
		t.Fatalf("relative: %v", err)
	}
}
