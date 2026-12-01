package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
)

// The git names of a ticket page link after it loads (VAQ-226, AA-R4). The
// page draws each as a span; app.js asks GET /p/{key}/git-links once per
// load and swap, and the route says which names the repo has. It always
// answers 200: a repo that is missing, unreadable or too slow means fewer
// links, never an error.

// maxGitLinks is how many distinct names one request asks about.
const maxGitLinks = 200

const (
	maxCachedLinkRepos = 64
	maxCachedLinkNames = 4096
)

var (
	linkHashRe   = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	linkAnchorRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
)

// GitLinksCache keeps what the route found per repo, keyed by main, its
// head and gitread.RefStamp (tags, remote branches): paths on main, commits
// that exist and the tags. While those are unchanged a repeat costs the
// repo's open and one rev-parse. Commits that don't exist and branches are
// never kept (neither is covered by the stamp). A loose tag made or deleted
// in a subdirectory of refs/tags (release/v2) doesn't move the stamp, so it
// can read stale until main moves. Nil keeps nothing.
type GitLinksCache struct {
	mu sync.Mutex
	m  map[string]*gitLinksEntry
}

// NewGitLinksCache is an empty cache.
func NewGitLinksCache() *GitLinksCache { return &GitLinksCache{m: map[string]*gitLinksEntry{}} }

type gitLinksEntry struct {
	head, stamp string
	paths       map[string]bool // path on main (false: not a file there)
	commits     map[string]gitread.Commit
	tags        map[string]bool
	tagsRead    bool
}

func newLinksEntry(head, stamp string) *gitLinksEntry {
	return &gitLinksEntry{head: head, stamp: stamp, paths: map[string]bool{}, commits: map[string]gitread.Commit{}, tags: map[string]bool{}}
}

// entry is the repo's entry for head and stamp, a fresh one when main or the
// refs moved.
func (c *GitLinksCache) entry(repo *gitread.Repo, head, stamp string) *gitLinksEntry {
	if c == nil {
		return newLinksEntry(head, stamp)
	}
	id := repo.Path + "\x00" + repo.Main + "\x00" + repo.Remote
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.m[id]
	if e == nil || e.head != head || e.stamp != stamp || len(e.paths)+len(e.commits) > maxCachedLinkNames {
		if len(c.m) >= maxCachedLinkRepos {
			clear(c.m)
		}
		e = newLinksEntry(head, stamp)
		c.m[id] = e
	}
	return e
}

type linkAsk struct{ raw, kind, value string }

// gitLinkRank orders names so the likely ones are asked first when more
// than maxGitLinks come: shaped names (paths, hashes, tags), then branch
// names with a / - or digit, then bare words (a one-word code span such as
// `nil` is a candidate, AA-R3, and mustn't crowd out a real name).
func gitLinkRank(a linkAsk) int {
	if a.kind != "branch" {
		return 0
	}
	if strings.ContainsAny(a.value, "/-0123456789") {
		return 1
	}
	return 2
}

// parseGitLinkNames reads each q as kind:value, drops repeats and names the
// kind's grammar refuses, and keeps the first maxGitLinks by rank.
func parseGitLinkNames(qs []string) []linkAsk {
	seen := map[string]bool{}
	var out []linkAsk
	for _, raw := range qs {
		kind, value, ok := strings.Cut(raw, ":")
		if !ok || seen[raw] || value == "" || len(value) > 4200 {
			continue
		}
		seen[raw] = true
		valid := false
		switch kind {
		case "path":
			p, anchor, has := strings.Cut(value, "#")
			valid = gitread.ValidPath(p) && (!has || linkAnchorRe.MatchString(anchor))
		case "commit":
			valid = linkHashRe.MatchString(value)
		case "tag", "branch":
			valid = gitread.ValidRev(value)
		}
		if valid {
			out = append(out, linkAsk{raw: raw, kind: kind, value: value})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return gitLinkRank(out[i]) < gitLinkRank(out[j]) })
	if len(out) > maxGitLinks {
		out = out[:maxGitLinks]
	}
	return out
}

type gitLink struct {
	Href  string `json:"href"`
	Title string `json:"title"`
}

// GitLinks is GET /p/{key}/git-links?q=kind:value…: for each name the repo
// has, where it links (the file view, commit, release or branch view).
func GitLinks(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), statusTimeout)
		defer cancel()
		links := map[string]gitLink{}
		if asks := parseGitLinkNames(r.URL.Query()["q"]); len(asks) > 0 {
			release, ok := d.GitGate.try()
			cached := false
			if !ok {
				// Too many batches at once, but the repo's cache may hold every
				// name asked: answer from it, with no git (VAQ-325). It is as
				// fresh as the last batch that ran; the next one checks the
				// repo's head again.
				cached = cachedLinks(d, p, asks, links)
			}
			switch {
			case cached:
			case !ok:
				// Too many batches at once: the page keeps its names as text.
				refuseBusy(w)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{"links": links})
				return
			default:
				defer release()
				if repo, f := openRepo(ctx, d, p); f == nil {
					if err := resolveGitLinks(ctx, d, repo, p.Key, asks, links); err != nil && r.Context().Err() == nil {
						d.Logger.WarnContext(ctx, "git links", "project", p.Key, "err", err)
					}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"links": links})
	}
}

// cachedLinks fills links from the repo's cache entry and reports true when
// it holds every name asked (a path or commit it has looked up, the tags
// once read); branches are never kept, so any branch name says false and
// nothing is filled. It runs no git and no query.
func cachedLinks(d Deps, p gen.Project, asks []linkAsk, links map[string]gitLink) bool {
	c := d.GitLinks
	if c == nil || p.RepoPath == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.m[p.RepoPath+"\x00"+p.MainBranch+"\x00"+p.Remote]
	if e == nil {
		return false
	}
	for _, a := range asks {
		var held bool
		switch a.kind {
		case "path":
			path, _, _ := strings.Cut(a.value, "#")
			_, held = e.paths[path]
		case "commit":
			_, held = e.commits[a.value]
			// A commit that doesn't exist is never kept, so it is no answer.
		case "tag":
			held = e.tagsRead
		}
		if !held {
			return false
		}
	}
	fillLinks(p.Key, p.MainBranch, asks, e, nil, links)
	return true
}

// resolveGitLinks fills links with the asked names the repo has: one Blobs,
// one Commits, one tag list and one branch list at most, whatever the number
// of names. On an error links holds only what was found before it.
func resolveGitLinks(ctx context.Context, d Deps, repo *gitread.Repo, key string, asks []linkAsk, links map[string]gitLink) error {
	head, err := repo.Head(ctx)
	if err != nil {
		return err
	}
	c := d.GitLinks
	e := c.entry(repo, head, repo.RefStamp())
	lock := func() func() {
		if c == nil {
			return func() {}
		}
		c.mu.Lock()
		return c.mu.Unlock
	}

	var needPaths, needHashes []string
	var wantTags, wantBranches bool
	unlock := lock()
	for _, a := range asks {
		switch a.kind {
		case "path":
			p, _, _ := strings.Cut(a.value, "#")
			if _, ok := e.paths[p]; !ok {
				needPaths = append(needPaths, p)
			}
		case "commit":
			if _, ok := e.commits[a.value]; !ok {
				needHashes = append(needHashes, a.value)
			}
		case "tag":
			wantTags = wantTags || !e.tagsRead
		case "branch":
			wantBranches = true
		}
	}
	unlock()

	if len(needPaths) > 0 {
		needPaths = dedupe(needPaths)
		found, err := repo.Blobs(ctx, head, needPaths)
		if err != nil {
			return err
		}
		unlock := lock()
		for _, p := range needPaths {
			_, e.paths[p] = found[p]
		}
		unlock()
	}
	if len(needHashes) > 0 {
		found, err := repo.Commits(ctx, dedupe(needHashes))
		if err != nil {
			return err
		}
		unlock := lock()
		for h, cm := range found {
			e.commits[strings.ToLower(h)] = cm
		}
		unlock()
	}
	if wantTags {
		tips, err := repo.RefTips(ctx, "refs/tags/")
		if err != nil {
			return err
		}
		unlock := lock()
		for t := range tips {
			e.tags[t] = true
		}
		e.tagsRead = true
		unlock()
	}
	var branches map[string]string
	if wantBranches {
		if branches, err = repo.RefTips(ctx, "refs/heads/"); err != nil {
			return err
		}
	}

	unlock = lock()
	defer unlock()
	fillLinks(key, repo.Main, asks, e, branches, links)
	return nil
}

// fillLinks writes the link of each ask that e (or branches, the repo's
// local branches) shows the repo has. The caller holds the cache's lock.
func fillLinks(key, main string, asks []linkAsk, e *gitLinksEntry, branches map[string]string, links map[string]gitLink) {
	for _, a := range asks {
		switch a.kind {
		case "path":
			p, anchor, has := strings.Cut(a.value, "#")
			if e.paths[p] {
				href := fileURL(key, p, "")
				if has {
					href += "#doc-" + anchor
				}
				links[a.raw] = gitLink{Href: href, Title: p}
			}
		case "commit":
			if cm, ok := e.commits[a.value]; ok {
				links[a.raw] = gitLink{Href: commitURL(key, cm.Hash), Title: cm.Subject}
			}
		case "tag":
			if e.tags[a.value] {
				links[a.raw] = gitLink{Href: releaseURL(key, a.value), Title: "Release " + a.value}
			}
		case "branch":
			if _, ok := branches[a.value]; ok && a.value != main {
				links[a.raw] = gitLink{Href: branchURL(key, a.value), Title: "Branch " + a.value}
			}
		}
	}
}

func dedupe(s []string) []string {
	seen := make(map[string]bool, len(s))
	out := s[:0:0]
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
