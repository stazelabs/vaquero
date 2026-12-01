package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// QuickCreate is POST /tickets/new, the dialog c opens (VAQ-177, AB-R2). It
// reads the new-ticket form's fields with readTicketForm and creates the
// ticket through core as TicketCreate does. An htmx success is a 204 whose
// vq:created trigger names the ticket; a refusal draws the form again at
// 422 with core's messages; a plain post redirects to the ticket.
func QuickCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := strings.ToUpper(strings.TrimSpace(r.PostFormValue("project")))
		more := r.PostFormValue("more") == "1"
		v := templates.QuickCreateView{Project: key, Title: r.PostFormValue("title"), More: more, Shut: more && r.PostFormValue("shut") == "1"}
		refuse := func(f templates.TicketForm, errs map[string]string) {
			v.Errors = errs
			// A refusal on a field Fewer fields hid opens the box, so the
			// message shows and takes focus (VAQ-322).
			for k := range errs {
				if k != "title" && k != "project" {
					v.Shut = false
				}
			}
			if more && f.Project.ID != "" {
				f.Errors = errs
				if err := formChoices(r.Context(), d, f.Project, &f, f.MilestoneID); err != nil {
					serverError(w, r, d, err)
					return
				}
				v.Fields = f
			}
			renderPart(w, r, d, http.StatusUnprocessableEntity, templates.QuickCreateForm(v))
		}
		var p gen.Project
		if key != "" {
			var err error
			p, err = d.R.GetProjectByKey(r.Context(), key)
			if err != nil || p.ArchivedAt.Valid {
				p = gen.Project{}
			}
		}
		f := templates.TicketForm{Project: p}
		if p.ID == "" { // the title stays; the project is the one thing to choose
			v.More, v.Shut = false, false // no project to draw the fields for
			v.Errors = map[string]string{"project": "Choose a project."}
			renderPart(w, r, d, http.StatusUnprocessableEntity, templates.QuickCreateForm(v))
			return
		}
		in, errs := readTicketForm(r, d, p, &f)
		if len(errs) > 0 {
			refuse(f, errs)
			return
		}
		// A project switch after pasting: the draft's files follow the form.
		// Only a form that posted a draft can have files waiting (the More
		// fields carry one); without, the id is fresh and the move is skipped.
		if r.PostFormValue("draft") != "" {
			if err := d.Core.MoveDraft(r.Context(), d.Actor.ID, in.DraftID, p.ID); err != nil {
				invalidOrError(w, r, d, err, func(fields map[string]string) { refuse(f, fields) })
				return
			}
		}
		t, err := d.Core.CreateTicket(r.Context(), d.Actor.ID, p.ID, in)
		if err != nil {
			invalidOrError(w, r, d, err, func(fields map[string]string) { refuse(f, fields) })
			return
		}
		tk := ticketKey(p, t.Number)
		msg := "Ticket " + tk + " created."
		if r.Header.Get("HX-Request") != "true" {
			redirectWithFlash(w, r, flash.Success, msg, "/t/"+tk)
			return
		}
		b, err := json.Marshal(map[string]any{"vq:created": map[string]string{"key": tk, "href": "/t/" + tk, "message": msg}})
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		w.Header().Set("HX-Trigger", string(b))
		w.WriteHeader(http.StatusNoContent)
	}
}

// QuickFields is GET /p/{key}/new/fields, quick create's More fields: the
// new-ticket form's fields without the title, for this project, keeping
// the description, priority, tags and parent text the query carries.
func QuickFields(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		q := r.URL.Query()
		f := templates.TicketForm{Project: p, Body: q.Get("body"), Priority: q.Get("priority"), Tags: q.Get("tags"), Parent: q.Get("parent"), Draft: draftID(q.Get("draft"))}
		if err := formChoices(r.Context(), d, p, &f, ""); err != nil {
			serverError(w, r, d, err)
			return
		}
		renderPart(w, r, d, http.StatusOK, templates.QuickFields(f))
	}
}
