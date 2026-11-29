package runs

import (
	"context"
	"errors"
	"sync"

	"github.com/stazelabs/vaquero/internal/gitread"
)

// maxPairs bounds the ancestry answers Git keeps for one repo (W-R17).
const maxPairs = 4096

// Git reads what a run's state needs from its project's repo, keeping
// every IsAncestor answer per repo for the process: the ancestry of two
// fixed commits never changes, so a page costs the reads of the refs and
// one merge-base per pair it hasn't seen. One is kept by the handlers'
// Deps and by core (Core.RunGit), like readiness.Files. Safe for
// concurrent use.
type Git struct {
	repos *gitread.Repos

	mu    sync.Mutex
	pairs map[string]map[[2]string]bool // repo path → (commit, of) → answer
	// warned names the runs a problem was already logged for (FollowRuns'
	// once per run per process).
	warned map[string]bool
}

// NewGit is the reader over repos (nil: no git).
func NewGit(repos *gitread.Repos) *Git {
	return &Git{repos: repos, pairs: map[string]map[[2]string]bool{}, warned: map[string]bool{}}
}

// Repos is the git the reader runs.
func (g *Git) Repos() *gitread.Repos { return g.repos }

// Open is the project's repo, or why it can't be read: no repo set, no git
// (gitread.ErrNoGit) or gitread's own refusal.
func (g *Git) Open(ctx context.Context, path, main, remote string) (*gitread.Repo, error) {
	if path == "" {
		return nil, ErrNoRepo
	}
	if g == nil || g.repos == nil {
		return nil, gitread.ErrNoGit
	}
	return g.repos.Open(ctx, path, main, remote)
}

// IsAncestor is repo.IsAncestor(commit, of), kept per repo: both answers
// are kept, and past maxPairs a repo's answers are forgotten and read
// again as needed. A commit the repo hasn't got (gitread.ErrNoRev, pruned
// after a force-push) is not an ancestor, and that answer is kept too:
// callers pass an `of` they have just read, and a missing commit can't be
// an ancestor of a present one.
func (g *Git) IsAncestor(ctx context.Context, repo *gitread.Repo, commit, of string) (bool, error) {
	key := [2]string{commit, of}
	g.mu.Lock()
	in, ok := g.pairs[repo.Path][key]
	g.mu.Unlock()
	if ok {
		return in, nil
	}
	in, err := repo.IsAncestor(ctx, commit, of)
	if errors.Is(err, gitread.ErrNoRev) {
		in, err = false, nil
	}
	if err != nil {
		return false, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	m := g.pairs[repo.Path]
	if m == nil || len(m) >= maxPairs {
		m = map[[2]string]bool{}
		g.pairs[repo.Path] = m
	}
	m[key] = in
	return in, nil
}

// FirstWarning reports whether this is the first problem noted for id in
// this process, so a caller logs it once.
func (g *Git) FirstWarning(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.warned[id] {
		return false
	}
	g.warned[id] = true
	return true
}
