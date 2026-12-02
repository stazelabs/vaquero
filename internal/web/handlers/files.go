package handlers

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/markdown"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// FileView is GET /p/{key}/files/*?at=REV: a repo file at main, or at a
// revision. Opened at main from a ticket's reference (?ref=ID) whose
// approval pinned the file, it says when the file changed, was renamed or
// left main since (fileSince). A path or revision Vaquero won't pass to git is the 404 page,
// before git runs; a missing file or revision is a 404 that names it.
func FileView(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		name, at, f := fileInput(r)
		if f != nil {
			NotFound(d)(w, r)
			return
		}
		v := templates.FileView{Project: p, Path: name, At: at, Main: p.MainBranch, MainURL: fileURL(p.Key, name, "")}
		repo, f := openRepo(r.Context(), d, p)
		if f != nil {
			v.Problem = f.Message
			render(w, r, d, f.Status, templates.FilePage(v))
			return
		}
		v.Main = repo.Main
		if at == "" {
			v.Since = fileSince(r.Context(), d, repo, p, name, r.URL.Query().Get("ref"))
		}
		file, f, err := readFile(r.Context(), repo, name, at)
		if err != nil {
			f = repoTrouble(r.Context(), d, p, err)
		}
		if err != nil && f == nil {
			serverError(w, r, d, err)
			return
		}
		if f != nil {
			v.Problem = f.Message
			render(w, r, d, f.Status, templates.FilePage(v))
			return
		}
		v.Size, v.TooLarge, v.Binary, v.Markdown = units.SizeWords(file.Size), file.TooLarge, file.Binary, file.Markdown
		if file.Text != nil {
			if file.Markdown {
				var heads []markdown.Heading
				var ok bool
				v.Body, heads, ok = markdown.RenderDocHeadings(*file.Text, markdown.AtRevision(at))
				// A file the parser failed on shows as written, with no
				// Tickets panel (VAQ-336).
				if at == "" && ok {
					var err error
					if v.Spec, err = specPanel(r.Context(), d, p, name, heads); err != nil {
						serverError(w, r, d, err)
						return
					}
				}
			} else {
				v.Text = *file.Text
			}
		}
		render(w, r, d, http.StatusOK, templates.FilePage(v))
	}
}

// commitsView is the ticket page's Commits section before its fragment
// loads: the problem at once when there is no repository or no git (no git
// runs), else a section that asks for the fragment.
// commitsWanted is whether the commits route will run git for p: it has a
// repo and git exists. Only then does it need a slot of the GitGate.
func commitsWanted(d Deps, p gen.Project) bool {
	return commitsView(d, p, "").Lazy
}

func commitsView(d Deps, p gen.Project, key string) templates.CommitsView {
	v := templates.CommitsView{Key: key, ProjectKey: p.Key}
	switch {
	case p.RepoPath == "":
		v.Problem = "No repository set for this project."
	case gitMissing(d) != "":
		v.Problem = gitMissing(d)
	default:
		v.Lazy = true
	}
	return v
}

// TicketCommits is GET /t/{ticket}/commits, the ticket page's Commits
// section, read once the page has loaded so git never slows the page. It
// also answers the strip's git cells out of band (ruling V-R16), from the
// same reads.
func TicketCommits(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		if commitsWanted(d, p) {
			release, ok := d.GitGate.try()
			if !ok {
				refuseBusy(w)
				v := commitsView(d, p, ticketKey(p, t.Number))
				v.Lazy, v.Problem = false, gitBusyNote
				renderPart(w, r, d, http.StatusServiceUnavailable, templates.CommitsSection(v))
				return
			}
			defer release()
		}
		v, git, err := loadCommits(r.Context(), d, t, p)
		switch {
		case err == nil:
		case r.Context().Err() != nil:
			return // the tab closed; nothing to answer or log
		default:
			if f := repoTrouble(r.Context(), d, p, err); f != nil {
				v.Problem = f.Message
				break
			}
			d.Logger.ErrorContext(r.Context(), "ticket commits", "err", err)
			v.Problem = "Can't read the commits now."
		}
		strip, err := commitsStrip(r, d, t, p, v.Key, git)
		if err != nil || strip == nil {
			if err != nil && r.Context().Err() == nil {
				d.Logger.ErrorContext(r.Context(), "ticket strip", "err", err)
			}
			renderPart(w, r, d, http.StatusOK, templates.CommitsSection(v))
			return
		}
		renderPart(w, r, d, http.StatusOK, templates.CommitsAnswer(v, *strip))
	}
}

// loadCommits is the Commits section's view and the strip's git cells,
// both from one set of reads. The cells are nil when the commits couldn't
// be read.
func loadCommits(ctx context.Context, d Deps, t gen.Ticket, p gen.Project) (templates.CommitsView, *templates.StripGit, error) {
	key := ticketKey(p, t.Number)
	v := commitsView(d, p, key)
	v.Lazy = false
	if v.Problem != "" {
		return v, nil, nil
	}
	repo, f := openRepo(ctx, d, p)
	if f != nil {
		v.Problem = f.Message
		return v, nil, nil
	}
	tc, rm, err := commitsFor(ctx, d, repo, t, p)
	if err != nil {
		return v, nil, err
	}
	now := d.Now()
	for _, c := range tc.Commits {
		at, _ := timefmt.Parse(c.At)
		v.Commits = append(v.Commits, templates.CommitRow{Short: c.Short, Hash: c.Hash, Href: commitURL(p.Key, c.Hash), Subject: c.Subject, Author: c.Author, Ago: timefmt.Ago(at, now, nil)})
	}
	v.Added, v.Removed, v.Released = tc.Diffstat.Added, tc.Diffstat.Removed, tc.Released
	for _, f := range tc.Diffstat.Files {
		v.Files = append(v.Files, templates.CommitFile{Path: f, URL: fileURL(p.Key, f, "")})
	}
	g := &templates.StripGit{
		Commits:  templates.StripCell{Value: "none yet", Href: "#commits", Stage: "open"},
		Merged:   templates.StripCell{Value: "not yet", Href: "#commits", Stage: "open"},
		Released: templates.StripCell{Value: "—", Href: "#commits", Stage: "open"},
	}
	if n := len(tc.Commits); n > 0 {
		word := strconv.Itoa(n) + " commits"
		if n == 1 {
			word = "1 commit"
		}
		g.Commits = templates.StripCell{Value: word + " · +" + strconv.Itoa(v.Added) + " −" + strconv.Itoa(v.Removed), Href: "#commits", Stage: "done"}
		g.Merged = templates.StripCell{Value: "main ✓", Href: "#commits", Stage: "done"}
		if repo.Remote != "" {
			switch on, known := rm.on, rm.known; {
			case !known:
				g.Merged.Value, g.Merged.Stage = "main ✓ · unknown until fetched", "open"
			case on:
				g.Merged.Value = "main ✓ · " + repo.Remote + " ✓"
			default:
				g.Merged.Value, g.Merged.Stage = "main ✓ · "+repo.Remote+" not yet", "open"
			}
		}
	}
	if tc.Released != "" {
		g.Released = templates.StripCell{Value: tc.Released, Href: "#commits", Stage: "done"}
	}
	if len(tc.Commits) > 0 {
		g.Merged.Href = commitURL(p.Key, tc.Commits[0].Hash)
	}
	if tc.Released != "" {
		v.ReleasedHref = releaseURL(p.Key, tc.Released)
		g.Released.Href = v.ReleasedHref
	}
	run, err := runCell(ctx, d, t, p, true)
	if err != nil {
		return v, nil, err
	}
	// Branch lines are extra: a failure to read them leaves them out.
	if v.Branches, err = ticketBranches(ctx, d, repo, t, p, run); err != nil {
		if ctx.Err() == nil {
			d.Logger.WarnContext(ctx, "ticket branches", "project", p.Key, "err", err)
		}
		v.Branches = nil
	}
	if run.lazy {
		g.Run = runCommitsCell(ctx, d, repo, run)
		g.Run.Href = run.cell.Href
	}
	return v, g, nil
}

// commitsStrip is the strip with its git cells filled from the Commits
// request, "—" when the commits couldn't be read; nil when the page has
// no strip.
func commitsStrip(r *http.Request, d Deps, t gen.Ticket, p gen.Project, key string, g *templates.StripGit) (*templates.StripView, error) {
	ctx := r.Context()
	var refs []gen.TicketRef
	var planRev int64
	var rv *templates.ReadinessView
	var rd *readiness.Readiness
	if p.Workflow == 1 {
		var err error
		if refs, err = d.R.ListTicketRefs(ctx, t.ID); err != nil {
			return nil, err
		}
		plans, err := d.R.ListPlanRevisionsForTickets(ctx, []string{t.ID})
		if err != nil {
			return nil, err
		}
		if len(plans) > 0 {
			planRev = plans[0].Revision
		}
		status, err := d.R.GetStatus(ctx, t.StatusID)
		if err != nil {
			return nil, err
		}
		if rv, _, rd, err = ticketReadiness(r, d, t, p, status, key); err != nil {
			return nil, err
		}
	}
	s, err := stripFor(r, d, t, p, key, refs, planRev, rv, rd)
	if err != nil || s == nil {
		return s, err
	}
	if g == nil {
		dash := templates.StripCell{Value: "—", Href: "#commits", Stage: "open"}
		g = &templates.StripGit{Commits: dash, Merged: dash, Released: dash}
	}
	s.Git, s.Cells = true, g
	if g.Run != nil {
		s.Run, s.RunLazy = g.Run, false
	} else if s.RunLazy {
		s.Run.Value, s.RunLazy = strings.TrimSuffix(s.Run.Value, "…")+"—", false
	}
	s.Resolve()
	return s, nil
}

// maxTicketBranches bounds the branch lines of the Commits section.
const maxTicketBranches = 5

// ticketBranches are the local branches that look like the ticket's: named
// "{key lower}-…" for any key it has had, and the branch of its unmerged
// run (AA-R10), each with its commits not on main. One for-each-ref finds
// them; a count is kept while the branch and main stay where they were.
func ticketBranches(ctx context.Context, d Deps, repo *gitread.Repo, t gen.Ticket, p gen.Project, run runInfo) ([]templates.BranchLine, error) {
	keys, err := ticketKeys(ctx, d, t, p)
	if err != nil {
		return nil, err
	}
	tips, err := repo.RefTips(ctx, "refs/heads/")
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range tips {
		if name == repo.Main {
			continue
		}
		for _, k := range keys {
			if l := strings.ToLower(k); name == l || strings.HasPrefix(name, l+"-") {
				names = append(names, name)
				break
			}
		}
	}
	slices.Sort(names)
	// The unmerged run's branch comes first, so the cap never drops it.
	if _, ok := tips[run.branch]; run.branch != "" && !run.merged && ok && run.branch != repo.Main {
		names = slices.DeleteFunc(names, func(n string) bool { return n == run.branch })
		names = append([]string{run.branch}, names...)
	}
	names = names[:min(len(names), maxTicketBranches)]
	var out []templates.BranchLine
	for _, name := range names {
		n, err := branchCount(ctx, d, repo, name, tips[name], tips[repo.Main])
		if err != nil {
			return nil, err
		}
		out = append(out, templates.BranchLine{Name: name, Href: branchURL(p.Key, name), Count: min(n, maxViewCommits), More: n > maxViewCommits, Main: repo.Main})
	}
	return out, nil
}

// branchCount is the commits branch (at tip) has that main (at head) hasn't,
// from the commits cache while both stay put.
func branchCount(ctx context.Context, d Deps, repo *gitread.Repo, branch, tip, head string) (int, error) {
	id := "b\x00" + repo.Path + "\x00" + branch + "\x00" + tip + "\x00" + head
	if cc := d.Commits; cc != nil {
		cc.mu.Lock()
		n, ok := cc.runs[id]
		cc.mu.Unlock()
		if ok {
			return n, nil
		}
	}
	cs, err := repo.BranchCommits(ctx, "refs/heads/"+branch, maxViewCommits+1)
	if err != nil {
		return 0, err
	}
	if cc := d.Commits; cc != nil && ctx.Err() == nil {
		cc.mu.Lock()
		if len(cc.runs) >= maxCachedCommits {
			clear(cc.runs)
		}
		cc.runs[id] = len(cs)
		cc.mu.Unlock()
	}
	return len(cs), nil
}

// specPanel is the file's Tickets panel (VAQ-151): the project's tickets
// that reference it, by the heading each names, from two reads (the
// references, the criteria counts). Nil when none does.
func specPanel(ctx context.Context, d Deps, p gen.Project, path string, heads []markdown.Heading) (*templates.SpecPanel, error) {
	rows, err := d.R.ListRefsToFile(ctx, gen.ListRefsToFileParams{ProjectID: p.ID, Target: path})
	if err != nil {
		return nil, fmt.Errorf("refs to file: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.TicketID)
	}
	counts, err := criteriaCounts(ctx, d, ids)
	if err != nil {
		return nil, err
	}
	sp := &templates.SpecPanel{}
	byAnchor := map[string][]templates.SpecTicket{}
	for _, r := range rows {
		t := templates.SpecTicket{Key: ticketKey(p, r.Number), Title: r.Title, Status: r.StatusName, Category: r.StatusCategory, Criteria: counts[r.TicketID]}
		if r.Anchor == "" {
			sp.Whole = append(sp.Whole, t)
		} else {
			byAnchor[r.Anchor] = append(byAnchor[r.Anchor], t)
		}
	}
	for _, h := range heads {
		sp.Sections = append(sp.Sections, templates.SpecSection{Heading: h, Tickets: byAnchor[h.Anchor]})
		delete(byAnchor, h.Anchor)
	}
	for _, r := range rows {
		if ts, ok := byAnchor[r.Anchor]; ok && r.Anchor != "" {
			sp.Stray = append(sp.Stray, ts...)
			delete(byAnchor, r.Anchor)
		}
	}
	return sp, nil
}
