package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// projectFromURL loads the {key} project. A GET with a non-canonical key
// (lowercase) is redirected 301 to the canonical path, query kept; an unknown key goes
// home with a toast. ok is false when the response is already written.
func projectFromURL(w http.ResponseWriter, r *http.Request, d Deps) (p gen.Project, ok bool) {
	key := chi.URLParam(r, "key")
	upper := strings.ToUpper(key)
	if key != upper && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		to := strings.Replace(r.URL.Path, "/p/"+key, "/p/"+upper, 1)
		if r.URL.RawQuery != "" {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, http.StatusMovedPermanently)
		return p, false
	}
	p, err := d.R.GetProjectByKey(r.Context(), upper)
	if errors.Is(err, sql.ErrNoRows) {
		// A live refresh of a page whose project was deleted or re-keyed
		// reloads the whole page rather than swapping a redirect into it.
		if r.Header.Get("HX-Request") == "true" {
			refreshWith(w, "No project "+upper+".")
			return p, false
		}
		redirectWithFlash(w, r, flash.Error, "No project "+upper+".", "/")
		return p, false
	}
	if err != nil {
		serverError(w, r, d, err)
		return p, false
	}
	return p, true
}

func projectPath(p gen.Project, rest string) string { return "/p/" + p.Key + rest }

// projectsViewCookie remembers the projects page's view, cards or list.
const projectsViewCookie = "vq_projects_view"

// projectsView is the projects page's view: ?view=cards or ?view=list
// chooses it and sets the cookie that remembers it; else the cookie's;
// else cards. An unknown ?view= changes nothing.
func projectsView(w http.ResponseWriter, r *http.Request) string {
	if v := r.URL.Query().Get("view"); v == templates.ViewCards || v == templates.ViewList {
		http.SetCookie(w, &http.Cookie{
			Name: projectsViewCookie, Value: v,
			Path: "/", MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
		return v
	}
	if c, err := r.Cookie(projectsViewCookie); err == nil && c.Value == templates.ViewList {
		return templates.ViewList
	}
	return templates.ViewCards
}

// ProjectList is the front page: every project as a card or a row with
// its stats.
func ProjectList(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		projectsPage(w, r, d, http.StatusOK, templates.QuickEdit{})
	}
}

// projectsPage renders the projects page with status; edit, when it names
// a project, is its refused quick settings form, shown open.
func projectsPage(w http.ResponseWriter, r *http.Request, d Deps, status int, edit templates.QuickEdit) {
	templates.LoadEventSeq(r.Context()) // before the page data is read
	ctx := r.Context()
	rows, err := d.R.ListProjects(ctx)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	stats, err := board.LoadProjectStats(ctx, d.R, d.files())
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	now := d.Now()
	v := templates.ProjectsView{View: projectsView(w, r), Edit: edit}
	for _, p := range rows {
		if p.ArchivedAt.Valid {
			v.Archived = append(v.Archived, p)
			continue
		}
		c := templates.ProjectCard{Row: p, Stats: stats[p.ID]}
		if at := c.Stats.LastChange; !at.IsZero() {
			c.LastChange = timefmt.Ago(at, now, nil)
		}
		v.Projects = append(v.Projects, c)
	}
	render(w, r, d, status, templates.ProjectListPage(v))
}

// returnPath is where a settings form goes back to: the projects page when
// it was posted from there (?return=/, the only other address honoured),
// else the project's settings section.
func returnPath(r *http.Request, p gen.Project, section string) string {
	if r.URL.Query().Get("return") == "/" {
		return "/"
	}
	return templates.SectionHref(p.Key, section)
}

// ProjectNew is the new-project form.
func ProjectNew(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		render(w, r, d, http.StatusOK, templates.ProjectNewPage(templates.ProjectForm{}))
	}
}

// ProjectCreate makes a project. The key is uppercased for the person.
func ProjectCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f := templates.ProjectForm{
			Key:         strings.ToUpper(strings.TrimSpace(r.PostFormValue("key"))),
			Name:        r.PostFormValue("name"),
			Description: r.PostFormValue("description"),
		}
		p, err := d.Core.CreateProject(r.Context(), d.Actor.ID, core.ProjectInput{Key: f.Key, Name: f.Name, Description: f.Description})
		if err != nil {
			invalidOrError(w, r, d, err, func(fields map[string]string) {
				f.Errors = fields
				render(w, r, d, http.StatusUnprocessableEntity, templates.ProjectNewPage(f))
			})
			return
		}
		redirectWithFlash(w, r, flash.Success, "Project created.", projectPath(p, ""))
	}
}

// settingsPage renders the settings page with form f and status; set, if
// given, fills in a refused smaller form.
func settingsPage(w http.ResponseWriter, r *http.Request, d Deps, p gen.Project, section string, f templates.ProjectForm, status int, set ...func(*templates.SettingsView)) {
	templates.LoadEventSeq(r.Context()) // before the page data is read
	ctx := r.Context()
	statuses, err := d.R.ListStatuses(ctx, p.ID)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	milestones, err := d.R.ListMilestones(ctx, p.ID)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	tags, err := d.R.ListProjectTags(ctx, p.ID)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	v := templates.SettingsView{Section: section, Project: p, Form: f, Milestones: milestones}
	for _, t := range tags {
		v.Tags = append(v.Tags, templates.TagRow{ID: t.ID, Name: t.Name, Tickets: t.Tickets})
	}
	for i, s := range statuses {
		v.Statuses = append(v.Statuses, templates.StatusRow{Status: s, First: i == 0, Last: i == len(statuses)-1})
	}
	v.TierRows = tierRowsOf(core.EffectiveTierMap(p.TierMap))
	if _, err := d.R.GetProjectIconEtag(ctx, p.ID); err == nil {
		v.HasIconImage = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		serverError(w, r, d, err)
		return
	}
	if p.Workflow == 1 {
		v.TriageMissing = missingTriage(statuses)
	}
	v.Repo = repoView(ctx, d, p)
	links, err := board.LoadProjectLinks(ctx, d.R)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	v.Links = links[p.ID]
	projects, err := d.R.ListProjects(ctx)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	for _, o := range projects {
		if o.ID != p.ID {
			v.LinkTargets = append(v.LinkTargets, templates.Option{Value: o.Key, Label: o.Key + " · " + o.Name})
		}
	}
	for _, fn := range set {
		fn(&v)
	}
	render(w, r, d, status, templates.ProjectSettingsPage(v))
}

// repoView is what the settings page's repository section shows: whether
// git is missing, and the remotes and the remote's URL of the repo as set.
func repoView(ctx context.Context, d Deps, p gen.Project) templates.RepoView {
	v := templates.RepoView{GitMissing: gitMissing(d) != ""}
	if v.GitMissing {
		v.GitProblem = strings.TrimSuffix(gitMissing(d), ".") + ", so repository features are off."
	}
	if v.GitMissing || p.RepoPath == "" {
		return v
	}
	repo, err := d.Git.Open(ctx, p.RepoPath, p.MainBranch, p.Remote)
	if err != nil {
		return v
	}
	v.Remotes, _ = repo.Remotes(ctx)
	v.RemoteURL, _ = repo.RemoteURL(ctx)
	v.CanFetch = repo.Remote != ""
	if at, ok := repo.LastFetch(); ok {
		v.LastFetch = timefmt.Ago(at, d.Now(), nil)
	}
	if f, ok := repo.LastFetchError(); ok {
		v.FetchError, v.FetchErrorAt = f.Line, timefmt.Ago(f.At, d.Now(), nil)
	}
	return v
}

// ProjectFetch is Fetch now on the settings page: anyone may ask for it.
// A failed fetch is a toast with git's first line; the page keeps saying
// why until a fetch succeeds.
func ProjectFetch(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		to := templates.SectionHref(p.Key, "repository")
		out, f, err := fetchRepo(r.Context(), d, p)
		switch {
		case err != nil:
			return // the client has gone
		case f != nil:
			redirectWithFlash(w, r, flash.Error, f.Message, to)
		case out.Error != "":
			redirectWithFlash(w, r, flash.Error, "Fetch failed: "+out.Error, to)
		default:
			redirectWithFlash(w, r, flash.Success, "Fetched.", to)
		}
	}
}

// ProjectRepo saves the repository settings. Only the owner changes the
// path, main branch and remote; core checks them against git.
func ProjectRepo(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		vals := formValues(r, "repo_path", "main_branch", "remote", "fetch_minutes")
		sf := templates.SubForm{Values: vals}
		settingsForm(w, r, d, p, "repository", "Repository saved.", sf, func(v *templates.SettingsView, sf templates.SubForm) { v.Repo.Form = sf }, func() error {
			minutes, err := strconv.ParseInt(strings.TrimSpace(vals["fetch_minutes"]), 10, 64)
			if err != nil {
				return &core.Invalid{Fields: map[string]string{"fetch_minutes": "Fetch every 5 to 1440 minutes, or 0 for never."}}
			}
			path, main, remote := vals["repo_path"], vals["main_branch"], vals["remote"]
			_, err = d.Core.UpdateProject(r.Context(), d.Actor.ID, p.ID, core.ProjectPatch{RepoPath: &path, MainBranch: &main, Remote: &remote, FetchMinutes: &minutes})
			return err
		})
	}
}

// ProjectSettings is a project's settings: General at /settings, the other
// sections at /settings/{section} (AA-R12). An unknown section is the 404
// page; "general" has the one address, /settings.
func ProjectSettings(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		section := chi.URLParam(r, "section")
		if section == "" {
			section = "general"
		}
		if templates.SectionLabel(section) == "" {
			NotFound(d)(w, r)
			return
		}
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		if chi.URLParam(r, "section") == "general" {
			http.Redirect(w, r, templates.SectionHref(p.Key, "general"), http.StatusMovedPermanently)
			return
		}
		settingsPage(w, r, d, p, section, templates.ProjectForm{Key: p.Key, Name: p.Name, Description: p.Description}, http.StatusOK)
	}
}

// ProjectUpdate saves the project's name and description.
func ProjectUpdate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		f := templates.ProjectForm{Key: p.Key, Name: r.PostFormValue("name"), Description: r.PostFormValue("description")}
		to := returnPath(r, p, "general")
		if _, err := d.Core.UpdateProject(r.Context(), d.Actor.ID, p.ID, core.ProjectPatch{Name: &f.Name, Description: &f.Description}); err != nil {
			invalidOrError(w, r, d, err, func(fields map[string]string) {
				f.Errors = fields
				if to == "/" {
					projectsPage(w, r, d, http.StatusUnprocessableEntity, templates.QuickEdit{Key: p.Key, Name: f.Name, Description: f.Description, Errors: fields})
					return
				}
				settingsPage(w, r, d, p, "general", f, http.StatusUnprocessableEntity)
			})
			return
		}
		redirectWithFlash(w, r, flash.Success, "Project saved.", to)
	}
}

// triageStatuses are the backlog statuses the agent workflow parks
// tickets in, in order.
var triageStatuses = []string{"Needs decision", "Needs design"}

// missingTriage is the triage statuses the project lacks. A status of the
// same name in any category counts as present, since names are unique.
func missingTriage(ss []gen.Status) []string {
	var out []string
	for _, name := range triageStatuses {
		if !slices.ContainsFunc(ss, func(s gen.Status) bool { return strings.EqualFold(s.Name, name) }) {
			out = append(out, name)
		}
	}
	return out
}

// ProjectWorkflow saves the workflow switch and the tier map. A refused map
// re-renders settings with its message and what was typed.
func ProjectWorkflow(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		on := r.PostFormValue("workflow") == "on"
		rows := tierRowsPosted(r)
		// "tier_map" has no input of its own; it names the field core's
		// refusals come back under, which namesOnly lets through.
		sf := templates.SubForm{Values: map[string]string{"workflow": r.PostFormValue("workflow"), "tier_map": ""}}
		set := func(v *templates.SettingsView, sf templates.SubForm) { v.Workflow, v.TierRows = sf, rows }
		var tierMap string
		if r.PostFormValue("tier_map_default") == "" {
			var errs map[string]string
			if tierMap, errs = tierMapOf(rows); errs != nil {
				sf.Errors = errs
				settingsPage(w, r, d, p, "workflow", templates.ProjectForm{Key: p.Key, Name: p.Name, Description: p.Description}, http.StatusUnprocessableEntity,
					func(v *templates.SettingsView) { set(v, sf) })
				return
			}
		}
		settingsForm(w, r, d, p, "workflow", "Workflow saved.", sf, set, func() error {
			_, err := d.Core.UpdateProject(r.Context(), d.Actor.ID, p.ID, core.ProjectPatch{Workflow: &on, TierMap: &tierMap})
			return err
		})
	}
}

// TriageStatuses adds the missing triage statuses at the end of the
// backlog category, one status (and one event) each.
func TriageStatuses(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		if p.Workflow != 1 {
			// The offer shows only with the workflow on; a stale page changes nothing.
			http.Redirect(w, r, templates.SectionHref(p.Key, "workflow"), http.StatusSeeOther)
			return
		}
		settingsAction(w, r, d, p, "workflow", "Triage statuses added.", func() error {
			ss, err := d.R.ListStatuses(r.Context(), p.ID)
			if err != nil {
				return err
			}
			for _, name := range missingTriage(ss) {
				if _, err := d.Core.CreateStatusAt(r.Context(), d.Actor.ID, p.ID, name, "backlog", core.StatusPlace{}); err != nil {
					return err
				}
			}
			return nil
		})
	}
}

// settingsAction runs one settings-page change and returns to the settings
// page (or the projects page, for quick settings: returnPath) with a
// toast: okMsg on success, the refusal's message otherwise.
func settingsAction(w http.ResponseWriter, r *http.Request, d Deps, p gen.Project, section, okMsg string, fn func() error) {
	to := returnPath(r, p, section)
	err := fn()
	var inv *core.Invalid
	switch {
	case err == nil:
		redirectWithFlash(w, r, flash.Success, okMsg, to)
	case errors.As(err, &inv):
		redirectWithFlash(w, r, flash.Error, inv.Error(), to)
	case errors.Is(err, core.ErrNotFound):
		redirectWithFlash(w, r, flash.Error, "That no longer exists.", to)
	default:
		serverError(w, r, d, err)
	}
}

// settingsForm runs a settings-page form with typed fields. A refusal that
// names only those fields re-renders the page with 422, the messages and
// what was typed (sf, put in place by set); anything else is settingsAction's.
func settingsForm(w http.ResponseWriter, r *http.Request, d Deps, p gen.Project, section, okMsg string, sf templates.SubForm, set func(*templates.SettingsView, templates.SubForm), fn func() error) {
	err := fn()
	var inv *core.Invalid
	if errors.As(err, &inv) && namesOnly(inv.Fields, sf.Values) {
		sf.Errors = inv.Fields
		settingsPage(w, r, d, p, section, templates.ProjectForm{Key: p.Key, Name: p.Name, Description: p.Description}, http.StatusUnprocessableEntity,
			func(v *templates.SettingsView) { set(v, sf) })
		return
	}
	settingsAction(w, r, d, p, section, okMsg, func() error { return err })
}

// namesOnly reports whether every field in errs is one of the form's.
func namesOnly(errs, values map[string]string) bool {
	for k := range errs {
		if _, ok := values[k]; !ok {
			return false
		}
	}
	return true
}

// formValues is the named fields of the posted form, as typed.
func formValues(r *http.Request, names ...string) map[string]string {
	v := make(map[string]string, len(names))
	for _, n := range names {
		v[n] = r.PostFormValue(n)
	}
	return v
}

// ProjectKeyChange gives the project a new key and goes to its general
// settings under that key; a refusal shows under the key box.
func ProjectKeyChange(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		sf := templates.SubForm{Values: formValues(r, "key")}
		np, err := d.Core.ChangeProjectKey(r.Context(), d.Actor.ID, p.ID, sf.Values["key"])
		if err == nil {
			redirectWithFlash(w, r, flash.Success, "Key changed to "+np.Key+".", templates.SectionHref(np.Key, "general"))
			return
		}
		settingsForm(w, r, d, p, "general", "", sf, func(v *templates.SettingsView, f templates.SubForm) { v.NewKey = f }, func() error { return err })
	}
}

// snapshot saves a backup before a delete. Backups are named by the second,
// so a second delete in the same second takes the next free name.
func snapshot(r *http.Request, d Deps) error {
	_, err := appdb.SnapshotNext(r.Context(), d.RDB, d.BackupDir, appdb.KindPreDelete, d.Now())
	return err
}

// backupFailMessage tells the person why a delete didn't happen.
func backupFailMessage(err error, dir string) string {
	if errors.Is(err, appdb.ErrLowSpace) {
		return "Not enough free disk space to save a backup, so nothing was deleted."
	}
	return "Couldn't save a backup in " + dir + ", so nothing was deleted."
}

// ProjectDelete deletes the project and everything in it, once the person
// has typed its key. A snapshot of the database is saved first; if that
// fails, nothing is deleted.
func ProjectDelete(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		settings := templates.SectionHref(p.Key, "archive")
		confirm := r.PostFormValue("confirm")
		if !strings.EqualFold(strings.TrimSpace(confirm), p.Key) {
			redirectWithFlash(w, r, flash.Error, "Type "+p.Key+" to confirm.", settings)
			return
		}
		if err := snapshot(r, d); err != nil {
			d.Logger.ErrorContext(r.Context(), "snapshot before delete", "err", err)
			redirectWithFlash(w, r, flash.Error, backupFailMessage(err, d.BackupDir), settings)
			return
		}
		if _, err := appdb.PruneBackups(d.BackupDir, appdb.BackupKeep); err != nil {
			d.Logger.WarnContext(r.Context(), "prune backups", "err", err)
		}
		if err := d.Core.DeleteProject(r.Context(), d.Actor.ID, p.ID, confirm); err != nil {
			settingsAction(w, r, d, p, "archive", "", func() error { return err })
			return
		}
		redirectWithFlash(w, r, flash.Success, "Project "+p.Key+" deleted. A backup was saved first.", "/")
	}
}

// ProjectArchive and ProjectRestore set the project's archived state.
func ProjectArchive(d Deps) http.HandlerFunc { return projectArchived(d, true, "Project archived.") }
func ProjectRestore(d Deps) http.HandlerFunc { return projectArchived(d, false, "Project restored.") }

func projectArchived(d Deps, archived bool, msg string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		settingsAction(w, r, d, p, "archive", msg, func() error {
			return d.Core.SetProjectArchived(r.Context(), d.Actor.ID, p.ID, archived)
		})
	}
}

// ownedStatus is the {id} status when it belongs to p, else ErrNotFound.
func ownedStatus(r *http.Request, d Deps, p gen.Project) (gen.Status, error) {
	s, err := d.R.GetStatus(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, sql.ErrNoRows) || err == nil && s.ProjectID != p.ID {
		return s, core.ErrNotFound
	}
	return s, err
}

// statusAction is a settings action on the {id} status of the {key} project.
func statusAction(d Deps, okMsg string, fn func(r *http.Request, s gen.Status) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		settingsAction(w, r, d, p, "statuses", okMsg, func() error {
			s, err := ownedStatus(r, d, p)
			if err != nil {
				return err
			}
			return fn(r, s)
		})
	}
}

// StatusCreate adds a status.
func StatusCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		sf := templates.SubForm{Values: formValues(r, "name", "category")}
		settingsForm(w, r, d, p, "statuses", "Status added.", sf, func(v *templates.SettingsView, f templates.SubForm) { v.NewStatus = f }, func() error {
			_, err := d.Core.CreateStatus(r.Context(), d.Actor.ID, p.ID, sf.Values["name"], sf.Values["category"])
			return err
		})
	}
}

// StatusRename, StatusUp, StatusDown and StatusDelete change one status.
func StatusRename(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		sf := templates.SubForm{ID: chi.URLParam(r, "id"), Values: formValues(r, "name")}
		settingsForm(w, r, d, p, "statuses", "Status renamed.", sf, func(v *templates.SettingsView, f templates.SubForm) { v.EditStatus = f }, func() error {
			s, err := ownedStatus(r, d, p)
			if err != nil {
				return err
			}
			return d.Core.RenameStatus(r.Context(), d.Actor.ID, s.ID, sf.Values["name"])
		})
	}
}

func StatusUp(d Deps) http.HandlerFunc {
	return statusAction(d, "Status moved.", func(r *http.Request, s gen.Status) error {
		return d.Core.MoveStatus(r.Context(), d.Actor.ID, s.ID, -1)
	})
}

func StatusDown(d Deps) http.HandlerFunc {
	return statusAction(d, "Status moved.", func(r *http.Request, s gen.Status) error {
		return d.Core.MoveStatus(r.Context(), d.Actor.ID, s.ID, +1)
	})
}

func StatusDelete(d Deps) http.HandlerFunc {
	return statusAction(d, "Status deleted.", func(r *http.Request, s gen.Status) error {
		return d.Core.DeleteStatus(r.Context(), d.Actor.ID, s.ID)
	})
}

// milestoneAction is a settings action on the {id} milestone of the {key} project.
func milestoneAction(d Deps, okMsg string, fn func(r *http.Request, m gen.Milestone) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		settingsAction(w, r, d, p, "milestones", okMsg, func() error {
			m, err := ownedMilestone(r, d, p)
			if err != nil {
				return err
			}
			return fn(r, m)
		})
	}
}

// ownedMilestone is the {id} milestone when it belongs to p, else ErrNotFound.
func ownedMilestone(r *http.Request, d Deps, p gen.Project) (gen.Milestone, error) {
	m, err := d.R.GetMilestone(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, sql.ErrNoRows) || err == nil && m.ProjectID != p.ID {
		return m, core.ErrNotFound
	}
	return m, err
}

func milestoneInput(r *http.Request) core.MilestoneInput {
	return core.MilestoneInput{Name: r.PostFormValue("name"), Description: r.PostFormValue("description"), DueOn: r.PostFormValue("due_on")}
}

// MilestoneCreate adds a milestone.
func MilestoneCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		sf := templates.SubForm{Values: formValues(r, "name", "due_on")}
		settingsForm(w, r, d, p, "milestones", "Milestone added.", sf, func(v *templates.SettingsView, f templates.SubForm) { v.NewMilestone = f }, func() error {
			_, err := d.Core.CreateMilestone(r.Context(), d.Actor.ID, p.ID, milestoneInput(r))
			return err
		})
	}
}

// MilestoneUpdate, MilestoneClose and MilestoneReopen change one milestone.
func MilestoneUpdate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		sf := templates.SubForm{ID: chi.URLParam(r, "id"), Values: formValues(r, "name", "due_on", "description")}
		settingsForm(w, r, d, p, "milestones", "Milestone saved.", sf, func(v *templates.SettingsView, f templates.SubForm) { v.EditMilestone = f }, func() error {
			m, err := ownedMilestone(r, d, p)
			if err != nil {
				return err
			}
			in := milestoneInput(r)
			if _, sent := r.PostForm["description"]; !sent {
				in.Description = m.Description // a form from before the field keeps it
			}
			return d.Core.UpdateMilestone(r.Context(), d.Actor.ID, m.ID, in)
		})
	}
}

func MilestoneClose(d Deps) http.HandlerFunc {
	return milestoneAction(d, "Milestone closed.", func(r *http.Request, m gen.Milestone) error {
		return d.Core.SetMilestoneClosed(r.Context(), d.Actor.ID, m.ID, true)
	})
}

func MilestoneReopen(d Deps) http.HandlerFunc {
	return milestoneAction(d, "Milestone reopened.", func(r *http.Request, m gen.Milestone) error {
		return d.Core.SetMilestoneClosed(r.Context(), d.Actor.ID, m.ID, false)
	})
}

// mergeTarget is the project's other tag that name would merge tag id
// into (matched by core.SameTag), if any.
func mergeTarget(r *http.Request, d Deps, p gen.Project, id, name string) (gen.ListProjectTagsRow, bool, error) {
	rows, err := d.R.ListProjectTags(r.Context(), p.ID)
	if err != nil {
		return gen.ListProjectTagsRow{}, false, err
	}
	name = strings.TrimSpace(name)
	for _, t := range rows {
		if t.ID != id && core.SameTag(t.Name, name) {
			return t, true, nil
		}
	}
	return gen.ListProjectTagsRow{}, false, nil
}

// TagRename renames one of the project's tags. A name another of its tags
// has merges the two, but only when the form says merge=1: otherwise the
// page comes back with the question and a merge button (behind the confirm
// dialog).
func TagRename(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		id := chi.URLParam(r, "id")
		sf := templates.SubForm{ID: id, Values: formValues(r, "name")}
		into, merging, err := mergeTarget(r, d, p, id, sf.Values["name"])
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		if merging && r.PostFormValue("merge") != "1" {
			sf.Errors = map[string]string{"name": p.Key + " already has the tag " + into.Name + ". Merge the two, or choose another name."}
			settingsPage(w, r, d, p, "tags", templates.ProjectForm{Key: p.Key, Name: p.Name, Description: p.Description}, http.StatusUnprocessableEntity,
				func(v *templates.SettingsView) { v.EditTag, v.MergeInto = sf, into.Name })
			return
		}
		msg := "Tag renamed."
		if merging {
			msg = "Tags merged."
		}
		mergeInto := ""
		settingsForm(w, r, d, p, "tags", msg, sf, func(v *templates.SettingsView, f templates.SubForm) { v.EditTag, v.MergeInto = f, mergeInto }, func() error {
			err := d.Core.RenameTag(r.Context(), d.Actor.ID, p.ID, id, sf.Values["name"], r.PostFormValue("merge") == "1")
			// A tag that took the name since the check above: core refused
			// the merge, and the form offers it.
			if mr, ok := errors.AsType[*core.MergeRefused](err); ok {
				mergeInto = mr.Into
				return &core.Invalid{Fields: map[string]string{"name": mr.Error()}}
			}
			return err
		})
	}
}

// TagDelete takes one of the project's tags off all its tickets.
func TagDelete(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		settingsAction(w, r, d, p, "tags", "Tag deleted.", func() error {
			return d.Core.DeleteTag(r.Context(), d.Actor.ID, p.ID, chi.URLParam(r, "id"))
		})
	}
}

// ProjectLinkCreate links the project to another (VAQ-119); a refusal
// re-renders settings with the form as chosen.
func ProjectLinkCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		sf := templates.SubForm{Values: formValues(r, "kind", "project")}
		settingsForm(w, r, d, p, "links", "Link added.", sf, func(v *templates.SettingsView, f templates.SubForm) { v.NewLink = f }, func() error {
			_, err := d.Core.AddProjectLink(r.Context(), d.Actor.ID, p.ID, r.PostFormValue("kind"), r.PostFormValue("project"))
			return err
		})
	}
}

// ProjectLinkDelete removes the {id} link, which must be the project's
// (either end).
func ProjectLinkDelete(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		settingsAction(w, r, d, p, "links", "Link removed.", func() error {
			return d.Core.RemoveProjectLink(r.Context(), d.Actor.ID, p.ID, chi.URLParam(r, "id"))
		})
	}
}
