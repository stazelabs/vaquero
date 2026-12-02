package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
)

// Why a piece of evidence isn't checked (VAQ-331). Unchecked evidence still
// counts toward met.
const (
	checkNotOnMain   = "Not on main yet."
	checkNoRepo      = "No repository set."
	checkNotApproved = "Not approved yet."
	checkElsewhere   = "Its decision is in another project."
	checkBusy        = "The repository is busy. Read the criteria again in a moment."
	checkTooLarge    = "The file is too large to check."
)

// maxCachedChecks bounds the evidence cache; past it the cache starts
// again.
const maxCachedChecks = 2048

// CriteriaCache keeps the answers of evidence checks that read git (a test
// on main, a commit on main) per repo, main's head and the repo's
// RefStamp, as CommitsCache keeps commits: a new head asks again, so a
// test or commit merged since reads as checked with no save.
type CriteriaCache struct {
	mu sync.Mutex
	m  map[string]string // the check's words, "" when checked
}

// NewCriteriaCache is an empty cache.
func NewCriteriaCache() *CriteriaCache { return &CriteriaCache{m: map[string]string{}} }

func (c *CriteriaCache) get(id string) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[id]
	return v, ok
}

func (c *CriteriaCache) put(id, check string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= maxCachedChecks {
		clear(c.m)
	}
	c.m[id] = check
}

// needsGit reports whether any of items is checked through git.
func needsGit(items []api.EvidenceItem) bool {
	for _, it := range items {
		if it.Kind == core.EvidenceTest || it.Kind == core.EvidenceCommit {
			return true
		}
	}
	return false
}

// evidenceChecks fills each item's Checked and Check: a test when its file
// on main has its name as a whole word (hasIdentifier, any language), a commit when it is
// on main, a review when its decision, in the ticket's project, was answered
// Approve, a note always. A review whose decision stayed behind when the
// ticket moved says so and still counts (VAQ-337): the review happened.
// Tests and commits are unchecked "No repository set." without a repo path
// and "Not on main yet." otherwise; their answers are kept in d.Criteria
// while main's head and the RefStamp hold. The caller holds a git batch
// slot when needsGit(items). Only a database read fails it; a repo that
// can't be read leaves its evidence unchecked, saying why.
func evidenceChecks(ctx context.Context, d Deps, p gen.Project, items []api.EvidenceItem) error {
	var reviews []string
	for i := range items {
		it := &items[i]
		it.Checked, it.Check = false, ""
		switch it.Kind {
		case core.EvidenceNote:
			it.Checked = true
		case core.EvidenceReview:
			reviews = append(reviews, it.Target)
		}
	}
	if len(reviews) > 0 {
		ds, err := d.R.ListDecisionsByIDs(ctx, reviews)
		if err != nil {
			return fmt.Errorf("review decisions: %w", err)
		}
		approved, elsewhere := map[string]bool{}, map[string]bool{}
		for _, dc := range ds {
			approved[dc.ID] = dc.ProjectID == p.ID && dc.State == "answered" && strings.EqualFold(dc.Answer, core.ApproveLabel)
			elsewhere[dc.ID] = dc.ProjectID != p.ID
		}
		for i := range items {
			if it := &items[i]; it.Kind == core.EvidenceReview {
				it.Checked = approved[it.Target]
				switch {
				case elsewhere[it.Target]:
					it.Check = checkElsewhere
				case !it.Checked:
					it.Check = checkNotApproved
				}
			}
		}
	}
	if !needsGit(items) {
		return nil
	}
	gitChecks(ctx, d, p, items)
	return nil
}

// gitChecks checks items' tests and commits against p's main.
func gitChecks(ctx context.Context, d Deps, p gen.Project, items []api.EvidenceItem) {
	unchecked := func(why string) {
		for i := range items {
			if it := &items[i]; it.Kind == core.EvidenceTest || it.Kind == core.EvidenceCommit {
				it.Check = why
			}
		}
	}
	if p.RepoPath == "" {
		unchecked(checkNoRepo)
		return
	}
	repo, f := openRepo(ctx, d, p)
	if f != nil {
		unchecked(f.Message)
		return
	}
	head, err := repo.Head(ctx)
	if err != nil {
		if ctx.Err() == nil {
			d.Logger.WarnContext(ctx, "criteria main head", "project", p.Key, "err", err)
		}
		unchecked("Can't read the repository at " + p.RepoPath + ".")
		return
	}
	base := repo.Path + "\x00" + repo.Main + "\x00" + head + "\x00" + repo.RefStamp() + "\x00"
	for i := range items {
		it := &items[i]
		if it.Kind != core.EvidenceTest && it.Kind != core.EvidenceCommit {
			continue
		}
		id := base + it.Kind + "\x00" + it.Target
		check, ok := d.Criteria.get(id)
		if !ok {
			var keep bool
			check, keep = gitCheck(ctx, d, p, repo, head, it.Kind, it.Target)
			if keep && ctx.Err() == nil {
				d.Criteria.put(id, check)
			}
		}
		it.Checked, it.Check = check == "", check
	}
}

// gitCheck is one test's or commit's check against main at head: "" when
// checked, else why not; keep is false for an answer that a repo trouble
// gave, which isn't kept.
func gitCheck(ctx context.Context, d Deps, p gen.Project, repo *gitread.Repo, head, kind, target string) (check string, keep bool) {
	trouble := func(err error) (string, bool) {
		if ctx.Err() == nil {
			d.Logger.WarnContext(ctx, "criteria evidence check", "project", p.Key, "kind", kind, "err", err)
		}
		return "Can't read the repository at " + p.RepoPath + ".", false
	}
	switch kind {
	case core.EvidenceTest:
		i := strings.LastIndex(target, ":")
		if i <= 0 {
			return checkNotOnMain, true
		}
		path, name := target[:i], target[i+1:]
		f, err := repo.Show(ctx, head, path)
		switch {
		case errors.Is(err, gitread.ErrNoFile), errors.Is(err, gitread.ErrInvalid):
			return checkNotOnMain, true
		case err != nil:
			return trouble(err)
		case f.TooLarge:
			return checkTooLarge, true
		case !hasIdentifier(f.Text, name):
			return checkNotOnMain, true
		}
		return "", true
	case core.EvidenceCommit:
		on, err := repo.IsAncestor(ctx, target, head)
		switch {
		case errors.Is(err, gitread.ErrNoRev), errors.Is(err, gitread.ErrInvalid):
			return checkNotOnMain, true
		case err != nil:
			return trouble(err)
		case !on:
			return checkNotOnMain, true
		}
		return "", true
	}
	return "", true
}

// hasIdentifier reports whether text has name followed by a character
// that can't continue an identifier, or by the end: TestA is in
// "func TestA(" and not in "func TestAB(". What comes before isn't
// looked at, so a method or a quoted name still counts.
func hasIdentifier(text, name string) bool {
	if name == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(text[i:], name)
		if j < 0 {
			return false
		}
		end := i + j + len(name)
		if end == len(text) {
			return true
		}
		r, _ := utf8.DecodeRuneInString(text[end:])
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return true
		}
		i += j + 1
	}
}
