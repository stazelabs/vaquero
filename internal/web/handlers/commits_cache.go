package handlers

import (
	"context"
	"strings"
	"sync"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
)

// maxCachedCommits bounds the commits cache; past it the cache starts
// again.
const maxCachedCommits = 512

// CommitsCache keeps the ticket page's commits answer (the Commits section
// and the strip's git cells) per repo and ticket keys, while main's head
// and the repo's tags and remote branches (gitread.RefStamp) stay as they
// were (ruling V-R38). Every head refresh asks for the cells again, so a
// kept answer costs the repo's open and one rev-parse of main, and no
// history walk. Only answers read in full are kept.
type CommitsCache struct {
	mu sync.Mutex
	m  map[string]commitsEntry
}

// NewCommitsCache is an empty cache.
func NewCommitsCache() *CommitsCache {
	return &CommitsCache{m: map[string]commitsEntry{}}
}

type commitsEntry struct {
	head, stamp string
	commits     api.TicketCommits
	merged      remoteMain
}

// remoteMain is whether the newest commit is on the remote's main, and
// whether that can be known (the ref exists).
type remoteMain struct{ on, known bool }

// commitsFor is the ticket's commits and, with a remote and commits,
// whether the newest is on the remote's main: from the cache while main's
// head and the stamp are unchanged, else read and kept.
func commitsFor(ctx context.Context, d Deps, repo *gitread.Repo, t gen.Ticket, p gen.Project) (api.TicketCommits, remoteMain, error) {
	keys, err := ticketKeys(ctx, d, t, p)
	if err != nil {
		return api.TicketCommits{}, remoteMain{}, err
	}
	// The main branch may be gone since the settings were saved: ErrNoRev.
	head, err := repo.Head(ctx)
	if err != nil {
		return api.TicketCommits{}, remoteMain{}, err
	}
	stamp := repo.RefStamp()
	id := repo.Path + "\x00" + repo.Main + "\x00" + repo.Remote + "\x00" + strings.Join(keys, ",")
	c := d.Commits
	if c != nil {
		c.mu.Lock()
		e, ok := c.m[id]
		c.mu.Unlock()
		if ok && e.head == head && e.stamp == stamp {
			return e.commits, e.merged, nil
		}
	}
	tc, err := readCommits(ctx, repo, keys)
	if err != nil {
		return tc, remoteMain{}, err
	}
	var rm remoteMain
	if len(tc.Commits) > 0 && repo.Remote != "" {
		if rm.on, rm.known, err = repo.OnRemoteMain(ctx, tc.Commits[0].Hash); err != nil {
			return tc, remoteMain{}, err
		}
	}
	if c != nil && ctx.Err() == nil {
		c.mu.Lock()
		if len(c.m) >= maxCachedCommits {
			clear(c.m)
		}
		c.m[id] = commitsEntry{head: head, stamp: stamp, commits: tc, merged: rm}
		c.mu.Unlock()
	}
	return tc, rm, nil
}
