package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/a-h/templ"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// PlanSave is POST /t/{ticket}/plan (VAQ-175): the Plan tab's editor. The
// form sends body and base, the revision it was opened at (0 for none).
// Under htmx the answer is the plan part with the tab's count; a stale base
// answers the editor again with the typed text, the current revision above
// it and base set to it, so saving again replaces knowingly. Without htmx a
// save is a 303 and a refusal the page.
func PlanSave(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		key := ticketKey(p, t.Number)
		hx := r.Header.Get("HX-Request") == "true"
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, flash.Error, "That form couldn't be read.", "/t/"+key)
			return
		}
		body := r.PostForm.Get("body")
		base, _ := strconv.ParseInt(r.PostForm.Get("base"), 10, 64)
		editor := func(note string, fields map[string]string) func(*templates.TicketView) {
			return func(v *templates.TicketView) {
				v.Edit, v.PlanNote, v.Typed, v.FieldErr = "plan", note, map[string]string{"plan": body}, fields
			}
		}
		show := func(status int, adjust func(*templates.TicketView)) {
			if !hx {
				ticketPage(w, r, d, t, p, status, adjust)
				return
			}
			templates.LoadEventSeq(r.Context())
			v, err := ticketView(r, d, t, p)
			if err != nil {
				serverError(w, r, d, err)
				return
			}
			adjust(&v)
			renderPart(w, r, d, http.StatusOK, templates.PlanPart(v))
		}
		_, err := d.Core.SavePlan(r.Context(), d.Actor.ID, t.ID, body, base)
		if pc, ok := errors.AsType[*core.PlanConflict](err); ok {
			show(http.StatusConflict, editor(fmt.Sprintf("The plan changed since you opened it; revision %d is shown. Saving again replaces it.", pc.Current.Revision), nil))
			return
		}
		if inv, ok := errors.AsType[*core.Invalid](err); ok {
			msg := inv.Fields["body"]
			if msg == "" {
				msg = inv.Fields["revision"]
			}
			show(http.StatusUnprocessableEntity, editor("", map[string]string{"plan": msg}))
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
			redirectWithFlash(w, r, flash.Success, "Plan saved.", "/t/"+key+"#plan-tab")
			return
		}
		show(http.StatusOK, func(*templates.TicketView) {})
	}
}

// RefAdd is POST /t/{ticket}/refs (VAQ-175): the References tab's form
// (kind, target, anchor, label). Core's refusals show under their fields
// with what was typed kept, the form open.
func RefAdd(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		key := ticketKey(p, t.Number)
		hx := r.Header.Get("HX-Request") == "true"
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, flash.Error, "That form couldn't be read.", "/t/"+key)
			return
		}
		in := core.RefInput{Kind: r.PostForm.Get("kind"), Target: r.PostForm.Get("target"), Anchor: r.PostForm.Get("anchor"), Label: r.PostForm.Get("label")}
		_, err := d.Core.AddRef(r.Context(), d.Actor.ID, t.ID, in)
		if err == nil && !hx {
			redirectWithFlash(w, r, flash.Success, "Reference added.", "/t/"+key+"#references")
			return
		}
		var adjust func(*templates.TicketView)
		status := http.StatusOK
		if inv, ok := errors.AsType[*core.Invalid](err); ok {
			status = http.StatusUnprocessableEntity
			adjust = func(v *templates.TicketView) {
				v.RefErr = inv.Fields
				v.RefTyped = map[string]string{"kind": in.Kind, "target": in.Target, "anchor": in.Anchor, "label": in.Label}
			}
		} else if err != nil {
			invalidOrError(w, r, d, err, func(map[string]string) {})
			return
		} else {
			adjust = func(*templates.TicketView) {}
		}
		if !hx {
			ticketPage(w, r, d, t, p, status, adjust)
			return
		}
		refPartAnswer(w, r, d, t, p, adjust)
	}
}

func refPartAnswer(w http.ResponseWriter, r *http.Request, d Deps, t gen.Ticket, p gen.Project, adjust func(*templates.TicketView)) {
	templates.LoadEventSeq(r.Context())
	v, err := ticketView(r, d, t, p)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	adjust(&v)
	var part templ.Component = templates.RefPart(v)
	renderPart(w, r, d, http.StatusOK, part)
}
