package handlers

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/runs"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// Limits of the runs pages (W-R19, W-R20).
const (
	maxMergedRuns     = 200
	maxRunWorkLog     = 100
	maxRunBranchLog   = 100
	maxRunCommitsFrom = 20
)

// runsGitProblem is "Can't check the branch: why." when git can't be
// asked for p at all, said without running git (a page's render runs
// none); "" when a fragment may ask.
func runsGitProblem(d Deps, p gen.Project) string {
	var err error
	switch {
	case p.RepoPath == "":
		err = runs.ErrNoRepo
	case d.Git == nil:
		err = gitread.ErrNoGit
	default:
		err = d.Git.Problem()
	}
	if err == nil {
		return ""
	}
	return "Can't check the branch: " + runs.Reason(err)
}

func maker(name, display string) string {
	return core.ActorName(gen.Actor{Name: name, DisplayName: display})
}

// runRows is the list's rows with their states: open runs, then at most
// maxMergedRuns merged ones (more says there were others). withGit asks
// git for the states (a fragment); the problem is Load's.
func runRows(ctx context.Context, d Deps, p gen.Project, withGit bool) (open, merged []templates.RunRow, more bool, problem string, err error) {
	rows, err := d.R.ListProjectRuns(ctx, p.ID)
	if err != nil {
		return nil, nil, false, "", err
	}
	var list []gen.Run
	var shown []gen.ListProjectRunsRow
	nMerged := 0
	for _, r := range rows {
		if r.MergedHead != "" {
			if nMerged++; nMerged > maxMergedRuns {
				more = true
				continue
			}
		}
		shown = append(shown, r)
		list = append(list, gen.Run{ID: r.ID, ProjectID: r.ProjectID, Name: r.Name, Branch: r.Branch, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, MergedHead: r.MergedHead})
	}
	if withGit {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, statusTimeout)
		defer cancel()
	}
	views, err := runs.Load(ctx, d.R, d.runGit(), p, list, withGit)
	if err != nil {
		return nil, nil, false, "", err
	}
	now := d.Now()
	for i, v := range views {
		r := shown[i]
		at, _ := timefmt.Parse(r.CreatedAt)
		row := templates.RunRow{
			Name: r.Name, Branch: r.Branch, Maker: maker(r.MakerName, r.MakerDisplayName), MakerID: r.CreatedBy,
			Ago: timefmt.Ago(at, now, nil), Tickets: int(r.TicketCount),
			State: string(v.State), Label: v.State.Label(), Note: v.Note,
		}
		if v.GitProblem != "" {
			problem = v.GitProblem
		}
		if r.MergedHead != "" {
			merged = append(merged, row)
		} else {
			open = append(open, row)
		}
	}
	return open, merged, more, problem, nil
}

// RunsList is GET /p/{key}/runs (VAQ-137, W-R19): the project's runs from
// the database, open first, merged folded. It runs no git: the states are
// "…" until /p/{key}/runs-state answers, or the problem says why they can't
// be read.
func RunsList(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		open, merged, more, _, err := runRows(r.Context(), d, p, false)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		v := templates.RunsView{Project: p, Open: open, Merged: merged, MergedMore: more}
		if v.Audits, v.ShowAudits, err = auditRows(r.Context(), d, p); err != nil {
			serverError(w, r, d, err)
			return
		}
		if v.Problem = runsGitProblem(d, p); v.Problem == "" {
			// A full page starts at "…"; a live refresh keeps each chip at
			// the database's state until the fragment answers.
			v.Fetch = len(open)+len(merged) > 0
			v.Lazy = v.Fetch && r.Header.Get("HX-Request") != "true"
		}
		render(w, r, d, http.StatusOK, templates.RunsPage(v))
	}
}

// auditRows is the Audits section: the same read as the API's GET
// (auditKinds), four rows in kind order. It shows when the workflow is on or
// the project has any record (AC-R8), so a workflow-off project with none
// renders as it always did.
func auditRows(ctx context.Context, d Deps, p gen.Project) ([]templates.AuditRow, bool, error) {
	kinds, byID, err := auditKinds(ctx, d, p, "", 0)
	if err != nil {
		return nil, false, err
	}
	rows := make([]templates.AuditRow, 0, len(kinds.Kinds))
	any := false
	for _, k := range kinds.Kinds {
		row := templates.AuditRow{Kind: k.Kind, Label: core.AuditKindLabel(k.Kind), Never: k.Last == nil}
		if a := k.Last; a != nil {
			any = true
			row.By, row.ByID, row.Tickets = a.By, byID[a.ID], len(a.Tickets)
			row.Ago = auditAgo(*k.DaysSince, a.At, d.Now())
			if len(a.Commit) >= 7 {
				row.Commit = a.Commit[:7]
			}
		}
		rows = append(rows, row)
	}
	return rows, p.Workflow != 0 || any, nil
}

// auditAgo words days_since for a row: "2 days ago", "yesterday", or within
// the day the feed's words in lower case ("just now", "3 hours ago").
func auditAgo(days int, at string, now time.Time) string {
	switch {
	case days == 1:
		return "yesterday"
	case days > 1:
		return strconv.Itoa(days) + " days ago"
	}
	t, err := timefmt.Parse(at)
	if err != nil {
		return "today"
	}
	s := timefmt.Ago(t, now, nil)
	if s == "Yesterday" { // a calendar day back, under 24 hours
		return "yesterday"
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// RunsGit is GET /p/{key}/runs-state: every listed run's state out of band,
// from one read of the repo (W-R6).
func RunsGit(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		open, merged, _, problem, err := runRows(r.Context(), d, p, true)
		if err != nil {
			if r.Context().Err() == nil {
				d.Logger.ErrorContext(r.Context(), "runs states", "err", err)
			}
			serverError(w, r, d, err)
			return
		}
		renderPart(w, r, d, http.StatusOK, templates.RunsGitAnswer(slices.Concat(open, merged), problem))
	}
}

// runFromURL is the {key} project and its {name} run; another case of the
// name redirects to the lower-case one (301, W-R12). An unknown run goes to
// the runs list with "No run nope in VAQ." (a missing entity is never a
// 404); its htmx fragment reloads the page with that toast instead.
func runFromURL(w http.ResponseWriter, r *http.Request, d Deps) (gen.Project, gen.Run, bool) {
	p, ok := projectFromURL(w, r, d)
	if !ok {
		return p, gen.Run{}, false
	}
	name := chi.URLParam(r, "name")
	run, err := core.ResolveRun(r.Context(), d.R, p.ID, name)
	if errors.Is(err, core.ErrNotFound) {
		msg := "No run " + units.Clip(strings.ToLower(strings.TrimSpace(name)), 40) + " in " + p.Key + "."
		if r.Header.Get("HX-Request") == "true" {
			refreshWith(w, msg)
		} else {
			redirectWithFlash(w, r, flash.Error, msg, "/p/"+p.Key+"/runs")
		}
		return p, run, false
	}
	if err != nil {
		serverError(w, r, d, err)
		return p, run, false
	}
	if name != run.Name {
		to := strings.Replace(r.URL.Path, "/runs/"+name, "/runs/"+run.Name, 1)
		if r.URL.RawQuery != "" {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, http.StatusMovedPermanently)
		return p, run, false
	}
	return p, run, true
}

// runHead is the header for run: its state is the database's, or git's
// when withGit (view is then Load's).
func runHead(ctx context.Context, d Deps, p gen.Project, run gen.Run, withGit bool) (templates.RunHeadView, runs.View, error) {
	h := templates.RunHeadView{Project: p, Name: run.Name, Branch: run.Branch, BranchHref: branchURL(p.Key, run.Branch)}
	u, err := d.R.GetActor(ctx, run.CreatedBy)
	if err != nil {
		return h, runs.View{}, err
	}
	h.Maker, h.MakerID = core.ActorName(u), u.ID
	at, _ := timefmt.Parse(run.CreatedAt)
	h.Ago = timefmt.Ago(at, d.Now(), nil)
	if withGit {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, statusTimeout)
		defer cancel()
	}
	views, err := runs.Load(ctx, d.R, d.runGit(), p, []gen.Run{run}, withGit)
	if err != nil || len(views) == 0 {
		return h, runs.View{}, err
	}
	v := views[0]
	h.State, h.Label, h.Note, h.Problem = string(v.State), v.State.Label(), v.Note, v.GitProblem
	if p.RepoPath != "" {
		ss, err := runSessions(ctx, d, p, run)
		if err != nil {
			return h, v, err
		}
		h.Sessions = ss
	}
	return h, v, nil
}

// runSessions is the live sessions on the run's branch in the project's
// repository, with their Now state.
func runSessions(ctx context.Context, d Deps, p gen.Project, run gen.Run) ([]templates.RunSession, error) {
	rows, err := d.R.ListRunSessions(ctx, gen.ListRunSessionsParams{Branch: run.Branch, RepoRoot: filepath.Clean(p.RepoPath)})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	live, err := board.LoadNow(ctx, d.R, d.Now())
	if err != nil {
		return nil, err
	}
	state := map[string]board.NowState{}
	for _, s := range live {
		state[s.ID] = s.State
	}
	var out []templates.RunSession
	for _, r := range rows {
		out = append(out, templates.RunSession{Name: r.Name, Worktree: r.Worktree, State: cmpState(state[r.ID])})
	}
	return out, nil
}

func cmpState(s board.NowState) board.NowState {
	if s == "" {
		return board.NowWorking
	}
	return s
}

// RunPage is GET /p/{key}/runs/{name} (W-R20): tickets, approvals and the
// work log from the database, with the header's state and the commits as
// placeholders the git fragment fills. It runs no git.
func RunPage(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, run, ok := runFromURL(w, r, d)
		if !ok {
			return
		}
		ctx := r.Context()
		h, view, err := runHead(ctx, d, p, run, false)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		if h.Problem = runsGitProblem(d, p); h.Problem == "" {
			h.Lazy = true
		}
		v := templates.RunView{Head: h}
		v.Commits = templates.RunCommitsView{Lazy: h.Lazy, Problem: h.Problem, Branch: run.Branch}
		if v.Tickets, err = runTicketRows(ctx, d, p, run, view); err != nil {
			serverError(w, r, d, err)
			return
		}
		if v.Criteria, err = runCriteria(ctx, d, view); err != nil {
			serverError(w, r, d, err)
			return
		}
		lk := newLinkSet(d, false)
		if v.Cards, v.Approvals, err = runApprovals(ctx, d, p, run, lk); err != nil {
			serverError(w, r, d, err)
			return
		}
		if v.Work, v.WorkMore, err = runWorkLog(ctx, d, p, run, lk); err != nil {
			serverError(w, r, d, err)
			return
		}
		if _, err = lk.finish(ctx); err != nil {
			serverError(w, r, d, err)
			return
		}
		render(w, r, d, http.StatusOK, templates.RunPage(v))
	}
}

// runTicketRows are the run's tickets with their planned tier and the
// models their events report since the run was made; a model that isn't
// any harness's for that tier in the project's tier map is noted (W-R8).
func runTicketRows(ctx context.Context, d Deps, p gen.Project, run gen.Run, view runs.View) ([]templates.RunTicketRow, error) {
	rows, err := d.R.ListRunModels(ctx, []string{run.ID})
	if err != nil {
		return nil, err
	}
	models := map[string][]string{}
	for _, m := range rows {
		models[m.TicketID] = append(models[m.TicketID], m.Model)
	}
	tm := core.EffectiveTierMap(p.TierMap)
	var out []templates.RunTicketRow
	for _, t := range view.Tickets {
		row := templates.RunTicketRow{Key: t.Key, Title: t.Title, Status: t.Status, Category: t.Category, Tier: t.Tier, Models: models[t.ID]}
		tier := t.Tier
		if tier == "" {
			tier = "standard"
		}
		var odd []string
		for _, m := range row.Models {
			match := false
			for h := range tm {
				if tm.Model(h, tier) == m {
					match = true
				}
			}
			if !match {
				odd = append(odd, m)
			}
		}
		switch {
		case len(row.Models) == 0:
			row.Note = "model not reported"
		case len(odd) > 0:
			row.Note = "planned " + tier + "; worked by " + strings.Join(odd, ", ")
		}
		out = append(out, row)
	}
	return out, nil
}

// runCriteria are the lines for the run's tickets with criteria open
// (VAQ-331), as a merge approval's card shows them, in the run's order:
// one read for all its tickets.
func runCriteria(ctx context.Context, d Deps, view runs.View) ([]templates.CriteriaLine, error) {
	ids := make([]string, 0, len(view.Tickets))
	for _, t := range view.Tickets {
		ids = append(ids, t.ID)
	}
	counts, err := criteriaCounts(ctx, d, ids)
	if err != nil {
		return nil, err
	}
	var out []templates.CriteriaLine
	for _, t := range view.Tickets {
		if c := counts[t.ID]; c != nil && c.Done < c.Total {
			out = append(out, templates.CriteriaLine{Key: t.Key, Text: openCriteriaWarning(c.Total-c.Done, c.Total)})
		}
	}
	return out, nil
}

// runApprovals are the merge and release approvals naming the run: open
// and held ones as decision cards, answered ones as lines with their
// pinned head or tag.
func runApprovals(ctx context.Context, d Deps, p gen.Project, run gen.Run, lk *linkSet) ([]templates.DecisionCardView, []templates.RunApproval, error) {
	decs, err := d.R.ListRunDecisions(ctx, gen.ListRunDecisionsParams{ProjectID: p.ID, Name: run.Name})
	if err != nil {
		return nil, nil, err
	}
	rel, err := d.R.ListRunReleaseDecisions(ctx, run.ID)
	if err != nil {
		return nil, nil, err
	}
	var cards []gen.Decision
	var lines []templates.RunApproval
	seen := map[string]bool{}
	now := d.Now()
	for _, x := range slices.Concat(decs, rel) {
		if seen[x.ID] || x.Kind != core.DecisionApproval || (x.Subject != "merge" && x.Subject != "release") {
			continue
		}
		seen[x.ID] = true
		switch {
		case x.State == "open", x.State == "answered" && x.Held == 1:
			cards = append(cards, x)
		case x.State == "answered":
			l := templates.RunApproval{Subject: strings.ToUpper(x.Subject[:1]) + x.Subject[1:], Answer: x.Answer}
			if x.Subject == "merge" && x.Head != "" {
				l.Pinned = runs.Short(x.Head)
			} else if x.Tag != "" {
				l.Pinned = x.Tag
			}
			if at, err := timefmt.Parse(x.AnsweredAt.String); err == nil {
				l.Ago = timefmt.Ago(at, now, nil)
			}
			lines = append(lines, l)
		}
	}
	if len(cards) == 0 {
		return nil, lines, nil
	}
	cs, err := decisionCardsWith(ctx, d, cards, "/p/"+p.Key+"/runs/"+run.Name, lk)
	for i := range cs {
		cs[i].Criteria = nil // the run page lists them above its cards (VAQ-335)
	}
	return cs, lines, err
}

// runWorkLog is every ticket's entries together, newest first, with
// consecutive entries on one ticket by one author folded into one group.
func runWorkLog(ctx context.Context, d Deps, p gen.Project, run gen.Run, lk *linkSet) ([]templates.RunWorkGroup, bool, error) {
	rows, err := d.R.ListRunWorkLog(ctx, gen.ListRunWorkLogParams{RunID: run.ID, Max: maxRunWorkLog + 1})
	if err != nil {
		return nil, false, err
	}
	more := len(rows) > maxRunWorkLog
	rows = rows[:min(len(rows), maxRunWorkLog)]
	var out []templates.RunWorkGroup
	now := d.Now()
	var bodies []string
	for _, w := range rows {
		at, _ := timefmt.Parse(w.At)
		author := maker(w.AuthorName, w.AuthorDisplayName)
		e := templates.WorkLogRow{
			ID: w.ID, Author: author, AuthorID: w.ActorID, Ago: timefmt.Ago(at, now, nil),
			First: workLogFirstLine(w.Body, w.Kind), Next: w.Kind == core.WorkLogNext, AuthorHref: templates.ActorHref(ctx, p.Key, w.ActorID),
		}
		bodies = append(bodies, w.Body)
		key := core.TicketKey{Project: w.ProjectKey, Number: w.TicketNumber}.String()
		if n := len(out); n > 0 && out[n-1].AuthorID == w.ActorID && out[n-1].Key == key {
			out[n-1].Entries = append(out[n-1].Entries, e)
			continue
		}
		out = append(out, templates.RunWorkGroup{Key: key, Author: author, AuthorID: w.ActorID, Ago: e.Ago, Entries: []templates.WorkLogRow{e}})
	}
	i := 0
	for g := range out {
		for e := range out[g].Entries {
			lk.md(bodies[i], &out[g].Entries[e].Body)
			i++
		}
	}
	return out, more, nil
}

// RunGit is GET /p/{key}/runs/{name}/git: the header with git's state and
// the commits, out of band (W-R6). Git trouble is the page's own line:
// "Can't check the branch: {why}.", the rest untouched.
func RunGit(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, run, ok := runFromURL(w, r, d)
		if !ok {
			return
		}
		ctx := r.Context()
		h, view, err := runHead(ctx, d, p, run, true)
		if err != nil {
			if ctx.Err() == nil {
				d.Logger.ErrorContext(ctx, "run state", "err", err)
			}
			serverError(w, r, d, err)
			return
		}
		c := templates.RunCommitsView{Branch: run.Branch, Problem: h.Problem}
		if h.Problem == "" {
			if err := runCommits(ctx, d, p, run, view, &c); err != nil {
				if ctx.Err() != nil {
					return
				}
				d.Logger.WarnContext(ctx, "run commits", "project", p.Key, "run", run.Name, "err", err)
				c.Problem = "Can't check the branch: " + runs.Reason(err)
			}
		}
		renderPart(w, r, d, http.StatusOK, templates.RunGitAnswer(h, c))
	}
}

// runCommits fills c: the branch's commits past main while the run is
// unmerged; once merged, its tickets' commits on main, from the commits
// cache, for the first maxRunCommitsFrom tickets.
func runCommits(ctx context.Context, d Deps, p gen.Project, run gen.Run, view runs.View, c *templates.RunCommitsView) error {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	repo, err := d.runGit().Open(ctx, p.RepoPath, p.MainBranch, p.Remote)
	if err != nil {
		return err
	}
	now := d.Now()
	row := func(k gitread.Commit) templates.CommitRow {
		return templates.CommitRow{Short: k.Short, Subject: k.Subject, Author: k.Author, Ago: timefmt.Ago(k.At, now, nil)}
	}
	if view.State != runs.Merged && view.State != runs.Released && run.MergedHead == "" {
		cs, err := repo.BranchCommits(ctx, run.Branch, maxRunBranchLog)
		if errors.Is(err, gitread.ErrNoRev) {
			return nil // no such branch yet: no commits
		}
		if err != nil {
			return err
		}
		for _, k := range cs {
			c.Commits = append(c.Commits, row(k))
		}
		return nil
	}
	tickets := view.Tickets
	if len(tickets) > maxRunCommitsFrom {
		tickets = tickets[:maxRunCommitsFrom]
		c.Note = "Showing the commits of the first 20 tickets."
	}
	type timed struct {
		at  time.Time
		row templates.CommitRow
	}
	var all []timed
	seen := map[string]bool{}
	for _, t := range tickets {
		key, num := splitKey(t.Key)
		tc, _, err := commitsFor(ctx, d, repo, gen.Ticket{ID: t.ID, Number: num}, gen.Project{Key: key})
		if err != nil {
			return err
		}
		for _, k := range tc.Commits {
			if seen[k.Hash] {
				continue
			}
			seen[k.Hash] = true
			at, _ := timefmt.Parse(k.At)
			all = append(all, timed{at, templates.CommitRow{Short: k.Short, Subject: k.Subject, Author: k.Author, Ago: timefmt.Ago(at, now, nil)}})
		}
	}
	slices.SortStableFunc(all, func(a, b timed) int { return b.at.Compare(a.at) })
	for _, x := range all[:min(len(all), maxRunBranchLog)] {
		c.Commits = append(c.Commits, x.row)
	}
	return nil
}

// splitKey is "VAQ-12" as its project key and number.
func splitKey(k string) (string, int64) {
	n, _ := core.ParseTicketKey(k)
	return n.Project, n.Number
}
