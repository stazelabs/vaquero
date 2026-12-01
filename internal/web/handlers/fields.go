package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/units"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// staleTicket is what a save from a page opened before someone else's
// change says (Review focus 1).
const staleTicket = "This ticket changed since you opened it."

// fieldBoxes are the fields that have a place on the page to show a
// refusal: a chip's menu or a box. Any other refusal is a toast.
var fieldBoxes = map[string]bool{
	"title": true, "body": true, "status": true, "priority": true, "assignee": true,
	"milestone": true, "tier": true, "model": true, "parent": true, "add_tag": true,
}

// TicketFields is POST /t/{ticket}/fields (VAQ-173, ruling V-R5): the
// ticket page's edits in place. It patches only the fields the form sends
// (title, body, status, priority, assignee, milestone, tier and model with
// the workflow on, parent as a key ("" clears it), tags as the whole set,
// add_tag comma-separated, remove_tag), checked against the page's version.
//
// Under htmx it answers the part the edit lives in: #ticket-head, or for
// the description #ticket-desc with the head out of band (at the new
// version, so the next chip isn't refused). A stale save answers the part
// as it is now with the toast staleTicket; a refused value answers the part
// with its message under the chip and what was typed kept; a save on a
// ticket someone else claims goes through and says so (ruling V-R12), as
// does a move into review or done with criteria open (VAQ-331).
// Without htmx it answers 303 to the ticket with a toast, and a refused
// value the page itself (422).
func TicketFields(d Deps) http.HandlerFunc {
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
		form := r.PostForm
		version, _ := strconv.ParseInt(form.Get("version"), 10, 64)
		desc := form.Has("body")
		patch, typed, errs := readFields(r, d, p, form)
		refuse := func(fields map[string]string) {
			edit := ""
			switch {
			case fields["body"] != "":
				edit = "body"
			case fields["title"] != "":
				edit = "title"
			}
			placed, toast := map[string]string{}, ""
			for k, msg := range fields {
				if k == "tags" {
					k = "add_tag"
				}
				if fieldBoxes[k] {
					placed[k] = msg
				} else if toast == "" {
					toast = msg
				}
			}
			adjust := func(v *templates.TicketView) { v.Edit, v.FieldErr, v.Typed = edit, placed, typed }
			if !hx {
				ticketPage(w, r, d, t, p, http.StatusUnprocessableEntity, adjust)
				return
			}
			if toast != "" {
				w.Header().Set("HX-Trigger", toastTrigger(toast, true))
			}
			fieldsPart(w, r, d, t, p, desc, adjust)
		}
		if len(errs) > 0 {
			refuse(errs)
			return
		}
		saved, err := d.Core.PatchTicket(r.Context(), d.Actor.ID, t.ID, patch, version)
		if conflict, ok := errors.AsType[*core.Conflict](err); ok {
			// Nothing was written: the part shows the ticket as it is now.
			// A description being written stays open with what was typed,
			// now at the current version, so saving again replaces knowingly.
			if !hx {
				redirectWithFlash(w, r, flash.Error, staleTicket, "/t/"+key)
				return
			}
			w.Header().Set("HX-Trigger", toastTrigger(staleTicket, true))
			fieldsPart(w, r, d, conflict.Current, p, desc, func(v *templates.TicketView) {
				if desc {
					// The description as it is now folds under the note
					// (AD-R14), rendered and linked like the page's.
					v.Edit, v.Typed, v.DescNote, v.DescCurrent = "body", typed, staleTicket, v.Body
				} else if form.Has("title") {
					// The title box stays open on what was typed (VAQ-253).
					v.Edit, v.Typed = "title", typed
				}
			})
			return
		}
		if inv, ok := errors.AsType[*core.Invalid](err); ok {
			refuse(inv.Fields)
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
		note, err := claimNotice(r, d, saved)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		if saved.StatusID != t.StatusID {
			// A move into review or done with criteria open says so
			// (VAQ-331), beside any claim's note.
			warn, err := moveCriteriaWarning(r.Context(), d, saved)
			if err != nil {
				serverError(w, r, d, err)
				return
			}
			note = strings.TrimSpace(note + " " + warn)
		}
		if !hx {
			msg := note
			if msg == "" {
				msg = "Ticket saved."
			}
			redirectWithFlash(w, r, flash.Success, msg, "/t/"+key)
			return
		}
		if note != "" {
			w.Header().Set("HX-Trigger", toastTrigger(note, false))
		}
		// The head names the version this save was checked against: core
		// refused any other, so the head's version is that one plus only
		// this save, and an open description editor still at it may follow.
		fieldsPart(w, r, d, saved, p, desc, func(v *templates.TicketView) { v.SavedFrom = version })
	}
}

// readFields is the patch the form names, what was typed in its boxes (to
// keep across a refusal), and the refusals found before core sees it: a
// priority that isn't a number, a parent that isn't a ticket.
func readFields(r *http.Request, d Deps, p gen.Project, form url.Values) (core.TicketPatch, map[string]string, map[string]string) {
	var patch core.TicketPatch
	typed, errs := map[string]string{}, map[string]string{}
	str := func(name string) *string {
		if !form.Has(name) {
			return nil
		}
		v := form.Get(name)
		return &v
	}
	patch.Title, patch.Body = str("title"), str("body")
	patch.StatusID, patch.AssigneeID, patch.MilestoneID = str("status"), str("assignee"), str("milestone")
	if p.Workflow == 1 {
		// With the workflow off the bar has no tier; an old page's post
		// keeps what the API set.
		patch.Tier, patch.Model = str("tier"), str("model")
	}
	for _, name := range []string{"title", "body", "model", "add_tag"} {
		if form.Has(name) {
			typed[name] = form.Get(name)
		}
	}
	if form.Has("priority") {
		n, err := strconv.ParseInt(form.Get("priority"), 10, 64)
		if err != nil {
			errs["priority"] = "Choose a priority."
		}
		patch.Priority = &n
	}
	if form.Has("parent") {
		raw := strings.TrimSpace(form.Get("parent"))
		typed["parent"] = form.Get("parent")
		id, msg := parentID(r, d, p, raw)
		if msg != "" {
			errs["parent"] = msg
		}
		patch.ParentID = &id
	}
	if form.Has("tags") {
		patch.SetTags, patch.Tags = true, splitTags(form.Get("tags"))
		typed["add_tag"] = form.Get("tags")
	}
	if form.Has("add_tag") {
		patch.AddTags = splitTags(form.Get("add_tag"))
	}
	patch.RemoveTags = form["remove_tag"]
	return patch, typed, errs
}

// parentID resolves a typed parent: a key (an old key resolves to the
// ticket now), a bare number of this project, or "" for none. msg is the
// refusal; core checks the rest (same project, no loops).
func parentID(r *http.Request, d Deps, p gen.Project, raw string) (id, msg string) {
	if raw == "" {
		return "", ""
	}
	if n, ok := bareNumber(raw); ok {
		raw = p.Key + "-" + n
	}
	k, ok := core.ParseTicketKey(raw)
	if !ok {
		return "", "That isn't a ticket key."
	}
	parent, _, err := d.Core.ResolveTicket(r.Context(), d.R, k)
	if err != nil {
		return "", "No ticket " + k.String() + "."
	}
	return parent.ID, ""
}

// claimNotice is the sentence a save on a ticket someone else claims
// toasts: "Claimed by bot until 12:15 UTC." (the API's warning); "" when
// nobody else holds a live claim.
func claimNotice(r *http.Request, d Deps, t gen.Ticket) (string, error) {
	if !t.ClaimedBy.Valid || t.ClaimedBy.String == d.Actor.ID {
		return "", nil
	}
	a, err := d.R.GetActor(r.Context(), t.ClaimedBy.String)
	if err != nil {
		return "", err
	}
	return templates.ClaimNote(a.ID, core.ActorName(a), t.ClaimExpiresAt.String, d.Actor.ID, d.Now(), "."), nil
}

// toastTrigger is an HX-Trigger header showing message as a toast: an
// error, or a plain notice (app.js's vq:toast).
func toastTrigger(message string, isError bool) string {
	toast := map[string]any{"message": message}
	if isError {
		toast["error"] = true
	}
	b, _ := json.Marshal(map[string]any{"vq:toast": toast})
	return string(b)
}

// fieldsPart answers a field save in place: #ticket-head, or for the
// description #ticket-desc with the head out of band.
func fieldsPart(w http.ResponseWriter, r *http.Request, d Deps, t gen.Ticket, p gen.Project, desc bool, adjust func(*templates.TicketView)) {
	templates.LoadEventSeq(r.Context())
	v, err := ticketView(r, d, t, p)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	adjust(&v)
	if desc {
		head := v
		head.Edit, head.FieldErr, head.Typed = "", nil, nil
		// The criteria follow the description: a save may add or remove
		// them (VAQ-331).
		renderPart(w, r, d, http.StatusOK, templ.Join(templates.TicketDesc(v), templates.TicketHead(head, true), templates.CriteriaSection(v.Criteria, true)))
		return
	}
	renderPart(w, r, d, http.StatusOK, templates.TicketHead(v, false))
}

// TicketEditGone is GET /t/{ticket}/edit: the edit page is gone (ruling
// V-R5), so the address answers 301 to the ticket.
func TicketEditGone(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		k, ok := core.ParseTicketKey(chi.URLParam(r, "ticket"))
		if !ok {
			redirectWithFlash(w, r, flash.Error, "That isn't a ticket key.", "/")
			return
		}
		http.Redirect(w, r, "/t/"+k.String(), http.StatusMovedPermanently)
	}
}

// maxTargets is how many suggestions a type-ahead offers.
const maxTargets = 10

// TagTargets answers the tags box as it is typed (?add_tag=): the
// project's tags whose names start with the last comma-separated name
// typed, each completing the whole box, leaving out tags the ticket or the
// box already has.
func TagTargets(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		typed := units.Clip(norm.NFC.String(r.URL.Query().Get("add_tag")), maxTargetText*4)
		head, last := "", typed
		if i := strings.LastIndex(typed, ","); i >= 0 {
			head, last = typed[:i+1]+" ", typed[i+1:]
		}
		last = strings.ToLower(strings.TrimSpace(last))
		have := splitTags(head)
		own, err := d.R.ListTicketTags(r.Context(), t.ID)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		for _, g := range own {
			have = append(have, g.Name)
		}
		tags, err := d.R.ListProjectTags(r.Context(), p.ID)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		var opts []templates.Option
		for _, g := range tags {
			if len(opts) == maxTargets {
				break
			}
			if !strings.HasPrefix(strings.ToLower(g.Name), last) || hasTag(have, g.Name) {
				continue
			}
			opts = append(opts, templates.Option{Value: strings.TrimLeft(head, " ") + g.Name})
		}
		renderPart(w, r, d, http.StatusOK, templates.TargetOptions(opts))
	}
}

func hasTag(names []string, name string) bool {
	for _, n := range names {
		if core.SameTag(strings.TrimSpace(n), name) {
			return true
		}
	}
	return false
}

// ParentTargets answers the parent box as it is typed (?parent=): as the
// link box does, but only this project's tickets, since a parent is in
// the same project.
func ParentTargets(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		q := units.Clip(norm.NFC.String(strings.TrimSpace(r.URL.Query().Get("parent"))), maxTargetText)
		arg := gen.ListLinkTargetsParams{HomeID: p.ID, SelfID: t.ID, Title: q}
		if n, ok := bareNumber(q); ok {
			arg.Key, arg.NumPrefix, arg.Title = p.Key, n, ""
		} else if m := partialKeyRe.FindStringSubmatch(q); m != nil && strings.EqualFold(m[1], p.Key) {
			arg.Key, arg.NumPrefix, arg.Title = p.Key, m[2], ""
		}
		arg.Exact = arg.NumPrefix
		var opts []templates.Option
		if q != "" {
			rows, err := d.R.ListLinkTargets(r.Context(), arg)
			if err != nil {
				serverError(w, r, d, err)
				return
			}
			for _, row := range rows {
				if row.ProjectKey != p.Key {
					continue
				}
				key := core.TicketKey{Project: row.ProjectKey, Number: row.Number}.String()
				opts = append(opts, templates.Option{Value: key, Label: key + " " + row.Title})
			}
		}
		renderPart(w, r, d, http.StatusOK, templates.TargetOptions(opts))
	}
}
