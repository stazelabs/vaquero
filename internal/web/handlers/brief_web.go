package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// errNoRevision is a ?revision= the brief doesn't have.
var errNoRevision = errors.New("no such brief revision")

// briefView reads p's brief: the current revision, revision shown (0 for
// the current one; errNoRevision when it has no such revision), and the
// revision list. Each text reads as a plan does, with its changes from the
// revision before.
func briefView(r *http.Request, d Deps, p gen.Project, shown int64) (templates.BriefView, error) {
	ctx := r.Context()
	now := d.Now()
	v := templates.BriefView{Project: p}
	cur, err := d.R.GetProjectBrief(ctx, p.ID)
	if errors.Is(err, sql.ErrNoRows) {
		if shown > 0 {
			return v, errNoRevision
		}
		return v, nil
	}
	if err != nil {
		return v, err
	}
	lk := newLinkSet(d, false)
	// revisionView is revision n of the brief, body read when lk finishes.
	revisionView := func(n int64, body, by, at string) (*templates.PlanView, error) {
		when, _ := timefmt.Parse(at)
		pv := &templates.PlanView{Raw: body, Revision: n, By: by, Ago: timefmt.Ago(when, now, nil)}
		lk.md(body, &pv.Body)
		if n > 1 {
			prev, err := d.R.GetBriefRevision(ctx, gen.GetBriefRevisionParams{BriefID: cur.ID, Revision: n - 1})
			if err != nil {
				return nil, err
			}
			pv.Diff = templates.LineDiff(prev.Body, body)
		}
		return pv, nil
	}
	if v.Current, err = revisionView(cur.Revision, cur.Body, cur.UpdatedByName, cur.UpdatedAt); err != nil {
		return v, err
	}
	v.Text = cur.Body
	if shown > 0 && shown != cur.Revision {
		rev, err := d.R.GetBriefRevision(ctx, gen.GetBriefRevisionParams{BriefID: cur.ID, Revision: shown})
		if errors.Is(err, sql.ErrNoRows) {
			return v, errNoRevision
		}
		if err != nil {
			return v, err
		}
		if v.Shown, err = revisionView(rev.Revision, rev.Body, rev.ActorName, rev.At); err != nil {
			return v, err
		}
	}
	revs, err := d.R.ListBriefRevisions(ctx, cur.ID)
	if err != nil {
		return v, err
	}
	for _, rv := range revs {
		when, _ := timefmt.Parse(rv.At)
		row := templates.BriefRevision{Revision: rv.Revision, By: rv.ActorName, Ago: timefmt.Ago(when, now, nil), Href: "/p/" + p.Key + "/brief"}
		if rv.Revision != cur.Revision {
			row.Href += "?revision=" + strconv.FormatInt(rv.Revision, 10)
		}
		if v.Shown != nil {
			row.Current = rv.Revision == v.Shown.Revision
		} else {
			row.Current = rv.Revision == cur.Revision
		}
		v.Revisions = append(v.Revisions, row)
	}
	if _, err := lk.finish(ctx); err != nil {
		return v, err
	}
	return v, nil
}

// BriefPage is GET /p/{key}/brief (VAQ-344): the project's brief, edited
// in place as a ticket's plan is (?edit=1 opens the editor; with no brief
// it is open, under one line saying what a brief is), with its revisions.
// ?revision=N shows an earlier revision.
func BriefPage(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		var shown int64
		if s := r.URL.Query().Get("revision"); s != "" {
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil || n < 1 {
				redirectWithFlash(w, r, flash.Error, "Brief revisions are numbered from 1.", "/p/"+p.Key+"/brief")
				return
			}
			shown = n
		}
		v, err := briefView(r, d, p, shown)
		if errors.Is(err, errNoRevision) {
			redirectWithFlash(w, r, flash.Error, "The brief has no revision "+strconv.FormatInt(shown, 10)+".", "/p/"+p.Key+"/brief")
			return
		}
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		v.Edit = v.Shown == nil && r.URL.Query().Get("edit") != ""
		render(w, r, d, http.StatusOK, templates.BriefPage(v))
	}
}

// BriefSave is POST /p/{key}/brief: the editor's save, as PlanSave is the
// plan's. The form sends body and base, the revision it was opened at (0
// for none). Under htmx the answer is the brief's part; a stale base
// answers the editor again with the typed text, the current revision above
// it and base set to it, so saving again replaces knowingly. Without htmx a
// save is a 303 and a refusal the page.
func BriefSave(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		to := "/p/" + p.Key + "/brief"
		hx := r.Header.Get("HX-Request") == "true"
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, flash.Error, "That form couldn't be read.", to)
			return
		}
		body := r.PostForm.Get("body")
		base, _ := strconv.ParseInt(r.PostForm.Get("base"), 10, 64)
		show := func(status int, adjust func(*templates.BriefView)) {
			templates.LoadEventSeq(r.Context())
			v, err := briefView(r, d, p, 0)
			if err != nil {
				serverError(w, r, d, err)
				return
			}
			adjust(&v)
			if !hx {
				render(w, r, d, status, templates.BriefPage(v))
				return
			}
			renderPart(w, r, d, http.StatusOK, templates.BriefPart(v))
		}
		editor := func(note, msg string) func(*templates.BriefView) {
			return func(v *templates.BriefView) { v.Edit, v.Note, v.Text, v.Err = true, note, body, msg }
		}
		_, err := d.Core.SaveBrief(r.Context(), d.Actor.ID, p.ID, body, base)
		if bc, ok := errors.AsType[*core.BriefConflict](err); ok {
			show(http.StatusConflict, editor(fmt.Sprintf("The brief changed since you opened it; revision %d is shown. Saving again replaces it.", bc.Current.Revision), ""))
			return
		}
		if inv, ok := errors.AsType[*core.Invalid](err); ok {
			msg := inv.Fields["body"]
			if msg == "" {
				msg = inv.Fields["revision"]
			}
			show(http.StatusUnprocessableEntity, editor("", msg))
			return
		}
		if errors.Is(err, core.ErrNotFound) {
			if hx {
				refreshWith(w, "That no longer exists.")
				return
			}
			redirectWithFlash(w, r, flash.Error, "That no longer exists.", "/")
			return
		}
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		if !hx {
			redirectWithFlash(w, r, flash.Success, "Brief saved.", to)
			return
		}
		show(http.StatusOK, func(*templates.BriefView) {})
	}
}
