package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// Saved views (VAQ-178, rulings AB-R8, AB-R9): a list's canonical query
// under a name, the owner's alone. /views/{id} renders the list its stored
// query names; a query in the address (even a bare "?") overrides it, and
// while the two differ the page offers Save changes and Reset. Views are
// web only (AB-R10): no API route, no CLI command, no MCP tool.

// viewAttempt is a refused Save view (Save) or Rename, drawn again on the
// page it came from with the menu open, the typed name and core's message.
type viewAttempt struct {
	Save        bool
	Name, Error string
}

type viewAttemptKey struct{}

func attemptOf(r *http.Request) (viewAttempt, bool) {
	a, ok := r.Context().Value(viewAttemptKey{}).(viewAttempt)
	return a, ok
}

// listStatus is a list page's status: 422 when it shows a refused name.
func listStatus(r *http.Request) int {
	if _, ok := attemptOf(r); ok {
		return http.StatusUnprocessableEntity
	}
	return http.StatusOK
}

// saveViewForm is a list's Save view menu, posting q from the page at
// from (its address with the canonical filter, so the page's markup
// doesn't depend on how its address was spelled).
func saveViewForm(r *http.Request, q url.Values, from string) templates.SaveView {
	s := templates.SaveView{Show: true, Query: q.Encode(), From: from}
	if a, ok := attemptOf(r); ok && a.Save {
		s.Name, s.Error = a.Name, a.Error
	}
	return s
}

// canonicalView is a posted query in the list's canonical form
// (board.Filter.Query), or the text as sent when it doesn't parse, for
// core to refuse.
func canonicalView(raw string) string {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	return board.ParseFilter(q).Query().Encode()
}

// localFrom is the form's from: a path on this site, else /list.
func localFrom(r *http.Request) string {
	if b := r.PostFormValue("from"); isLocalPath(b) {
		return b
	}
	return "/list"
}

// sortViews orders views by name with case folded, then id.
func sortViews(vs []gen.View) {
	slices.SortStableFunc(vs, func(a, b gen.View) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// ViewCreate is Save view: POST /views with name, query (the list's) and
// from (the list's address). It stores the query in canonical form and
// opens the view; a refused name draws the list again, its menu open.
func ViewCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		from := localFrom(r)
		name := r.PostFormValue("name")
		v, err := d.Core.CreateView(r.Context(), d.Actor.ID, core.ViewInput{Name: name, Query: canonicalView(r.PostFormValue("query"))})
		var inv *core.Invalid
		switch {
		case errors.As(err, &inv) && inv.Fields["name"] != "":
			templates.LoadEventSeq(r.Context())
			redrawList(w, r, d, from, viewAttempt{Save: true, Name: name, Error: inv.Fields["name"]})
			return
		case errors.As(err, &inv):
			redirectWithFlash(w, r, flash.Error, inv.Error(), from)
			return
		case err != nil:
			serverError(w, r, d, err)
			return
		}
		redirectWithFlash(w, r, flash.Success, "View "+v.Name+" saved.", "/views/"+v.ID)
	}
}

// redrawList renders the list at from (a project's list, /list or a view)
// as a GET would, with a refused name on its menu: the page the form was
// on. Any other address goes back to /list with the message as a toast.
func redrawList(w http.ResponseWriter, r *http.Request, d Deps, from string, a viewAttempt) {
	u, err := url.Parse(from)
	if err != nil {
		redirectWithFlash(w, r, flash.Error, a.Error, "/list")
		return
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	rctx := chi.NewRouteContext()
	var h http.HandlerFunc
	switch {
	case u.Path == "/list":
		h = AllListView(d)
	case len(parts) == 3 && parts[0] == "p" && parts[2] == "list":
		rctx.URLParams.Add("key", parts[1])
		h = ProjectListView(d)
	case len(parts) == 2 && parts[0] == "views":
		rctx.URLParams.Add("id", parts[1])
		h = ViewShow(d)
	default:
		redirectWithFlash(w, r, flash.Error, a.Error, "/list")
		return
	}
	ctx := context.WithValue(r.Context(), viewAttemptKey{}, a)
	ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	templates.SetPlace(ctx, placeOf(u.Path))
	get := r.Clone(ctx)
	get.Method = http.MethodGet
	get.URL = &url.URL{Path: u.Path, RawQuery: u.RawQuery, ForceQuery: u.ForceQuery}
	get.RequestURI = get.URL.RequestURI()
	get.Body, get.Form, get.PostForm = http.NoBody, nil, nil
	h(w, get)
}

// viewFromURL reads the owner's view named by the path; anyone else's, or
// one that is gone, goes to goneTo with "That no longer exists." A live
// refresh of a gone view answers 204 with the toast in place: reloading
// the page (HX-Refresh) or queueing the toast for the next one would race
// a delete's own redirect, whose event is what sent the refresh.
func viewFromURL(w http.ResponseWriter, r *http.Request, d Deps, goneTo string) (gen.View, bool) {
	v, err := d.R.GetView(r.Context(), gen.GetViewParams{ID: chi.URLParam(r, "id"), ActorID: d.Actor.ID})
	if errors.Is(err, sql.ErrNoRows) {
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Trigger", toastTrigger("That no longer exists.", true))
			w.WriteHeader(http.StatusNoContent)
			return v, false
		}
		redirectWithFlash(w, r, flash.Error, "That no longer exists.", goneTo)
		return v, false
	}
	if err != nil {
		serverError(w, r, d, err)
		return v, false
	}
	return v, true
}

// ViewShow is GET /views/{id}: the list the view's query names (or the
// address's, when it has one), one project's list when it covers one,
// else a list across them. A view whose named projects are all gone says
// so; it never widens to every project (AB-R8).
func ViewShow(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := viewFromURL(w, r, d, "/")
		if !ok {
			return
		}
		stored, _ := url.ParseQuery(v.Query)
		src := stored
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			src = r.URL.Query()
		}
		f := board.ParseFilter(src)
		head := &templates.ViewHead{ID: v.ID, Name: v.Name, Query: f.Query().Encode()}
		head.Changed = head.Query != board.ParseFilter(stored).Query().Encode()
		if a, ok := attemptOf(r); ok && !a.Save {
			head.Rename, head.RenameError = a.Name, a.Error
		}
		all, err := d.R.ListProjects(r.Context())
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		var covered []gen.Project
		for _, p := range all {
			if slices.Contains(f.Projects, p.ID) || (len(f.Projects) == 0 && !p.ArchivedAt.Valid) {
				covered = append(covered, projectOf(p))
			}
		}
		templates.SetPlace(r.Context(), templates.Place{ViewID: v.ID})
		switch {
		case len(f.Projects) > 0 && len(covered) == 0:
			head.Gone = true
			render(w, r, d, listStatus(r), templates.ListPage(templates.ListView{Filter: f, View: head}))
		case len(covered) == 1:
			oneProjectList(w, r, d, covered[0], head.Path(), f, head)
		default:
			spanningList(w, r, d, head.Path(), f.ForSpanning(), covered, head)
		}
	}
}

// ViewUpdate is POST /views/{id}: name renames it (a refusal draws the page
// again with the menu open), query saves the address's filters (Save
// changes). Either goes back to the view with a toast; a post with neither
// goes back and changes nothing.
func ViewUpdate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := viewFromURL(w, r, d, "/")
		if !ok {
			return
		}
		var p core.ViewPatch
		query := r.PostFormValue("query") // parses the form
		_, renaming := r.PostForm["name"]
		_, saving := r.PostForm["query"]
		switch {
		case renaming:
			p.Name = new(r.PostFormValue("name"))
		case saving:
			p.Query = new(canonicalView(query))
		default: // nothing to change; an empty query would widen it (AB-R8)
			http.Redirect(w, r, "/views/"+v.ID, http.StatusSeeOther)
			return
		}
		got, err := d.Core.UpdateView(r.Context(), d.Actor.ID, v.ID, p)
		var inv *core.Invalid
		switch {
		case errors.As(err, &inv) && inv.Fields["name"] != "":
			templates.LoadEventSeq(r.Context())
			redrawList(w, r, d, "/views/"+v.ID, viewAttempt{Name: *p.Name, Error: inv.Fields["name"]})
			return
		case errors.As(err, &inv):
			redirectWithFlash(w, r, flash.Error, inv.Error(), "/views/"+v.ID)
			return
		case errors.Is(err, core.ErrNotFound):
			redirectWithFlash(w, r, flash.Error, "That no longer exists.", "/")
			return
		case err != nil:
			serverError(w, r, d, err)
			return
		}
		msg := "View " + got.Name + " saved."
		if renaming {
			msg = "View " + got.Name + " renamed."
		}
		redirectWithFlash(w, r, flash.Success, msg, "/views/"+v.ID)
	}
}

// ViewDelete is POST /views/{id}/delete, behind the confirm dialog: the
// view goes, its tickets stay, and the page goes to Tickets; a view
// already gone lands there too, with "That no longer exists.".
func ViewDelete(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := viewFromURL(w, r, d, "/list")
		if !ok {
			return
		}
		err := d.Core.DeleteView(r.Context(), d.Actor.ID, v.ID)
		switch {
		case errors.Is(err, core.ErrNotFound):
			redirectWithFlash(w, r, flash.Error, "That no longer exists.", "/list")
			return
		case err != nil:
			serverError(w, r, d, err)
			return
		}
		redirectWithFlash(w, r, flash.Success, "View "+v.Name+" deleted.", "/list")
	}
}
