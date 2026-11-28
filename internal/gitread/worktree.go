package gitread

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Place is where a directory sits in git (run Y, VAQ-234): an agent
// session's worktree, repo and branch.
type Place struct {
	// TopLevel is the work tree's root (git's spelling, symlinks resolved).
	TopLevel string
	// RepoRoot is the repo's main work tree: the parent of git's common
	// directory when that is a ".git" directory (so every linked worktree
	// of a repo names the same root), else TopLevel. The fallback covers a
	// bare repo with linked worktrees and a work tree made with
	// --separate-git-dir: there the common directory's parent isn't a work
	// tree, so each worktree is its own root, and two worktrees of such a
	// repo on one branch read as not sharing it. git refuses one branch in
	// two worktrees without --force, so it rarely matters.
	RepoRoot string
	// Branch is the checked-out branch, or "" when HEAD is detached or the
	// branch has no commit yet.
	Branch string
}

// PlaceOf reads where dir (absolute, inside a work tree) sits: two
// rev-parse reads, run with every guard, in the repo the directory is in
// rather than a project's. ErrNotRepo when dir isn't in a work tree.
func (r *Repos) PlaceOf(ctx context.Context, dir string) (Place, error) {
	if r.git == "" {
		return Place{}, ErrNoGit
	}
	if r.versionUnreadable() {
		return Place{}, ErrVersionUnreadable
	}
	if !r.Available() {
		return Place{}, ErrOldGit
	}
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\x00\n\r") {
		return Place{}, fmt.Errorf("%w: the directory must be absolute", ErrInvalid)
	}
	dir = filepath.Clean(dir)
	// --path-format=absolute (git 2.31, MinVersion) makes the common dir
	// absolute; --show-toplevel is absolute anyway.
	out, err := r.call(ctx, dir, "rev-parse", []string{"--is-inside-work-tree", "--path-format=absolute", "--show-toplevel", "--git-common-dir"}, MaxOutput)
	if err != nil {
		if errors.Is(err, ErrNoGit) {
			return Place{}, err
		}
		return Place{}, fmt.Errorf("%w: %w", ErrNotRepo, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 3 || lines[0] != "true" || !filepath.IsAbs(lines[1]) || !filepath.IsAbs(lines[2]) {
		return Place{}, ErrNotRepo
	}
	p := Place{TopLevel: filepath.Clean(lines[1]), RepoRoot: filepath.Clean(lines[1])}
	if common := filepath.Clean(lines[2]); filepath.Base(common) == ".git" {
		p.RepoRoot = filepath.Dir(common)
	}
	// A detached HEAD reads "HEAD"; an unborn branch fails, and is none.
	if b, err := r.call(ctx, dir, "rev-parse", []string{"--abbrev-ref", "HEAD"}, MaxOutput); err == nil {
		if name := oneLine(strings.TrimSpace(string(b))); name != "HEAD" && ValidRev(name) {
			p.Branch = name
		}
	}
	return p, nil
}
