package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// filterBar builds the filter row for a page at base: tags (the project's,
// as the board package read them with the cards) and the open milestones
// with their progress for the menus (one read, VAQ-372), and the assignee
// filter's name. The "No milestone" count is the board's to give.
func filterBar(r *http.Request, d Deps, p gen.Project, base string, f board.Filter, categories bool, tags []string) (templates.FilterBar, error) {
	b := templates.FilterBar{Base: base, Filter: f, Categories: categories, Tags: tags, NoMilestone: -1}
	ms, err := d.R.ListMilestoneProgress(r.Context(), p.ID)
	if err != nil {
		return b, err
	}
	for _, m := range ms {
		if !m.ClosedAt.Valid || m.ID == f.Milestone {
			mp := board.MilestoneProgress{ID: m.ID, Name: m.Name, Done: m.Done, Total: m.Total}
			if m.DueOn.Valid {
				mp.Due = timefmt.Day(m.DueOn.String)
			}
			b.Milestones = append(b.Milestones, mp)
		}
	}
	if f.Status != "" && categories {
		ss, err := d.R.ListStatuses(r.Context(), p.ID)
		if err != nil {
			return b, err
		}
		b.StatusName = "Unknown"
		for _, s := range ss {
			if s.ID == f.Status {
				b.StatusName = s.Name
			}
		}
	}
	if f.Assignee != "" {
		if a, err := d.R.GetActor(r.Context(), f.Assignee); err == nil {
			b.AssigneeName = core.ActorName(a)
		}
	}
	return b, nil
}

// ProjectFocus is the project's landing page: Next, In flight and Just
// finished. It takes the board's filters, so an old board address
// (/p/{key}?tag=ui) opens Focus filtered the same way.
func ProjectFocus(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		f := board.ParseFilter(r.URL.Query()).ForBoard()
		fo, err := board.LoadFocus(r.Context(), d.R, d.files(), p, d.Actor, f, d.Now())
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		// The live sessions come from the sidebar's read, so the page reads
		// them once; a failed read (the loader logs it) is today's lanes.
		fo.WithSessions(templates.NavOf(r.Context()).Now)
		bar, err := filterBar(r, d, p, projectPath(p, ""), fo.Filter, false, fo.Tags)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		work, err := focusWork(r, d, fo, d.Now())
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		stopped, err := focusStopped(r, d, p)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		render(w, r, d, http.StatusOK, templates.FocusPage(templates.FocusView{Focus: fo, Bar: bar, Work: work, Stopped: stopped}))
	}
}

// focusStopped is where p stopped when p is idle (VAQ-346), for the top of
// Focus; nil while it isn't, which costs one read.
func focusStopped(r *http.Request, d Deps, p gen.Project) (*board.Stopped, error) {
	_, idle, err := board.LastEvent(r.Context(), d.R, p, d.Now())
	if err != nil || !idle {
		return nil, err
	}
	st, err := loadStopped(r.Context(), d, p, d.Actor)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

// FocusFragment is the Focus view's lanes, for live refreshes.
func FocusFragment(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		now := d.Now()
		fo, err := board.LoadFocus(r.Context(), d.R, d.files(), p, d.Actor, board.ParseFilter(r.URL.Query()).ForBoard(), now)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		ss, err := board.LoadNow(r.Context(), d.R, now)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		fo.WithSessions(ss)
		work, err := focusWork(r, d, fo, now)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		render(w, r, d, http.StatusOK, templates.FocusSection(fo, work))
	}
}

// NowLast is a Working now block's third line (VAQ-233): the session's
// newest event, or the newest commit on its branch (main..branch) when
// that is newer and the session works in the project's repository (its
// repo root is the project's repo_path). Focus loads it after the page, so
// git never slows Focus. A session that isn't live in the project is a
// 404; in another repository, or without a repository, git or a readable
// branch, it is the event alone.
func NowLast(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		p, err := d.R.GetProjectByKey(ctx, strings.ToUpper(chi.URLParam(r, "key")))
		if errors.Is(err, sql.ErrNoRows) {
			NotFound(d)(w, r)
			return
		}
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		now := d.Now()
		ss, err := board.LoadNow(ctx, d.R, now)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		id := chi.URLParam(r, "session")
		mine := board.NowFor(ss, p.Key)
		i := slices.IndexFunc(mine, func(s board.NowSession) bool { return s.ID == id })
		if i < 0 {
			NotFound(d)(w, r)
			return
		}
		s := mine[i]
		var c *templates.NowCommit
		// Only the project's own repository's branch is the session's: one
		// tied here by a claim may work in another repository.
		if p.RepoPath != "" && s.Branch != "" && d.Git != nil && s.RepoRoot != "" && filepath.Clean(p.RepoPath) == filepath.Clean(s.RepoRoot) {
			if repo, fail := openRepo(ctx, d, p); fail == nil {
				if cs, err := repo.BranchCommits(ctx, s.Branch, 1); err == nil && len(cs) > 0 {
					c = &templates.NowCommit{Subject: cs[0].Subject, At: cs[0].At}
				}
			}
		}
		renderPart(w, r, d, http.StatusOK, templates.NowLast(s.Last, c, now))
	}
}

func loadBoard(r *http.Request, d Deps, p gen.Project, f board.Filter) (board.Board, error) {
	return board.Load(r.Context(), d.R, d.files(), p, d.Actor, f, d.Now())
}

// ProjectBoard is the project's board. A tab opened before the board
// moved here refreshes its live part (#board) from this address, so an
// htmx request aimed at #board gets the fragment.
func ProjectBoard(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		f := board.ParseFilter(r.URL.Query()).ForBoard()
		if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "board" {
			boardFragment(w, r, d, p, f)
			return
		}
		b, err := loadBoard(r, d, p, f)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		bar, err := filterBar(r, d, p, projectPath(p, "/board"), b.Filter, false, b.Tags)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		bar.NoMilestone = b.NoMilestone
		render(w, r, d, http.StatusOK, templates.BoardPage(templates.BoardView{Board: b, Bar: bar}))
	}
}

// BoardFragment is the board's swappable part, for live refreshes.
func BoardFragment(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		boardFragment(w, r, d, p, board.ParseFilter(r.URL.Query()).ForBoard())
	}
}

func boardFragment(w http.ResponseWriter, r *http.Request, d Deps, p gen.Project, f board.Filter) {
	b, err := loadBoard(r, d, p, f)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	render(w, r, d, http.StatusOK, templates.BoardSection(b))
}

// ListPageSize is how many tickets a done or cancelled group shows at a time.
const ListPageSize = 50

// listShown reads how many rows the browser shows of each paged group
// (shown=ID:N, comma-separated or repeated; the id is the group's, which
// may hold a colon: the number follows the last one), so a live refresh
// renders as many. Malformed entries are ignored.
func listShown(q url.Values) map[string]int {
	out := map[string]int{}
	for _, v := range q["shown"] {
		for part := range strings.SplitSeq(v, ",") {
			i := strings.LastIndexByte(part, ':')
			if i < 0 {
				continue
			}
			if k, err := strconv.Atoi(part[i+1:]); err == nil && k > 0 {
				out[part[:i]] = k
			}
		}
	}
	return out
}

// flatten is LoadList's columns as one run of cards in board order, the
// input of board.Arrange.
func flatten(cols []board.Column) []board.Card {
	var out []board.Card
	for _, c := range cols {
		out = append(out, c.Cards...)
	}
	return out
}

// listPage answers one page of a paged group's rows, with its "Show 50
// more" row. Bad input answers no rows: an offset that isn't a number from
// 0 to the group's size, or a group that isn't one of groups' paged ones
// (an unknown id, an open one, or one the filter leaves out).
func listPage(w http.ResponseWriter, r *http.Request, d Deps, base string, f board.Filter, groups []board.Group, group, offsetText string) {
	i := slices.IndexFunc(groups, func(g board.Group) bool { return g.ID == group && g.Closed })
	offset, err := strconv.Atoi(offsetText)
	if i < 0 || err != nil || offset < 0 || offset > len(groups[i].Cards) {
		w.WriteHeader(http.StatusOK)
		return
	}
	c := groups[i]
	end := min(offset+ListPageSize, len(c.Cards))
	g := templates.ListGroup{Group: c, Shown: c.Cards[offset:end], Paged: true}
	if end < len(c.Cards) {
		g.Next = end
		g.More = min(ListPageSize, len(c.Cards)-end)
	}
	render(w, r, d, http.StatusOK, templates.ListRows(base, f, g))
}

// listGroups turns arranged groups into the page's: open, except the
// closed ones, which show ListPageSize rows at a time (more when the page
// says it shows more: shown=ID:N) and are forced open when the list is
// filtered to a category or status.
func listGroups(q url.Values, f board.Filter, arranged []board.Group) []templates.ListGroup {
	shown := listShown(q)
	groups := make([]templates.ListGroup, 0, len(arranged))
	for _, a := range arranged {
		g := templates.ListGroup{Group: a, Shown: a.Cards, Open: true}
		if a.Closed {
			g.Paged = true
			g.Forced = f.Category != "" || f.Status != ""
			g.Open = g.Forced
			n := ListPageSize
			if want := shown[a.ID]; want > n {
				n = (want + ListPageSize - 1) / ListPageSize * ListPageSize
			}
			if n < len(a.Cards) {
				g.Shown, g.Next = a.Cards[:n], n
				g.More = min(ListPageSize, len(a.Cards)-n)
			}
		}
		groups = append(groups, g)
	}
	return groups
}

// ProjectListView lists every status (or, by `by=`, every priority,
// assignee or milestone) with every matching ticket, ordered by `sort=`
// (board.Arrange, AB-R5). Done and cancelled groups show ListPageSize at a
// time (more when the page says it shows more: shown=ID:N);
// ?group=ID&offset=N answers the rows of that group's next page alone
// (listPage).
func ProjectListView(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		oneProjectList(w, r, d, p, projectPath(p, "/list"), board.ParseFilter(r.URL.Query()), nil)
	}
}

// oneProjectList is project p's list at base: its own page, or a saved
// view (head) that covers p alone. ?group=ID&offset=N answers a paged
// group's next rows (listPage).
func oneProjectList(w http.ResponseWriter, r *http.Request, d Deps, p gen.Project, base string, f board.Filter, head *templates.ViewHead) {
	q := r.URL.Query()
	cols, tags, err := board.LoadList(r.Context(), d.R, d.files(), p, d.Actor, f)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	arranged := board.Arrange(flatten(cols), f.Arrangement(false))
	if q.Has("group") {
		listPage(w, r, d, base, f, arranged, q.Get("group"), q.Get("offset"))
		return
	}
	groups := listGroups(q, f, arranged)
	bar, err := filterBar(r, d, p, base, f, true, tags)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	bar.Arrange = true
	current, save := p.ID, f.WithProjects([]string{p.ID})
	if head != nil {
		// A view's projects are its filter's: the menu toggles them on the
		// view, and Save view copies the view as shown.
		current, save, bar.InView = "", f, true
	}
	if err := projectsMenu(r, d, &bar, current, f); err != nil {
		serverError(w, r, d, err)
		return
	}
	bar.Save = saveViewForm(r, save.Query(), bar.Href(f))
	bulk, err := bulkBar(r, d, []gen.Project{p}, tags, bar.Href(f))
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	render(w, r, d, listStatus(r), templates.ListPage(templates.ListView{Project: p, Filter: f, Groups: groups, Bar: bar, View: head, Bulk: bulk}))
}

// projectsMenu gives a list's filter bar the Projects menu's choices: the
// projects not archived, plus any the filter names (AB-R7). current is the
// project of a single project's list, "" for /list.
func projectsMenu(r *http.Request, d Deps, bar *templates.FilterBar, current string, f board.Filter) error {
	all, err := d.R.ListProjects(r.Context())
	if err != nil {
		return err
	}
	bar.CurrentProject = current
	bar.ProjectChoices = nil
	for _, p := range listedProjects(all, f.Projects, current) {
		bar.ProjectChoices = append(bar.ProjectChoices, templates.ProjectChoice{ID: p.ID, Key: p.Key})
	}
	return nil
}

// listedProjects are the projects a Projects menu offers: not archived, or
// named by the filter or the page, sorted by key.
func listedProjects(all []gen.ListProjectsRow, named []string, current string) []gen.Project {
	var out []gen.Project
	for _, p := range all {
		if !p.ArchivedAt.Valid || slices.Contains(named, p.ID) || p.ID == current {
			out = append(out, projectOf(p))
		}
	}
	slices.SortFunc(out, func(a, b gen.Project) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// AllListView is the list over several projects (AB-R7): GET /list, the
// projects named by repeated project=ids, else every project not archived.
// One project left answers 302 to its own list, with the rest of the
// filter; none, the page with no tickets. It reads each project once
// (board.LoadSpanning), through board.Arrange with Spanning.
func AllListView(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := board.ParseFilter(q).ForSpanning()
		all, err := d.R.ListProjects(r.Context())
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		var covered []gen.Project
		for _, p := range all {
			named := slices.Contains(f.Projects, p.ID)
			if named || (len(f.Projects) == 0 && !p.ArchivedAt.Valid) {
				covered = append(covered, projectOf(p))
			}
		}
		// A refused Save view drawn again stays on the page it came from.
		if _, redrawn := attemptOf(r); len(covered) == 1 && !q.Has("group") && !redrawn {
			rest := f.WithProjects(nil)
			http.Redirect(w, r, templates.FilterHref("/p/"+covered[0].Key+"/list", rest), http.StatusFound)
			return
		}
		spanningList(w, r, d, "/list", f, covered, nil)
	}
}

// spanningList is the list across covered at base: /list, or a saved view
// (head) over several projects. f is already ForSpanning.
func spanningList(w http.ResponseWriter, r *http.Request, d Deps, base string, f board.Filter, covered []gen.Project, head *templates.ViewHead) {
	q := r.URL.Query()
	cards, tags, err := board.LoadSpanning(r.Context(), d.R, d.files(), covered, d.Actor, f)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	arranged := board.Arrange(cards, f.Arrangement(true))
	if q.Has("group") {
		listPage(w, r, d, base, f, arranged, q.Get("group"), q.Get("offset"))
		return
	}
	groups := listGroups(q, f, arranged)
	bar := templates.FilterBar{Base: base, Filter: f, Categories: true, Tags: tags, Arrange: true, Spanning: true, InView: head != nil}
	if f.Assignee != "" {
		if a, err := d.R.GetActor(r.Context(), f.Assignee); err == nil {
			bar.AssigneeName = core.ActorName(a)
		}
	}
	if err := projectsMenu(r, d, &bar, "", f); err != nil {
		serverError(w, r, d, err)
		return
	}
	bar.Save = saveViewForm(r, f.Query(), bar.Href(f))
	bulk, err := bulkBar(r, d, covered, tags, bar.Href(f))
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	render(w, r, d, listStatus(r), templates.ListPage(templates.ListView{Filter: f, Groups: groups, Bar: bar, Spanning: true, View: head, Bulk: bulk}))
}

// refreshWith answers an htmx request whose page is out of date: the toast
// is queued and htmx reloads the page, which re-reads everything.
// refreshGone answers a live refresh of an object that is gone (a deleted
// project, a ticket or view that no longer resolves) with a reload of the
// page and nothing queued: the reload's own request lands on the nearest
// live page with the toast, once. Queueing a toast here would put a cookie
// in the browser that a delete's own redirect, racing this answer, could
// pick up in place of its own (VAQ-281).
func refreshGone(w http.ResponseWriter) {
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusOK)
}

func refreshWith(w http.ResponseWriter, msg string) {
	flash.Put(w, flash.Error, msg)
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusOK)
}

// TicketMove is a board drop: form status (a status id), before and after
// (the neighbours' ticket keys, either may be empty) and filter (the
// board's query string). An htmx request gets the refreshed board; a
// refused or stale drop reloads the page with a toast. A drop into review
// or done with criteria open says so in a toast (moveCriteriaWarning).
func TicketMove(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hx := r.Header.Get("HX-Request") == "true"
		fail := func(msg, to string) {
			if hx {
				refreshWith(w, msg)
				return
			}
			redirectWithFlash(w, r, flash.Error, msg, to)
		}
		k, ok := core.ParseTicketKey(chi.URLParam(r, "ticket"))
		if !ok {
			fail("That isn't a ticket key.", "/")
			return
		}
		t, p, err := d.Core.ResolveTicket(r.Context(), d.R, k)
		if errors.Is(err, core.ErrNotFound) {
			fail("No ticket "+k.String()+".", "/")
			return
		}
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		neighbour := func(field string) string {
			nk, ok := core.ParseTicketKey(r.PostFormValue(field))
			if !ok {
				return ""
			}
			n, _, err := d.Core.ResolveTicket(r.Context(), d.R, nk)
			if err != nil {
				return ""
			}
			return n.ID
		}
		moved, err := d.Core.MoveTicket(r.Context(), d.Actor.ID, t.ID, r.PostFormValue("status"), neighbour("before"), neighbour("after"))
		var inv *core.Invalid
		switch {
		case errors.As(err, &inv):
			fail(inv.Error(), projectPath(p, "/board"))
			return
		case errors.Is(err, core.ErrNotFound):
			fail("That ticket no longer exists.", projectPath(p, "/board"))
			return
		case err != nil:
			serverError(w, r, d, err)
			return
		}
		// A move into review or done with criteria open goes through and
		// says so (VAQ-331).
		warn, err := moveCriteriaWarning(r.Context(), d, moved)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		if !hx {
			if warn != "" {
				redirectWithFlash(w, r, flash.Success, warn, projectPath(p, "/board"))
				return
			}
			http.Redirect(w, r, projectPath(p, "/board"), http.StatusSeeOther)
			return
		}
		if warn != "" {
			w.Header().Set("HX-Trigger", toastTrigger(warn, false))
		}
		q, _ := url.ParseQuery(r.PostFormValue("filter"))
		boardFragment(w, r, d, p, board.ParseFilter(q).ForBoard())
	}
}

// projectOf is a project row's project.
func projectOf(r gen.ListProjectsRow) gen.Project {
	return gen.Project{
		ID: r.ID, Key: r.Key, Name: r.Name, Description: r.Description, NextNumber: r.NextNumber,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ArchivedAt: r.ArchivedAt, Workflow: r.Workflow,
		TierMap: r.TierMap, IconKind: r.IconKind, IconGlyph: r.IconGlyph, RepoPath: r.RepoPath,
		MainBranch: r.MainBranch, Remote: r.Remote, FetchMinutes: r.FetchMinutes,
	}
}
