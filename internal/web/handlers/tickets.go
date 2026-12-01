package handlers

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/markdown"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// ticketFromURL loads the {ticket} ticket. A GET with a non-canonical key
// ("vaq-012") is redirected 301 to the canonical path ("VAQ-12"); a GET
// with a key the ticket had before it moved to another project is
// redirected 302 to its key now (302: the old key may lead elsewhere
// later, when the ticket moves again or its project goes). A key that
// doesn't parse or doesn't exist goes home with a toast. ok is false when
// the response is already written.
func ticketFromURL(w http.ResponseWriter, r *http.Request, d Deps) (t gen.Ticket, p gen.Project, ok bool) {
	templates.LoadEventSeq(r.Context()) // before the ticket is read
	raw := chi.URLParam(r, "ticket")
	k, parsed := core.ParseTicketKey(raw)
	if !parsed {
		redirectWithFlash(w, r, flash.Error, "That isn't a ticket key.", "/")
		return t, p, false
	}
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	redirect := func(key string, status int) {
		to := strings.Replace(r.URL.Path, "/t/"+raw, "/t/"+key, 1)
		if r.URL.RawQuery != "" {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, status)
	}
	t, p, err := d.Core.ResolveTicket(r.Context(), d.R, k)
	if errors.Is(err, core.ErrNotFound) {
		if raw != k.String() && get {
			redirect(k.String(), http.StatusMovedPermanently)
			return t, p, false
		}
		if r.Header.Get("HX-Request") == "true" {
			refreshGone(w) // a live refresh of a gone ticket reloads to the redirect below
			return t, p, false
		}
		redirectWithFlash(w, r, flash.Error, "No ticket "+k.String()+".", "/")
		return t, p, false
	}
	if err != nil {
		serverError(w, r, d, err)
		return t, p, false
	}
	if now := ticketKey(p, t.Number); now != raw && get {
		status := http.StatusMovedPermanently
		if now != k.String() {
			status = http.StatusFound // an old key
		}
		redirect(now, status)
		return t, p, false
	}
	return t, p, true
}

func ticketKey(p gen.Project, number int64) string {
	return core.TicketKey{Project: p.Key, Number: number}.String()
}

// splitTags reads a comma-separated tag list.
func splitTags(s string) []string { return strings.Split(s, ",") }

// formChoices fills the form's status, assignee and milestone options.
func formChoices(ctx context.Context, d Deps, p gen.Project, f *templates.TicketForm, keepMilestone string) error {
	c, err := fieldChoices(ctx, d, p, keepMilestone)
	f.Statuses, f.Assignees, f.Milestones = c.Statuses, c.Assignees, c.Milestones
	return err
}

// fieldChoices are the status, assignee and milestone choices, for the
// new-ticket form and the field bar's menus. keepMilestone is listed even
// when closed, so a ticket's own milestone is always a choice.
func fieldChoices(ctx context.Context, d Deps, p gen.Project, keepMilestone string) (templates.FieldChoices, error) {
	var c templates.FieldChoices
	statuses, err := d.R.ListStatuses(ctx, p.ID)
	if err != nil {
		return c, err
	}
	for _, s := range statuses {
		c.Statuses = append(c.Statuses, templates.Option{Value: s.ID, Label: s.Name})
	}
	actors, err := d.R.ListActors(ctx)
	if err != nil {
		return c, err
	}
	c.Assignees = []templates.Option{{Value: "", Label: "Unassigned"}}
	for _, a := range actors {
		c.Assignees = append(c.Assignees, templates.Option{Value: a.ID, Label: core.ActorName(a)})
	}
	milestones, err := d.R.ListMilestones(ctx, p.ID)
	if err != nil {
		return c, err
	}
	c.Milestones = []templates.Option{{Value: "", Label: "None"}}
	for _, m := range milestones {
		if !m.ClosedAt.Valid || m.ID == keepMilestone {
			c.Milestones = append(c.Milestones, templates.Option{Value: m.ID, Label: m.Name})
		}
	}
	return c, nil
}

// readTicketForm reads the posted form. The parent is typed as a ticket
// key; a key that doesn't parse or resolve is a field error here, before
// core sees the input.
func readTicketForm(r *http.Request, d Deps, p gen.Project, f *templates.TicketForm) (core.TicketInput, map[string]string) {
	f.Title, f.Body = r.PostFormValue("title"), r.PostFormValue("body")
	f.StatusID, f.Priority = r.PostFormValue("status"), r.PostFormValue("priority")
	f.AssigneeID, f.MilestoneID = r.PostFormValue("assignee"), r.PostFormValue("milestone")
	f.Parent, f.Tags = strings.TrimSpace(r.PostFormValue("parent")), r.PostFormValue("tags")
	f.Tier, f.Model = r.PostFormValue("tier"), r.PostFormValue("model")
	f.Draft = draftID(r.PostFormValue("draft"))
	in := core.TicketInput{
		Title: f.Title, Body: f.Body, StatusID: f.StatusID,
		AssigneeID: f.AssigneeID, MilestoneID: f.MilestoneID, Tags: splitTags(f.Tags),
		Tier: f.Tier, Model: f.Model, DraftID: f.Draft,
	}
	errs := map[string]string{}
	if f.Priority != "" {
		n, err := strconv.ParseInt(f.Priority, 10, 64)
		if err != nil {
			errs["priority"] = "Choose a priority."
		}
		in.Priority = n
	}
	if f.Parent != "" {
		k, ok := core.ParseTicketKey(f.Parent)
		if !ok {
			errs["parent"] = "That isn't a ticket key."
		} else if parent, _, err := d.Core.ResolveTicket(r.Context(), d.R, k); err != nil {
			errs["parent"] = "No ticket " + k.String() + "."
		} else {
			in.ParentID = parent.ID
		}
	}
	return in, errs
}

// draftID is the draft a create form posted when it is a draft id, else a
// new one (VAQ-6, AD-R13): a refused create keeps the draft, so a retry
// claims the files already uploaded.
func draftID(posted string) string {
	if idgen.Valid(posted) {
		return posted
	}
	return idgen.New()
}

// formPage renders the ticket form with status.
func formPage(w http.ResponseWriter, r *http.Request, d Deps, p gen.Project, f templates.TicketForm, keepMilestone string, status int) {
	templates.LoadEventSeq(r.Context()) // before the page data is read
	if err := formChoices(r.Context(), d, p, &f, keepMilestone); err != nil {
		serverError(w, r, d, err)
		return
	}
	render(w, r, d, status, templates.TicketFormPage(f))
}

// TicketNew is the new-ticket form; ?parent= prefills the parent.
func TicketNew(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		f := templates.TicketForm{Project: p, Draft: idgen.New(), Priority: "0", Parent: r.URL.Query().Get("parent"),
			Title: units.Clip(r.URL.Query().Get("title"), 200)}
		if k, ok := core.ParseTicketKey(f.Parent); ok {
			f.Parent = k.String()
		}
		formPage(w, r, d, p, f, "", http.StatusOK)
	}
}

// TicketCreate makes a ticket.
func TicketCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		f := templates.TicketForm{Project: p}
		in, errs := readTicketForm(r, d, p, &f)
		if len(errs) > 0 {
			f.Errors = errs
			formPage(w, r, d, p, f, f.MilestoneID, http.StatusUnprocessableEntity)
			return
		}
		t, err := d.Core.CreateTicket(r.Context(), d.Actor.ID, p.ID, in)
		if err != nil {
			invalidOrError(w, r, d, err, func(fields map[string]string) {
				f.Errors = fields
				formPage(w, r, d, p, f, f.MilestoneID, http.StatusUnprocessableEntity)
			})
			return
		}
		key := ticketKey(p, t.Number)
		redirectWithFlash(w, r, flash.Success, "Ticket "+key+" created.", "/t/"+key)
	}
}

// TicketShow is the ticket page; ?edit={comment id} opens that comment's
// edit form in place, ?edit=title and ?edit=description the title's and
// the description's editors (the page without JavaScript, and what the
// description's Edit reads in).
func TicketShow(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		ticketPage(w, r, d, t, p, http.StatusOK, func(*templates.TicketView) {})
	}
}

// ticketPage builds and renders the ticket page; adjust sets form state
// (a refused comment or link) before rendering.
func ticketPage(w http.ResponseWriter, r *http.Request, d Deps, t gen.Ticket, p gen.Project, status int, adjust func(*templates.TicketView)) {
	templates.LoadEventSeq(r.Context()) // before the page data is read
	v, err := ticketView(r, d, t, p)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	adjust(&v)
	render(w, r, d, status, templates.TicketPage(v))
}

func ticketView(r *http.Request, d Deps, t gen.Ticket, p gen.Project) (templates.TicketView, error) {
	ctx := r.Context()
	now := d.Now()
	v := templates.TicketView{Project: p, Ticket: t, Key: ticketKey(p, t.Number), LinkKind: "blocks"}
	v.GitLinks = gitSpans(d, p)
	lk := newLinkSet(d, v.GitLinks)
	lk.md(t.Body, &v.Body)
	switch r.URL.Query().Get("edit") {
	case "title":
		v.Edit = "title"
	case "description":
		v.Edit = "body"
	case "plan":
		v.Edit = "plan"
	}
	var err error
	if v.Choices, err = fieldChoices(ctx, d, p, t.MilestoneID.String); err != nil {
		return v, err
	}
	if t.ClaimedBy.Valid && t.ClaimedBy.String != d.Actor.ID {
		a, err := d.R.GetActor(ctx, t.ClaimedBy.String)
		if err != nil {
			return v, err
		}
		if templates.ClaimNote(a.ID, core.ActorName(a), t.ClaimExpiresAt.String, d.Actor.ID, now, "") != "" {
			v.ClaimedBy, v.ClaimUntil = core.ActorName(a), t.ClaimExpiresAt.String
		}
	}
	if v.Status, err = d.R.GetStatus(ctx, t.StatusID); err != nil {
		return v, err
	}
	if t.AssigneeID.Valid {
		a, err := d.R.GetActor(ctx, t.AssigneeID.String)
		if err != nil {
			return v, err
		}
		v.Assignee, v.AssigneeID = core.ActorName(a), a.ID
		v.AssigneeIsAgent = a.Kind == "agent"
	}
	if t.MilestoneID.Valid {
		m, err := d.R.GetMilestone(ctx, t.MilestoneID.String)
		if err != nil {
			return v, err
		}
		v.Milestone = m.Name
	}
	if t.ParentID.Valid {
		parent, err := d.R.GetTicket(ctx, t.ParentID.String)
		if err != nil {
			return v, err
		}
		v.Parent = &templates.TicketRef{Key: ticketKey(p, parent.Number), Title: parent.Title}
	}
	tags, err := d.R.ListTicketTags(ctx, t.ID)
	if err != nil {
		return v, err
	}
	for _, tag := range tags {
		v.Tags = append(v.Tags, tag.Name)
	}
	if !t.ParentID.Valid {
		projects, err := d.R.ListProjects(ctx)
		if err != nil {
			return v, err
		}
		for _, o := range projects {
			if o.ID != p.ID && !o.ArchivedAt.Valid {
				v.MoveTargets = append(v.MoveTargets, templates.Option{Value: o.Key, Label: o.Key + " · " + o.Name})
			}
		}
	}
	subs, err := d.R.ListSubTickets(ctx, sqlNull(t.ID))
	if err != nil {
		return v, err
	}
	for _, s := range subs {
		v.Subs = append(v.Subs, templates.TicketRef{Key: ticketKey(p, s.Number), Title: s.Title, Status: s.StatusName, Done: isDone(s.StatusCategory)})
	}
	if v.Links, err = linkGroups(ctx, d, t.ID); err != nil {
		return v, err
	}
	for _, g := range v.Links {
		v.LinkCount += len(g.Items)
	}
	refs, err := d.R.ListTicketRefs(ctx, t.ID)
	if err != nil {
		return v, err
	}
	for _, x := range refs {
		v.References = append(v.References, refRow(p, x))
	}
	v.RefCount = len(v.References)
	if err := workLogView(ctx, d, t.ID, now, &v, lk); err != nil {
		return v, err
	}
	v.Commits = commitsView(d, p, v.Key)
	if v.Criteria, err = criteriaPage(ctx, d, p, t, v.Key, now); err != nil {
		return v, err
	}
	if v.Comments, err = commentRows(ctx, d, t.ID, r.URL.Query().Get("edit"), now, lk); err != nil {
		return v, err
	}
	atts, err := d.R.ListTicketAttachments(ctx, t.ID)
	if err != nil {
		return v, err
	}
	for _, a := range atts {
		at, _ := timefmt.Parse(a.CreatedAt)
		v.Attachments = append(v.Attachments, templates.AttachmentRow{
			ID: a.ID, Name: a.Name, URL: attachmentURL(gen.Attachment{ID: a.ID, Name: a.Name}), Size: units.SizeWords(a.Size), Bytes: a.Size,
			By: a.UploaderName, Ago: timefmt.Ago(at, now, nil), CanDelete: core.CanDeleteAttachment(d.Actor, gen.Attachment{UploadedBy: a.UploadedBy}),
			Image: api.IsInlineType(a.ContentType), Thumb: thumbURL(a.ID),
		})
	}
	if v.Plan, err = planView(r, d, t.ID, now, lk); err != nil {
		return v, err
	}
	var asked *gen.Decision
	var rd *readiness.Readiness
	if v.Readiness, asked, rd, err = ticketReadiness(r, d, t, p, v.Status, v.Key); err != nil {
		return v, err
	}
	var planRev int64
	if v.Plan != nil {
		planRev = v.Plan.Revision
	}
	if v.Strip, err = stripFor(r, d, t, p, v.Key, refs, planRev, v.Readiness, rd); err != nil {
		return v, err
	}
	if v.Work, err = ticketWork(r, d, t, p, v.Key, rd, now); err != nil {
		return v, err
	}
	if p.Workflow == 1 { // ruling W1: no cards with the workflow off
		goID := ""
		if v.Readiness != nil {
			goID = v.Readiness.GoID
		}
		if v.Decisions, err = ticketDecisionCards(ctx, d, t, asked, goID, v.Key, lk); err != nil {
			return v, err
		}
	}
	events, err := d.R.ListTicketEvents(ctx, sqlNull(t.ID))
	if err != nil {
		return v, err
	}
	for _, e := range events {
		at, _ := timefmt.Parse(e.At)
		v.Events = append(v.Events, templates.EventView{
			Actor: e.ActorName, Kind: e.Kind, ProjectKey: e.ProjectKey,
			TicketKey:   core.TicketKey{Project: e.TicketProjectKey, Number: e.TicketNumber}.String(),
			TicketTitle: e.TicketTitle, Payload: templates.ParsePayload(e.Payload), Ago: timefmt.Ago(at, now, nil),
			Reader: v.Key, ActorID: e.ActorID, Seq: e.Seq,
		})
	}
	if err := resolveLinkTargets(ctx, d, v.Events); err != nil {
		return v, err
	}
	for i := range v.Events {
		v.Events[i].ActorHref = templates.ActorHref(ctx, p.Key, v.Events[i].ActorID)
		for _, s := range templates.EventFound(v.Events[i]) {
			lk.text(s)
		}
	}
	links, err := lk.finish(ctx)
	if err != nil {
		return v, err
	}
	// A line on a ticket's own page doesn't link the ticket to itself.
	// Its old keys resolve to the same page, so every entry whose target is
	// this ticket goes, not only the key now.
	evLinks := links
	own := "/t/" + v.Key
	evLinks.Tickets = maps.Clone(links.Tickets)
	maps.DeleteFunc(evLinks.Tickets, func(_ string, t markdown.Target) bool { return t.Href == own })
	for i := range v.Events {
		v.Events[i].Links = evLinks
	}
	for i := range v.WorkLog {
		v.WorkLog[i].AuthorHref = templates.ActorHref(ctx, p.Key, v.WorkLog[i].AuthorID)
	}
	// History's count is its lines as shown, folded runs counting once.
	v.Events = templates.FoldWorkLog(templates.FoldReorders(v.Events))
	v.EventCount = len(v.Events)
	return v, nil
}

// TicketChanges is a description edit's diff, the fragment a history
// line's "Show changes" reads when first opened (VAQ-143): the page itself
// never diffs. The event must be one of this ticket's description edits;
// any other answers as a stale page does.
func TicketChanges(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, _, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		key := "/t/" + chi.URLParam(r, "ticket")
		gone := func() {
			const msg = "Those changes are no longer in this ticket's history."
			if r.Header.Get("HX-Request") == "true" {
				refreshWith(w, msg)
				return
			}
			redirectWithFlash(w, r, flash.Error, msg, key)
		}
		seq, err := strconv.ParseInt(chi.URLParam(r, "seq"), 10, 64)
		if err != nil {
			gone()
			return
		}
		ev, err := d.R.GetTicketEvent(r.Context(), gen.GetTicketEventParams{Seq: seq, TicketID: sql.NullString{String: t.ID, Valid: true}})
		if errors.Is(err, sql.ErrNoRows) {
			gone()
			return
		}
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		diff, ok := templates.BodyChangesOf(ev.Kind, templates.ParsePayload(ev.Payload))
		if !ok {
			gone()
			return
		}
		renderPart(w, r, d, http.StatusOK, templates.BodyChanges(diff))
	}
}

// workLogFirst is how much of an entry's first line the line above the
// comments shows.
const workLogFirst = 120

// workLogView reads the ticket's newest work log entries (VAQ-182) and
// their count into v.
func workLogView(ctx context.Context, d Deps, ticketID string, now time.Time, v *templates.TicketView, lk *linkSet) error {
	n, err := d.R.CountWorkLog(ctx, ticketID)
	if err != nil {
		return err
	}
	v.WorkLogCount = int(n)
	if n == 0 {
		return nil
	}
	rows, err := d.R.ListWorkLog(ctx, gen.ListWorkLogParams{TicketID: ticketID, Max: templates.WorkLogShown})
	if err != nil {
		return err
	}
	var bodies []string
	for _, w := range rows {
		at, _ := timefmt.Parse(w.At)
		v.WorkLog = append(v.WorkLog, templates.WorkLogRow{
			ID: w.ID, Author: core.ActorName(gen.Actor{Name: w.AuthorName, DisplayName: w.AuthorDisplayName}), AuthorID: w.ActorID,
			Ago: timefmt.Ago(at, now, nil), First: board.FirstLine(w.Body, workLogFirst),
		})
		bodies = append(bodies, w.Body)
	}
	for i := range v.WorkLog {
		lk.md(bodies[i], &v.WorkLog[i].Body)
	}
	if len(v.WorkLog) > 0 {
		v.LatestWork = &v.WorkLog[0]
	}
	return nil
}

// planView is the ticket's plan for its page, nil when it has none.
func planView(r *http.Request, d Deps, ticketID string, now time.Time, lk *linkSet) (*templates.PlanView, error) {
	ctx := r.Context()
	pl, err := d.R.GetTicketPlan(ctx, ticketID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	at, _ := timefmt.Parse(pl.UpdatedAt)
	v := &templates.PlanView{Revision: pl.Revision, By: pl.UpdatedByName, Ago: timefmt.Ago(at, now, nil)}
	lk.md(pl.Body, &v.Body)
	if pl.Revision > 1 {
		prev, err := d.R.GetPlanRevision(ctx, gen.GetPlanRevisionParams{PlanID: pl.ID, Revision: pl.Revision - 1})
		if err != nil {
			return nil, err
		}
		v.Diff = templates.LineDiff(prev.Body, pl.Body)
	}
	return v, nil
}

func isDone(category string) bool { return category == "done" || category == "cancelled" }

// linkGroups sorts a ticket's links by direction and kind, in reading order.
func linkGroups(ctx context.Context, d Deps, ticketID string) ([]templates.LinkGroup, error) {
	from, err := d.R.ListLinksFrom(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	to, err := d.R.ListLinksTo(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	order := []string{"Blocks", "Blocked by", "Relates to", "Duplicates", "Duplicated by"}
	groups := map[string][]templates.TicketRef{}
	ref := func(id, key string, number int64, title, category string) templates.TicketRef {
		return templates.TicketRef{ID: id, Key: core.TicketKey{Project: key, Number: number}.String(), Title: title, Done: isDone(category)}
	}
	outLabel := map[string]string{"blocks": "Blocks", "relates": "Relates to", "duplicates": "Duplicates"}
	inLabel := map[string]string{"blocks": "Blocked by", "relates": "Relates to", "duplicates": "Duplicated by"}
	for _, l := range from {
		groups[outLabel[l.Kind]] = append(groups[outLabel[l.Kind]], ref(l.ID, l.OtherKey, l.OtherNumber, l.OtherTitle, l.OtherCategory))
	}
	for _, l := range to {
		groups[inLabel[l.Kind]] = append(groups[inLabel[l.Kind]], ref(l.ID, l.OtherKey, l.OtherNumber, l.OtherTitle, l.OtherCategory))
	}
	var out []templates.LinkGroup
	for _, label := range order {
		if items := groups[label]; len(items) > 0 {
			out = append(out, templates.LinkGroup{Label: label, Items: items})
		}
	}
	return out, nil
}

// CommentCreate adds a comment; a refused one re-renders the page with it.
func CommentCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		body := r.PostFormValue("body")
		if _, err := d.Core.AddComment(r.Context(), d.Actor.ID, t.ID, body); err != nil {
			invalidOrError(w, r, d, err, func(fields map[string]string) {
				ticketPage(w, r, d, t, p, http.StatusUnprocessableEntity, func(v *templates.TicketView) {
					v.CommentBody, v.CommentErr = body, fields["body"]
				})
			})
			return
		}
		redirectWithFlash(w, r, flash.Success, "Comment added.", "/t/"+ticketKey(p, t.Number))
	}
}

// commentRows are the ticket's comments as the thread shows them; editing
// names the one whose edit form is open, when it is the person's own.
func commentRows(ctx context.Context, d Deps, ticketID, editing string, now time.Time, lk *linkSet) ([]templates.CommentRow, error) {
	comments, err := d.R.ListComments(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	var out []templates.CommentRow
	for _, c := range comments {
		at, _ := timefmt.Parse(c.CreatedAt)
		out = append(out, templates.CommentRow{
			ID: c.ID, Author: c.AuthorName, AuthorID: c.AuthorID, Raw: c.Body,
			Ago: timefmt.Ago(at, now, nil), Mine: c.AuthorID == d.Actor.ID,
			Editing: c.ID == editing && c.AuthorID == d.Actor.ID, Edited: c.UpdatedAt != c.CreatedAt,
		})
	}
	for i := range out {
		lk.md(comments[i].Body, &out[i].Body)
	}
	return out, nil
}

// commentRow is the one comment id of the ticket's thread, ok false when
// it isn't there (deleted, or another ticket's).
func commentRow(ctx context.Context, d Deps, git bool, ticketID, id string, editing bool, now time.Time) (templates.CommentRow, bool, error) {
	edit := ""
	if editing {
		edit = id
	}
	lk := newLinkSet(d, git)
	rows, err := commentRows(ctx, d, ticketID, edit, now, lk)
	if err != nil {
		return templates.CommentRow{}, false, err
	}
	if _, err := lk.finish(ctx); err != nil {
		return templates.CommentRow{}, false, err
	}
	for _, c := range rows {
		if c.ID == id {
			return c, true, nil
		}
	}
	return templates.CommentRow{}, false, nil
}

// CommentEditForm is GET /t/{ticket}/comments/{id}/edit: the comment with
// its edit form open, read into the thread in place. Someone else's
// comment comes back as it is. Without htmx it opens the page with ?edit=.
func CommentEditForm(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		key := ticketKey(p, t.Number)
		hx := r.Header.Get("HX-Request") == "true"
		c, found, err := commentRow(r.Context(), d, gitSpans(d, p), t.ID, chi.URLParam(r, "id"), true, d.Now())
		switch {
		case err != nil:
			serverError(w, r, d, err)
		case !found && hx:
			refreshWith(w, "That comment no longer exists.")
		case !found:
			redirectWithFlash(w, r, flash.Error, "That comment no longer exists.", "/t/"+key)
		case !hx:
			http.Redirect(w, r, "/t/"+key+"?edit="+c.ID+"#c-"+c.ID, http.StatusSeeOther)
		default:
			renderPart(w, r, d, http.StatusOK, templates.CommentItem(key, c))
		}
	}
}

// commentAction changes the {id} comment on this ticket and returns to it.
// With answer set, an htmx post (a save in place) is answered with the
// comment as it is now, or its form again with a refusal's message.
func commentAction(d Deps, okMsg string, answer bool, fn func(r *http.Request, commentID string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		key := ticketKey(p, t.Number)
		to := "/t/" + key
		hx := answer && r.Header.Get("HX-Request") == "true"
		id := chi.URLParam(r, "id")
		c, err := d.R.GetComment(r.Context(), id)
		if err != nil || c.TicketID != t.ID {
			if hx {
				refreshWith(w, "That comment no longer exists.")
				return
			}
			redirectWithFlash(w, r, flash.Error, "That comment no longer exists.", to)
			return
		}
		err = fn(r, id)
		var inv *core.Invalid
		switch {
		case err == nil && hx:
			commentPart(w, r, d, gitSpans(d, p), t.ID, key, id, false, "")
		case err == nil:
			redirectWithFlash(w, r, flash.Success, okMsg, to)
		case errors.As(err, &inv) && hx:
			commentPart(w, r, d, gitSpans(d, p), t.ID, key, id, true, inv.Error())
		case errors.As(err, &inv):
			redirectWithFlash(w, r, flash.Error, inv.Error(), to+"?edit="+id)
		default:
			serverError(w, r, d, err)
		}
	}
}

// commentPart answers one comment in place: as it is now, or (refused,
// with msg) its form again holding what was typed.
func commentPart(w http.ResponseWriter, r *http.Request, d Deps, git bool, ticketID, key, id string, editing bool, msg string) {
	row, found, err := commentRow(r.Context(), d, git, ticketID, id, editing, d.Now())
	if err == nil && !found {
		err = errors.New("comment " + id + " gone after its edit")
	}
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	if editing {
		row.Raw, row.Err = r.PostFormValue("body"), msg
	}
	renderPart(w, r, d, http.StatusOK, templates.CommentItem(key, row))
}

// CommentUpdate and CommentDelete change one of the person's own comments.
func CommentUpdate(d Deps) http.HandlerFunc {
	return commentAction(d, "Comment saved.", true, func(r *http.Request, id string) error {
		return d.Core.EditComment(r.Context(), d.Actor.ID, id, r.PostFormValue("body"))
	})
}

func CommentDelete(d Deps) http.HandlerFunc {
	return commentAction(d, "Comment deleted.", false, func(r *http.Request, id string) error {
		return d.Core.DeleteComment(r.Context(), d.Actor.ID, id)
	})
}

// LinkCreate links this ticket to the one typed; a refused link re-renders
// the page with the typed key and its error.
func LinkCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		kind, to := r.PostFormValue("kind"), strings.TrimSpace(r.PostFormValue("to"))
		refuse := func(msg string) {
			ticketPage(w, r, d, t, p, http.StatusUnprocessableEntity, func(v *templates.TicketView) {
				v.LinkKind, v.LinkTo, v.LinkErr = kind, to, msg
			})
		}
		k, parsed := core.ParseTicketKey(to)
		if n, ok := bareNumber(to); ok {
			// A number alone is a ticket of this project.
			k, parsed = core.ParseTicketKey(p.Key + "-" + n)
		}
		if !parsed {
			refuse("That isn't a ticket key.")
			return
		}
		if _, err := d.Core.AddLink(r.Context(), d.Actor.ID, t.ID, kind, k); err != nil {
			invalidOrError(w, r, d, err, func(fields map[string]string) {
				msg := fields["to"]
				if msg == "" {
					msg = fields["kind"]
				}
				refuse(msg)
			})
			return
		}
		redirectWithFlash(w, r, flash.Success, "Link added.", "/t/"+ticketKey(p, t.Number)+"#links")
	}
}

// TicketMoveTo moves the ticket, with its sub-tickets, to the project
// named by the form's key (behind the page's confirm dialog), then shows it
// under its new key. A refusal goes back to the ticket with the message.
func TicketMoveTo(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		back := "/t/" + ticketKey(p, t.Number)
		key := strings.ToUpper(strings.TrimSpace(r.PostFormValue("project")))
		to, err := d.R.GetProjectByKey(r.Context(), key)
		if errors.Is(err, sql.ErrNoRows) {
			redirectWithFlash(w, r, flash.Error, "Choose a project to move it to.", back)
			return
		}
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		nt, err := d.Core.MoveTicketToProject(r.Context(), d.Actor.ID, t.ID, to.ID, 0)
		var inv *core.Invalid
		switch {
		case errors.As(err, &inv):
			redirectWithFlash(w, r, flash.Error, inv.Error(), back)
			return
		case errors.Is(err, core.ErrNotFound):
			redirectWithFlash(w, r, flash.Error, "That no longer exists.", "/")
			return
		case err != nil:
			serverError(w, r, d, err)
			return
		}
		now := ticketKey(to, nt.Number)
		redirectWithFlash(w, r, flash.Success, "Moved to "+now+".", "/t/"+now)
	}
}

// LinkDelete removes a link that touches this ticket.
func LinkDelete(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		to := "/t/" + ticketKey(p, t.Number)
		l, err := d.R.GetLink(r.Context(), chi.URLParam(r, "id"))
		if err != nil || l.FromID != t.ID && l.ToID != t.ID {
			redirectWithFlash(w, r, flash.Error, "That link no longer exists.", to)
			return
		}
		if err := d.Core.RemoveLink(r.Context(), d.Actor.ID, l.ID); err != nil {
			serverError(w, r, d, err)
			return
		}
		redirectWithFlash(w, r, flash.Success, "Link removed.", to+"#links")
	}
}

// refRow is a reference as the ticket page lists it: a repo path links to
// the file view of the ticket's project, a URL to itself. Both draw the
// label, else the target.
func refRow(p gen.Project, x gen.TicketRef) templates.RefRow {
	row := templates.RefRow{ID: x.ID, Kind: x.Kind, Title: x.Label, Anchor: x.Anchor}
	if row.Title == "" {
		row.Title = x.Target
	}
	if u, err := url.Parse(x.Target); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		row.External, row.Href = true, x.Target
		if x.Anchor != "" {
			row.Href += "#" + x.Anchor
		}
		return row
	}
	// The file view gives a document's headings doc- ids (markdown.RenderDoc).
	// ?ref= lets the file view say how the file stands against the
	// ticket's approval.
	row.Href = (&url.URL{Path: "/p/" + p.Key + "/files/" + x.Target, RawQuery: url.Values{"ref": {x.ID}}.Encode()}).String()
	if x.Anchor != "" {
		row.Href += "#doc-" + x.Anchor
	}
	return row
}

// RefDelete is POST /t/{ticket}/refs/{id}/delete.
func RefDelete(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		to := "/t/" + ticketKey(p, t.Number)
		if err := d.Core.RemoveRef(r.Context(), d.Actor.ID, t.ID, chi.URLParam(r, "id")); err != nil {
			if errors.Is(err, core.ErrNotFound) {
				redirectWithFlash(w, r, flash.Error, "That reference no longer exists.", to)
				return
			}
			serverError(w, r, d, err)
			return
		}
		redirectWithFlash(w, r, flash.Success, "Reference removed.", to+"#references")
	}
}

func sqlNull(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

var (
	bareNumberRe  = regexp.MustCompile(`^#?0*([1-9][0-9]{0,17})$`)
	partialKeyRe  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{0,9})-#?0*([0-9]{0,18})$`)
	maxTargetText = 80
)

// bareNumber is the ticket number in "12" or "#12", without leading zeros.
func bareNumber(s string) (string, bool) {
	m := bareNumberRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", false
	}
	return m[1], true
}

// LinkTargets answers the link box as it is typed (?to=): up to ten
// <option>s for a datalist. A number, with or without "#", matches this
// project's tickets by number; "KEY-" and a number, or part of one, matches
// that project's (when it names one); anything else matches titles in every project, this
// project's first. The ticket itself is never offered.
func LinkTargets(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		// Titles are stored in NFC; the query is put in NFC too.
		q := units.Clip(norm.NFC.String(strings.TrimSpace(r.URL.Query().Get("to"))), maxTargetText)
		arg := gen.ListLinkTargetsParams{HomeID: p.ID, SelfID: t.ID, Title: q}
		if n, ok := bareNumber(q); ok {
			arg.Key, arg.NumPrefix, arg.Title = p.Key, n, ""
		} else if m := partialKeyRe.FindStringSubmatch(q); m != nil {
			// A key-like query ("OTH-3") reads as a key only when it names
			// a project; otherwise ("UI-", "v2-3") it is title words.
			key := strings.ToUpper(m[1])
			if _, err := d.R.GetProjectByKey(r.Context(), key); err == nil {
				arg.Key, arg.NumPrefix, arg.Title = key, m[2], ""
			} else if !errors.Is(err, sql.ErrNoRows) {
				serverError(w, r, d, err)
				return
			}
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
				key := core.TicketKey{Project: row.ProjectKey, Number: row.Number}.String()
				opts = append(opts, templates.Option{Value: key, Label: key + " " + row.Title})
			}
		}
		render(w, r, d, http.StatusOK, templates.LinkTargetOptions(opts))
	}
}

// gitSpans is whether the ticket page draws git names as spans for the
// route after it to resolve (AA-R4): the project has a repo path and git
// can be used. It runs no git.
func gitSpans(d Deps, p gen.Project) bool { return p.RepoPath != "" && gitMissing(d) == "" }
