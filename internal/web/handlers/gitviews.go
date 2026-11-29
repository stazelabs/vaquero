package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/markdown"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// The commit, branch and release views (VAQ-226, AA-R9). Each runs git under
// statusTimeout; an input ValidRev or the hash pattern refuses is the 404
// page before git runs, and a name the repo doesn't have is a 404 that names
// it. The repo's text reaches the page escaped (gitread removes control
// characters from it).

// maxViewCommits is how many commits a branch or release view lists, and
// maxViewFiles how many files a commit view lists.
const (
	maxViewCommits = 200
	maxViewFiles   = 300
)

var hashPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

// commitURL, branchURL and releaseURL are the views' addresses in project
// key, the one place they are built.
func commitURL(key, hash string) string { return "/p/" + key + "/commits/" + hash }

func branchURL(key, branch string) string { return viewURL(key, "branches", branch) }

func releaseURL(key, tag string) string { return viewURL(key, "releases", tag) }

func viewURL(key, kind, name string) string {
	return (&url.URL{Path: "/p/" + key + "/" + kind + "/" + name}).String()
}

// gitViewProblem is the page's problem for an error from git: the repo
// trouble's own sentence and status, or ok false for a 500.
func gitViewProblem(ctx context.Context, d Deps, p gen.Project, err error) (*api.Failure, bool) {
	f := repoTrouble(ctx, d, p, err)
	return f, f != nil
}

// commitRows turns commits into rows, the ticket keys in their subjects
// linked through one batch.
func commitRows(ctx context.Context, d Deps, p gen.Project, cs []gitread.Commit) ([]templates.GitRow, error) {
	subjects := make([]string, len(cs))
	for i, c := range cs {
		subjects[i] = c.Subject
	}
	links, err := pageLinks(ctx, d, false, nil, subjects)
	if err != nil {
		return nil, err
	}
	now := d.Now()
	rows := make([]templates.GitRow, len(cs))
	for i, c := range cs {
		rows[i] = templates.GitRow{
			Short: c.Short, Href: commitURL(p.Key, c.Hash), Author: c.Author,
			Ago: timefmt.Ago(c.At, now, nil), Subject: markdown.LinkText(c.Subject, links),
		}
	}
	return rows, nil
}

// CommitView is GET /p/{key}/commits/{hash}: one commit with its files, its
// release and whether it is on main. An abbreviated hash redirects to the
// full one.
func CommitView(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		raw := chi.URLParam(r, "hash")
		if !hashPattern.MatchString(raw) {
			NotFound(d)(w, r)
			return
		}
		h := strings.ToLower(raw)
		v := templates.CommitView{Project: p, Name: raw}
		ctx, cancel := context.WithTimeout(r.Context(), statusTimeout)
		defer cancel()
		show := func(status int) { render(w, r, d, status, templates.CommitPage(v)) }
		repo, f := openRepo(ctx, d, p)
		if f != nil {
			v.Problem = f.Message
			show(f.Status)
			return
		}
		fail := func(err error) {
			if r.Context().Err() != nil {
				return
			}
			if f, ok := gitViewProblem(ctx, d, p, err); ok {
				v.Problem = f.Message
				show(f.Status)
				return
			}
			serverError(w, r, d, err)
		}
		found, err := repo.Commits(ctx, []string{h})
		if err != nil {
			fail(err)
			return
		}
		c, ok := found[h]
		if !ok {
			v.Problem = "No commit " + raw + " in the repository."
			show(http.StatusNotFound)
			return
		}
		if c.Hash != raw {
			http.Redirect(w, r, commitURL(p.Key, c.Hash), http.StatusFound)
			return
		}
		stats, cut, err := repo.FileStats(ctx, c.Hash)
		if err != nil {
			fail(err)
			return
		}
		var paths []string
		v.FilesTotal = len(stats)
		for _, s := range stats {
			v.Added += s.Added
			v.Removed += s.Removed
		}
		if cut || len(stats) > maxViewFiles {
			// The list is cut (by us or by git's output cap): the totals
			// come from git's own summary.
			if v.FilesTotal, v.Added, v.Removed, err = repo.FileTotals(ctx, c.Hash); err != nil {
				fail(err)
				return
			}
		}
		if len(stats) > maxViewFiles {
			stats = stats[:maxViewFiles]
		}
		v.FilesMore = len(stats) < v.FilesTotal
		for _, s := range stats {
			if gitread.ValidPath(s.Path) {
				paths = append(paths, s.Path)
			}
		}
		present, err := repo.Blobs(ctx, c.Hash, paths)
		if err != nil {
			fail(err)
			return
		}
		for _, s := range stats {
			f := templates.CommitViewFile{Path: s.Path, Added: s.Added, Removed: s.Removed, Binary: s.Binary}
			if _, here := present[s.Path]; here {
				f.Href = fileURL(p.Key, s.Path, c.Hash)
			}
			v.Files = append(v.Files, f)
		}
		head, err := repo.Head(ctx)
		if err != nil {
			fail(err)
			return
		}
		if v.OnMain, err = repo.IsAncestor(ctx, c.Hash, head); err != nil {
			fail(err)
			return
		}
		if v.Release, err = repo.FirstTagContaining(ctx, c.Hash); err != nil {
			fail(err)
			return
		}
		if v.Release != "" {
			v.ReleaseHref = releaseURL(p.Key, v.Release)
		}
		links, err := pageLinks(ctx, d, false, nil, []string{c.Subject})
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		v.Main, v.Short, v.Hash = repo.Main, c.Short, c.Hash
		v.Subject = markdown.LinkText(c.Subject, links)
		v.Author, v.When = c.Author, timefmt.DisplayUTC(c.At)
		show(http.StatusOK)
	}
}

// BranchView is GET /p/{key}/branches/*: a local branch, its commits not on
// main, whether it is merged and the run on it.
func BranchView(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		name := filePath(r)
		if !gitread.ValidRev(name) {
			NotFound(d)(w, r)
			return
		}
		v := templates.BranchView{Project: p, Name: name, Main: p.MainBranch}
		ctx, cancel := context.WithTimeout(r.Context(), statusTimeout)
		defer cancel()
		show := func(status int) { render(w, r, d, status, templates.BranchPage(v)) }
		repo, f := openRepo(ctx, d, p)
		if f != nil {
			v.Problem = f.Message
			show(f.Status)
			return
		}
		v.Main = repo.Main
		fail := func(err error) {
			if r.Context().Err() != nil {
				return
			}
			if f, ok := gitViewProblem(ctx, d, p, err); ok {
				v.Problem = f.Message
				show(f.Status)
				return
			}
			serverError(w, r, d, err)
		}
		if _, err := repo.BranchHead(ctx, name); errors.Is(err, gitread.ErrNoRev) {
			v.Problem = "No branch " + name + " in the repository."
			show(http.StatusNotFound)
			return
		} else if err != nil {
			fail(err)
			return
		}
		if name == repo.Main {
			v.IsMain = true
			show(http.StatusOK)
			return
		}
		cs, err := repo.BranchCommits(ctx, "refs/heads/"+name, maxViewCommits+1)
		if err != nil {
			fail(err)
			return
		}
		if v.More = len(cs) > maxViewCommits; v.More {
			cs = cs[:maxViewCommits]
		}
		if v.Merged, err = repo.Merged(ctx, "refs/heads/"+name); err != nil {
			fail(err)
			return
		}
		if v.Rows, err = commitRows(ctx, d, p, cs); err != nil {
			serverError(w, r, d, err)
			return
		}
		run, err := d.R.GetRunByBranch(ctx, gen.GetRunByBranchParams{ProjectID: p.ID, Branch: name})
		switch {
		case err == nil:
			v.Run, v.RunHref = run.Name, "/p/"+p.Key+"/runs/"+run.Name
		case !errors.Is(err, sql.ErrNoRows):
			serverError(w, r, d, err)
			return
		}
		show(http.StatusOK)
	}
}

// ReleaseView is GET /p/{key}/releases/*: a local tag and the commits since
// the tag before it in version order.
func ReleaseView(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		tag := filePath(r)
		if !gitread.ValidRev(tag) {
			NotFound(d)(w, r)
			return
		}
		v := templates.ReleaseView{Project: p, Tag: tag}
		ctx, cancel := context.WithTimeout(r.Context(), statusTimeout)
		defer cancel()
		show := func(status int) { render(w, r, d, status, templates.ReleasePage(v)) }
		repo, f := openRepo(ctx, d, p)
		if f != nil {
			v.Problem = f.Message
			show(f.Status)
			return
		}
		fail := func(err error) {
			if r.Context().Err() != nil {
				return
			}
			if f, ok := gitViewProblem(ctx, d, p, err); ok {
				v.Problem = f.Message
				show(f.Status)
				return
			}
			serverError(w, r, d, err)
		}
		tags, err := repo.Tags(ctx)
		if err != nil {
			fail(err)
			return
		}
		i := slices.Index(tags, tag)
		if i < 0 {
			// Older than the newest 1,000 tags, or not a tag at all.
			exists, err := repo.TagExists(ctx, tag)
			if err != nil {
				fail(err)
				return
			}
			if !exists {
				v.Problem = "No tag " + tag + " in the repository."
				show(http.StatusNotFound)
				return
			}
			v.Problem = "Can't tell which release came before " + tag + "."
			show(http.StatusOK)
			return
		}
		if i+1 < len(tags) {
			v.Previous = tags[i+1]
			v.PreviousHref = releaseURL(p.Key, v.Previous)
		}
		cs, err := repo.Range(ctx, v.Previous, tag, maxViewCommits+1)
		if err != nil {
			fail(err)
			return
		}
		if v.More = len(cs) > maxViewCommits; v.More {
			cs = cs[:maxViewCommits]
		}
		if v.Rows, err = commitRows(ctx, d, p, cs); err != nil {
			serverError(w, r, d, err)
			return
		}
		show(http.StatusOK)
	}
}
