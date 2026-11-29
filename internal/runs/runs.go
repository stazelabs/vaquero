// Package runs reads a run's state (VAQ-137): Working, In review, Merged or
// Released, from its tickets, its merge and release approvals, and its
// project's repo. StateOf is the rule (the owner's, 01M8FNB8BNG8W0C2NXQHEAYZTR,
// and W-R18); Load gathers the facts for a project's runs in a fixed number
// of reads, and with git in one open of the repo, two for-each-ref reads at
// most (its branches, and its tags only when a release needs them) and one
// merge-base per pair of commits Git hasn't seen (W-R6, W-R17). Without git,
// or with git trouble, a run is never Released and is Merged only by the
// head the sweep recorded (runs.merged_head, W-R14).
//
// Nothing here writes: core records the merge (Core.FollowRuns) and the
// approvals; gitread runs the git.
package runs

import (
	"context"
	"errors"
	"fmt"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
)

// State is a run's state.
type State string

// The four states, checked in reverse order (StateOf).
const (
	Working  State = "working"
	InReview State = "in_review"
	Merged   State = "merged"
	Released State = "released"
)

// Label is the state as the pages and the CLI show it.
func (s State) Label() string {
	switch s {
	case InReview:
		return "In review"
	case Merged:
		return "Merged"
	case Released:
		return "Released"
	}
	return "Working"
}

// ErrNoRepo is a project without a repository.
var ErrNoRepo = errors.New("no repository is set for this project")

// Facts is what a run's state is read from.
type Facts struct {
	// Categories are the status categories of the run's tickets.
	Categories []string
	// OpenMerge says a merge approval on the run is open.
	OpenMerge bool
	// ApprovedHead is the head the latest answered merge approval pinned,
	// when it was answered Approve; MergedHead the commit the sweep found
	// in main ('' while unmerged).
	ApprovedHead, MergedHead string
	// ApprovedHeld says that Approve is held for the owner's Go (W-R28):
	// it isn't a go, so git finding its head in main doesn't make the run
	// Merged; only the sweep's record after Go does.
	ApprovedHeld bool
	// GitKnown says the repo was read; HeadInMain that the approved head
	// is in main, HeadOnBranch that it is still on the run's branch.
	GitKnown, HeadInMain, HeadOnBranch bool
	// Releases are the release approvals answered Approve naming the run.
	Releases []ReleaseFact
}

// ReleaseFact is one release approval answered Approve naming the run: its
// tag, the run's head it pinned, and, read from git, whether the tag
// exists and contains that head (peeled).
type ReleaseFact struct {
	Tag, Head           string
	TagExists, Contains bool
}

// StateOf is a run's state: Released when git shows a release's tag holds
// its pinned head; Merged when the sweep recorded the merge or git shows
// the approved head, not held, in main; In review while a merge approval is open,
// once a merge is approved, or when every ticket that isn't cancelled is
// In review or Done (and there is one); Working otherwise.
func StateOf(f Facts) State {
	if f.GitKnown {
		for _, r := range f.Releases {
			if r.TagExists && r.Contains {
				return Released
			}
		}
	}
	if f.MergedHead != "" || f.GitKnown && f.ApprovedHead != "" && !f.ApprovedHeld && f.HeadInMain {
		return Merged
	}
	if f.OpenMerge || f.ApprovedHead != "" {
		return InReview
	}
	counted := 0
	for _, c := range f.Categories {
		switch c {
		case "cancelled":
			continue
		case "in_review", "done":
			counted++
		default:
			return Working
		}
	}
	if counted > 0 {
		return InReview
	}
	return Working
}

// Ticket is one of a run's tickets as Load reads it.
type Ticket struct {
	ID, Key, Title     string
	Status, Category   string
	Tier               string
	Number, Version    int64
	ProjectID, AddedAt string
}

// View is a run with its state. ApprovedHead is the head of its approved
// merge, if any. Note explains an approved head that isn't in main ("Approved
// at 1a2b3c4; not in main yet.", or "Approved at 1a2b3c4; on hold until
// Go." while the Approve is held, plus "The approved commit 1a2b3c4 isn't on
// run-w any more." after a force-push). GitProblem is "Can't check the
// branch: {why}." when git was asked and couldn't answer; it is "" when git
// wasn't asked (withGit false).
type View struct {
	Run          gen.Run
	State        State
	Tickets      []Ticket
	ApprovedHead string
	OpenMerge    bool
	Note         string
	GitProblem   string
	Facts        Facts
}

// Short is a commit's short form, 7 characters.
func Short(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// Load reads the state of a project's runs. withGit false reads only the
// database (a page's first render): the state is then what the database
// shows, and no git runs. One repo open and its reads for every run.
func Load(ctx context.Context, q *gen.Queries, g *Git, p gen.Project, list []gen.Run, withGit bool) ([]View, error) {
	if len(list) == 0 {
		return nil, nil
	}
	names := make([]string, len(list))
	ids := make([]string, len(list))
	for i, r := range list {
		names[i], ids[i] = r.Name, r.ID
	}
	states, err := q.ListRunMergeState(ctx, gen.ListRunMergeStateParams{ProjectID: p.ID, Names: names})
	if err != nil {
		return nil, fmt.Errorf("run merge state: %w", err)
	}
	merge := map[string]gen.ListRunMergeStateRow{}
	for _, s := range states {
		merge[s.ID] = s
	}
	trows, err := q.ListRunsTickets(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("run tickets: %w", err)
	}
	tickets := map[string][]Ticket{}
	for _, t := range trows {
		tickets[t.RunID] = append(tickets[t.RunID], Ticket{
			ID: t.ID, Key: fmt.Sprintf("%s-%d", t.ProjectKey, t.Number), Title: t.Title,
			Status: t.StatusName, Category: t.Category, Tier: t.Tier, Number: t.Number, Version: t.Version,
			ProjectID: t.ProjectID, AddedAt: t.AddedAt,
		})
	}
	rels, err := q.ListRunReleases(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("run releases: %w", err)
	}
	releases := map[string][]ReleaseFact{}
	for _, r := range rels {
		if r.Approved == 1 {
			releases[r.RunID] = append(releases[r.RunID], ReleaseFact{Tag: r.Tag, Head: r.Head})
		}
	}
	views := make([]View, len(list))
	for i, r := range list {
		m := merge[r.ID]
		f := Facts{OpenMerge: m.OpenMerges > 0, ApprovedHead: m.ApprovedHead, ApprovedHeld: m.ApprovedHeld == 1, MergedHead: r.MergedHead, Releases: releases[r.ID]}
		for _, t := range tickets[r.ID] {
			f.Categories = append(f.Categories, t.Category)
		}
		views[i] = View{Run: r, Tickets: tickets[r.ID], ApprovedHead: m.ApprovedHead, OpenMerge: f.OpenMerge, Facts: f}
	}
	if withGit {
		if problem := readGit(ctx, g, p, views); problem != "" {
			for i := range views {
				views[i].GitProblem = problem
			}
		}
	}
	for i := range views {
		v := &views[i]
		v.State = StateOf(v.Facts)
		if v.Facts.GitKnown && v.ApprovedHead != "" && v.State == InReview {
			short := Short(v.ApprovedHead)
			v.Note = "Approved at " + short + "; not in main yet."
			if v.Facts.ApprovedHeld {
				v.Note = "Approved at " + short + "; on hold until Go."
			}
			if !v.Facts.HeadOnBranch {
				v.Note += " The approved commit " + short + " isn't on " + v.Run.Branch + " any more."
			}
		}
	}
	return views, nil
}

// readGit fills the views' git facts from p's repo, or says why it can't.
func readGit(ctx context.Context, g *Git, p gen.Project, views []View) string {
	problem := func(err error) string { return "Can't check the branch: " + Reason(err) }
	repo, err := g.Open(ctx, p.RepoPath, p.MainBranch, p.Remote)
	if err != nil {
		return problem(err)
	}
	// ancestor is IsAncestor, a commit the repo no longer has (pruned
	// after a force-push) reading as not there: a fact of that run, not a
	// problem of the repo.
	ancestor := func(commit, of string) (bool, error) {
		in, err := g.IsAncestor(ctx, repo, commit, of)
		if errors.Is(err, gitread.ErrNoRev) {
			return false, nil
		}
		return in, err
	}
	heads, err := repo.RefTips(ctx, "refs/heads/")
	if err != nil {
		return problem(err)
	}
	main, ok := heads[p.MainBranch]
	if !ok {
		return problem(gitread.ErrNoRev)
	}
	var tags map[string]string
	for i := range views {
		f := &views[i].Facts
		if f.ApprovedHead != "" && f.MergedHead == "" {
			if f.HeadInMain, err = ancestor(f.ApprovedHead, main); err != nil {
				return problem(err)
			}
			if tip, ok := heads[views[i].Run.Branch]; ok {
				if f.HeadOnBranch = tip == f.ApprovedHead; !f.HeadOnBranch {
					if f.HeadOnBranch, err = ancestor(f.ApprovedHead, tip); err != nil {
						return problem(err)
					}
				}
			}
		}
		for j := range f.Releases {
			r := &f.Releases[j]
			if tags == nil {
				if tags, err = repo.RefTips(ctx, "refs/tags/"); err != nil {
					return problem(err)
				}
			}
			tip, ok := tags[r.Tag]
			r.TagExists = ok
			if ok {
				if r.Contains, err = ancestor(r.Head, tip); err != nil {
					return problem(err)
				}
			}
		}
	}
	for i := range views {
		views[i].Facts.GitKnown = true
	}
	return ""
}

// Reason is why a repo can't be read, as the end of a sentence.
func Reason(err error) string {
	switch {
	case errors.Is(err, ErrNoRepo):
		return "no repository is set for this project."
	case errors.Is(err, gitread.ErrNoGit):
		return "git isn't installed."
	case errors.Is(err, gitread.ErrOldGit):
		return "git 2.31 or later is needed."
	case errors.Is(err, gitread.ErrVersionUnreadable):
		return "couldn't read git's version."
	case errors.Is(err, gitread.ErrPartialClone):
		return "partial clones need git 2.44 or later."
	case errors.Is(err, gitread.ErrNotRepo):
		return "it isn't a git work tree."
	case errors.Is(err, gitread.ErrNoRev):
		return "the main branch has no commit."
	case errors.Is(err, gitread.ErrPartialRead):
		return "this is a partial clone; Vaquero can't read that from it."
	}
	return err.Error() + "."
}
