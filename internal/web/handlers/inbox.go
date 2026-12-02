package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

const (
	// lapseWindow is how far back Check reads lapsed claims (ruling T-R5).
	lapseWindow = 24 * time.Hour
	// rulingWindow is how far back Rulings agents made reads.
	rulingWindow = 7 * 24 * time.Hour
	inboxPath    = "/inbox"
)

// Inbox is /inbox (VAQ-172, ruling T-R5): the open questions and approvals
// to decide, the answers on hold (VAQ-222), the tickets in review, the
// claims that lapsed lately and the rulings agents made this week, across the projects not archived, then
// what was answered today. ?project=KEY and ?kind=approval|question narrow
// it (an unknown kind is all); a kind shows Decide and On hold alone.
func Inbox(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := inboxView(r.Context(), d, r.URL.Query())
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		render(w, r, d, http.StatusOK, templates.InboxPage(v))
	}
}

// inboxKinds are the kinds ?kind= takes.
var inboxKinds = []string{core.DecisionApproval, core.DecisionQuestion}

func inboxView(ctx context.Context, d Deps, q url.Values) (templates.InboxView, error) {
	var v templates.InboxView
	now := d.Now()
	project := strings.ToUpper(strings.TrimSpace(q.Get("project")))
	kind := q.Get("kind")
	if !slices.Contains(inboxKinds, kind) {
		kind = ""
	}
	decs, err := d.R.ListInboxDecisions(ctx)
	if err != nil {
		return v, err
	}
	review, err := d.R.ListInboxReview(ctx)
	if err != nil {
		return v, err
	}
	lapses, err := d.R.ListRecentLapses(ctx, timefmt.Format(now.Add(-lapseWindow)))
	if err != nil {
		return v, err
	}
	rulings, err := d.R.ListAgentRulings(ctx, timefmt.Format(now.Add(-rulingWindow)))
	if err != nil {
		return v, err
	}
	y, m, day := now.UTC().Date()
	answered, err := d.R.ListAnsweredSince(ctx, gen.ListAnsweredSinceParams{
		Owner: sql.NullString{String: d.Actor.ID, Valid: true},
		Since: sql.NullString{String: timefmt.Format(time.Date(y, m, day, 0, 0, 0, 0, time.UTC)), Valid: true},
	})
	if err != nil {
		return v, err
	}
	held, err := d.R.ListHeldDecisions(ctx)
	if err != nil {
		return v, err
	}
	all := slices.Concat(decs, held, rulings, answered)
	cards, err := decisionCards(ctx, d, all, inboxPath)
	if err != nil {
		return v, err
	}
	byID := make(map[string]templates.DecisionCardView, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}

	// The chips name every project with something waiting, before filters.
	waiting := map[string]bool{}
	for _, dec := range slices.Concat(decs, held, rulings) {
		waiting[byID[dec.ID].ProjectKey] = true
	}
	for _, t := range review {
		waiting[t.ProjectKey] = true
	}
	for _, l := range lapses {
		waiting[l.ProjectKey] = true
	}
	keys := make([]string, 0, len(waiting))
	for k := range waiting {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	href := func(p, k string) string {
		u := url.Values{}
		if p != "" {
			u.Set("project", p)
		}
		if k != "" {
			u.Set("kind", k)
		}
		if len(u) == 0 {
			return inboxPath
		}
		return inboxPath + "?" + u.Encode()
	}
	v.Self = href(project, kind)
	toggle := func(cur, val string) string {
		if cur == val {
			return ""
		}
		return val
	}
	v.Chips = append(v.Chips, templates.InboxChip{Label: "All", Href: inboxPath, On: project == "" && kind == ""})
	for _, k := range keys {
		v.Chips = append(v.Chips, templates.InboxChip{Label: k, Href: href(toggle(project, k), kind), On: project == k})
	}
	v.Chips = append(v.Chips,
		templates.InboxChip{Label: "Approvals", Href: href(project, toggle(kind, core.DecisionApproval)), On: kind == core.DecisionApproval},
		templates.InboxChip{Label: "Questions", Href: href(project, toggle(kind, core.DecisionQuestion)), On: kind == core.DecisionQuestion})

	in := func(key string) bool { return project == "" || key == project }
	for _, dec := range decs {
		if c := byID[dec.ID]; in(c.ProjectKey) && (kind == "" || dec.Kind == kind) {
			v.Decide = append(v.Decide, c)
		}
	}
	for _, dec := range held {
		if c := byID[dec.ID]; in(c.ProjectKey) && (kind == "" || dec.Kind == kind) {
			v.Held = append(v.Held, c)
		}
	}
	for _, dec := range answered {
		c := byID[dec.ID]
		if !in(c.ProjectKey) || (kind != "" && dec.Kind != kind) {
			continue
		}
		at, _ := timefmt.Parse(dec.AnsweredAt.String)
		v.Answered = append(v.Answered, templates.InboxAnswered{ID: dec.ID, ProjectKey: c.ProjectKey,
			Question: firstLine(dec.Question), Answer: dec.Answer, How: c.Answered, Ago: timefmt.Ago(at, now, nil)})
	}
	if kind != "" {
		return v, nil
	}
	for _, t := range review {
		if !in(t.ProjectKey) {
			continue
		}
		at, _ := timefmt.Parse(t.StatusChangedAt)
		v.Review = append(v.Review, templates.InboxReviewRow{Key: ticketKeyOf(t.ProjectKey, t.Number), Title: t.Title,
			MovedBy: t.MovedBy, Age: timefmt.Ago(at, now, nil), Priority: t.Priority})
	}
	for _, l := range lapses {
		if !in(l.ProjectKey) {
			continue
		}
		at, _ := timefmt.Parse(l.At)
		v.Check = append(v.Check, templates.InboxLapse{Seq: l.Seq, Agent: l.AgentName,
			Key: ticketKeyOf(l.ProjectKey, l.Number), Title: l.Title, Ago: timefmt.Ago(at, now, nil)})
	}
	for _, dec := range rulings {
		c := byID[dec.ID]
		if !in(c.ProjectKey) {
			continue
		}
		at, _ := timefmt.Parse(dec.AnsweredAt.String)
		v.Rulings = append(v.Rulings, templates.InboxRuling{Card: c, Question: firstLine(dec.Question), Ruled: dec.Answer,
			ProjectKey: c.ProjectKey, Agent: c.AskedBy, Ago: timefmt.Ago(at, now, nil)})
	}
	return v, nil
}

func ticketKeyOf(project string, n int64) string {
	return core.TicketKey{Project: project, Number: n}.String()
}

// firstLine is a decision's question as one line, for a folded row.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

// cardData is what cards need beyond their decisions, read in a batch.
type cardData struct {
	projects map[string]string    // id → key
	workflow map[string]bool      // project id → the workflow on
	actors   map[string]gen.Actor // id → actor
	tickets  map[string][]templates.TicketRef
	steps    map[string][]core.StepTicket        // decision id → the step's view of its tickets
	criteria map[string][]templates.CriteriaLine // merge approval id → its run's open criteria lines
}

// readCardData reads the projects, people and tickets decs name, and the
// step's view of those tickets (VAQ-222), in four queries however many.
func readCardData(ctx context.Context, d Deps, decs []gen.Decision) (cardData, error) {
	cd := cardData{projects: map[string]string{}, workflow: map[string]bool{}, actors: map[string]gen.Actor{},
		tickets: map[string][]templates.TicketRef{}, steps: map[string][]core.StepTicket{}, criteria: map[string][]templates.CriteriaLine{}}
	if len(decs) == 0 {
		return cd, nil
	}
	var ids, projectIDs, actorIDs []string
	for _, dec := range decs {
		ids = append(ids, dec.ID)
		projectIDs = append(projectIDs, dec.ProjectID)
		actorIDs = append(actorIDs, dec.AskedBy)
		for _, n := range []sql.NullString{dec.AnsweredBy, dec.RelayedBy} {
			if n.Valid {
				actorIDs = append(actorIDs, n.String)
			}
		}
	}
	ps, err := d.R.ListProjectKeysByIDs(ctx, distinct(projectIDs))
	if err != nil {
		return cd, err
	}
	for _, p := range ps {
		cd.projects[p.ID], cd.workflow[p.ID] = p.Key, p.Workflow == 1
	}
	if cd.steps, err = stepTicketsOf(ctx, d, decs, cd.workflow); err != nil {
		return cd, err
	}
	as, err := d.R.ListActorsByIDs(ctx, distinct(actorIDs))
	if err != nil {
		return cd, err
	}
	for _, a := range as {
		cd.actors[a.ID] = a
	}
	ks, err := d.R.ListDecisionTicketKeys(ctx, distinct(ids))
	if err != nil {
		return cd, err
	}
	for _, k := range ks {
		cd.tickets[k.DecisionID] = append(cd.tickets[k.DecisionID], templates.TicketRef{Key: ticketKeyOf(k.ProjectKey, k.Number), Title: k.Title})
	}
	if cd.criteria, err = mergeCriteria(ctx, d, decs); err != nil {
		return cd, err
	}
	return cd, nil
}

// isMergeAsk is whether dec is a merge approval naming its run.
func isMergeAsk(dec gen.Decision) bool {
	return dec.Kind == core.DecisionApproval && dec.Subject == "merge" && dec.RunID.Valid && dec.RunID.String != ""
}

// mergeCriteria is each merge approval's lines for its run's tickets with
// criteria open (VAQ-331), "VAQ-12: 2 of 5 acceptance criteria aren't
// met.", in the run's order: one read for all of decs, none when no merge
// approval is among them.
func mergeCriteria(ctx context.Context, d Deps, decs []gen.Decision) (map[string][]templates.CriteriaLine, error) {
	out := map[string][]templates.CriteriaLine{}
	var ids []string
	for _, dec := range decs {
		if isMergeAsk(dec) {
			ids = append(ids, dec.ID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.R.ListDecisionRunCriteria(ctx, distinct(ids))
	if err != nil {
		return nil, fmt.Errorf("merge criteria: %w", err)
	}
	for _, r := range rows {
		if r.MetOrWaived < r.Total {
			out[r.DecisionID] = append(out[r.DecisionID], templates.CriteriaLine{Key: ticketKeyOf(r.ProjectKey, r.Number), Text: openCriteriaWarning(r.Total-r.MetOrWaived, r.Total)})
		}
	}
	return out, nil
}

// decisionCards is each of decs as a card, in order, read in a fixed
// number of queries.
func decisionCards(ctx context.Context, d Deps, decs []gen.Decision, back string) ([]templates.DecisionCardView, error) {
	lk := newLinkSet(d, false)
	out, err := decisionCardsWith(ctx, d, decs, back, lk)
	if err != nil {
		return nil, err
	}
	_, err = lk.finish(ctx)
	return out, err
}

// decisionCardsWith registers each card's question with lk, which the
// caller finishes, so a page resolves its names in one batch (VAQ-226).
func decisionCardsWith(ctx context.Context, d Deps, decs []gen.Decision, back string, lk *linkSet) ([]templates.DecisionCardView, error) {
	cd, err := readCardData(ctx, d, decs)
	if err != nil {
		return nil, err
	}
	var plans []string
	for _, dec := range decs {
		if dec.Kind == core.DecisionApproval && dec.Subject == "plan" {
			plans = append(plans, dec.ID)
		}
	}
	asked, err := decisionsAsked(ctx, d, plans)
	if err != nil {
		return nil, err
	}
	out := make([]templates.DecisionCardView, 0, len(decs))
	for _, dec := range decs {
		c, err := buildCard(dec, asked[dec.ID], cd, back, d.Now())
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	for i := range out { // out is complete: its elements stay put
		lk.md(decs[i].Question, &out[i].Question)
	}
	return out, nil
}

// decisionCard is one decision as a card the owner answers in place, with
// what a plan approval asked (decisionsAsked); back is where its forms
// return without JavaScript.
func decisionCard(ctx context.Context, d Deps, dec gen.Decision, asked []api.DecisionAsked, back string) (templates.DecisionCardView, error) {
	cd, err := readCardData(ctx, d, []gen.Decision{dec})
	if err != nil {
		return templates.DecisionCardView{}, err
	}
	c, err := buildCard(dec, asked, cd, back, d.Now())
	if err != nil {
		return c, err
	}
	c.Question, err = renderMarkdown(ctx, d, dec.Question)
	return c, err
}

func buildCard(dec gen.Decision, asked []api.DecisionAsked, cd cardData, back string, now time.Time) (templates.DecisionCardView, error) {
	key, ok := cd.projects[dec.ProjectID]
	if !ok {
		return templates.DecisionCardView{}, fmt.Errorf("decision %s: no project %s: %w", dec.ID, dec.ProjectID, sql.ErrNoRows)
	}
	name := func(id string) string {
		if a, ok := cd.actors[id]; ok {
			return core.ActorName(a)
		}
		return ""
	}
	at, _ := timefmt.Parse(dec.AskedAt)
	c := templates.DecisionCardView{
		ID: dec.ID, Kind: dec.Kind, Subject: dec.Subject, ProjectKey: key, AskedBy: name(dec.AskedBy),
		Age: timefmt.Ago(at, now, nil), Tickets: cd.tickets[dec.ID], Back: back,
		Assumed: dec.State == "open" && dec.Basis == core.BasisAssumed,
	}
	var opts []core.Option
	if err := json.Unmarshal([]byte(dec.Options), &opts); err != nil {
		return c, fmt.Errorf("decision %s options: %w", dec.ID, err)
	}
	on, tickets := cd.workflow[dec.ProjectID], cd.steps[dec.ID]
	if dec.State == "open" {
		if st := core.StepFor(dec, on, "", tickets); st.Applies && len(opts) == 0 {
			c.Pair, c.StepLabel = true, st.Label
		}
	}
	for _, o := range opts {
		co := templates.CardOption{Label: o.Label, Tradeoff: o.Tradeoff, Recommended: dec.Recommended != "" && strings.EqualFold(o.Label, dec.Recommended)}
		if dec.State == "open" {
			if st := core.StepFor(dec, on, o.Label, tickets); st.Applies {
				co.Step, c.Pair = st.Label, true
			}
		}
		if co.Recommended {
			c.Options = append([]templates.CardOption{co}, c.Options...)
		} else {
			c.Options = append(c.Options, co)
		}
	}
	if dec.Kind == core.DecisionApproval && dec.Subject == "plan" {
		c.Covers = coversLine(asked)
		for _, a := range asked {
			if a.PlanRevision > 0 {
				c.PlanKey = a.Ticket
				break
			}
		}
	}
	if isMergeAsk(dec) {
		c.RunLine, c.RunHref = dec.RunID.String, "/p/"+key+"/runs/"+dec.RunID.String
		c.Criteria = cd.criteria[dec.ID]
		if dec.Head != "" {
			c.RunLine += " · at " + dec.Head[:min(7, len(dec.Head))]
		}
	}
	switch {
	case dec.State != "answered":
	case dec.Kind == core.DecisionRuling && dec.AnsweredBy.String == dec.AskedBy:
		c.Answered = c.AskedBy + " ruled " + dec.Answer + "."
	case dec.RelayedBy.Valid:
		c.Answered = "Relayed by " + name(dec.RelayedBy.String) + ": \"" + dec.RelayedWords + "\""
	default:
		c.Answered = "Answered directly by you"
	}
	if dec.State == "answered" && dec.Held == 1 {
		c.Held, c.Answer = true, dec.Answer
		c.GoLabel = core.StepFor(dec, on, dec.Answer, tickets).Label
		if t, err := timefmt.Parse(dec.AnsweredAt.String); err == nil {
			c.HeldAgo = heldSince(timefmt.Ago(t, now, nil))
		}
	}
	return c, nil
}

// heldSince is "Held 2 hours ago" from timefmt.Ago's words, which open
// with a capital only for "Just now" and "Yesterday".
func heldSince(ago string) string {
	switch ago {
	case "Just now", "Yesterday":
		ago = strings.ToLower(ago)
	}
	return "Held " + ago
}

// coversLine is what approving a plan approval covers, as asked: "Covers
// VAQ-1 (plan rev 2) and 3 sub-tickets as asked", a clause per ticket.
func coversLine(asked []api.DecisionAsked) string {
	if len(asked) == 0 {
		return ""
	}
	parts := make([]string, len(asked))
	for i, a := range asked {
		p := a.Ticket + " (no plan)"
		if a.PlanRevision > 0 {
			p = a.Ticket + " (plan rev " + strconv.FormatInt(a.PlanRevision, 10) + ")"
		}
		switch n := len(a.Children); n {
		case 0:
		case 1:
			p += " and 1 sub-ticket"
		default:
			p += " and " + strconv.Itoa(n) + " sub-tickets"
		}
		parts[i] = p
	}
	return "Covers " + strings.Join(parts, ", ") + " as asked"
}

// isLocalPath is whether s is a path on this site: it starts with one "/",
// holds no backslash, and no control character (a TAB makes
// "/\t/evil.example" a protocol-relative address to a browser).
func isLocalPath(s string) bool {
	return strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") && !strings.ContainsRune(s, '\\') &&
		strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}

// localBack is the form's back when it is a local path, else the inbox.
func localBack(r *http.Request) string {
	if b := r.PostFormValue("back"); isLocalPath(b) {
		return b
	}
	return inboxPath
}

// InboxAnswer is POST /inbox/{id}/answer: the owner's direct answer, an
// option (or written text) with an optional note. With htmx a taken
// answer is an empty card, which leaves the list, and the page's live
// parts refresh once it has gone (HX-Trigger-After-Settle vq:refresh on
// the body, which app.js runs through its busy rule, so a note typed in
// another card stays, and the answered card's own note holds nothing
// back); a refusal is the card
// again with core's sentence (Review Focus 2). Without htmx it returns to
// back with a toast.
//
// The pair (VAQ-222) is read from the form's shape: hold names the option
// to answer and hold (empty for a written answer); option with pair=1
// moves on; option without pair (a card drawn before the pair) holds
// where a step applies (ruling 1), else answers as before.
func InboxAnswer(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := chi.URLParam(r, "id")
		note := strings.TrimSpace(r.PostFormValue("note"))
		a := core.Answer{Option: r.PostFormValue("option"), Text: r.PostFormValue("text"), Note: note}
		if _, hold := r.PostForm["hold"]; hold {
			a.Option, a.Hold = r.PostFormValue("hold"), true
		} else if r.PostFormValue("pair") != "1" {
			dec, err := d.R.GetDecision(ctx, id)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				serverError(w, r, d, err)
				return
			}
			if err == nil && dec.State == "open" { // else core's refusal says why
				if a.Hold, err = answerHasStep(ctx, d, dec, a.Option); err != nil {
					serverError(w, r, d, err)
					return
				}
			}
		}
		_, err := d.Core.AnswerDecision(ctx, d.Actor.ID, id, a)
		done := "Answered."
		if a.Hold {
			done = heldToast
		}
		cardDone(w, r, d, err, done, note, false)
	}
}

// afterHeld is afterAnswer with the held notice, for an htmx card
// whose answer was held (VAQ-222).
const afterHeld = `{"vq:refresh":{"target":"body"},"vq:toast":{"message":"` + heldToast + `"}}`

// heldToast is what a held answer says without htmx (VAQ-222).
const heldToast = "Answered and held. Press Go when it should go ahead."

// InboxGo is POST /inbox/{id}/go: the owner's Go on a held answer
// (VAQ-222), taking its step now; answered as InboxAnswer answers, so
// the card leaves and the next takes the focus.
func InboxGo(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, err := d.Core.GoDecision(r.Context(), d.Actor.ID, chi.URLParam(r, "id"), core.Answer{})
		cardDone(w, r, d, err, "Resumed.", "", true)
	}
}

// InboxWithdraw is POST /inbox/{id}/withdraw: the owner withdraws an open
// question or approval, answered as InboxAnswer answers.
func InboxWithdraw(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := d.Core.WithdrawDecision(r.Context(), d.Actor.ID, chi.URLParam(r, "id"))
		cardDone(w, r, d, err, "Withdrawn.", "", false)
	}
}

// cardDone answers a card's form after its core call returned err. A
// refused Go (held) comes back as the short held card, whatever the
// decision is now, so its refusal shows where the Go was pressed.
func cardDone(w http.ResponseWriter, r *http.Request, d Deps, err error, done, note string, held bool) {
	back := localBack(r)
	hx := r.Header.Get("HX-Request") == "true"
	msg, refused := refusal(err)
	if err != nil && !refused {
		serverError(w, r, d, err)
		return
	}
	if !hx {
		if refused {
			redirectWithFlash(w, r, flash.Error, msg, back)
		} else {
			redirectWithFlash(w, r, flash.Success, done, back)
		}
		return
	}
	if !refused {
		if done == heldToast {
			w.Header().Set("HX-Trigger-After-Settle", afterHeld)
		} else {
			w.Header().Set("HX-Trigger-After-Settle", afterAnswer)
		}
		emptyCard(w)
		return
	}
	ctx := r.Context()
	dec, err := d.R.GetDecision(ctx, chi.URLParam(r, "id"))
	if errors.Is(err, sql.ErrNoRows) { // gone: the card leaves
		emptyCard(w)
		return
	}
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	var asked []api.DecisionAsked
	if dec.Kind == core.DecisionApproval && dec.Subject == "plan" {
		m, err := decisionsAsked(ctx, d, []string{dec.ID})
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		asked = m[dec.ID]
	}
	c, err := decisionCard(ctx, d, dec, asked, back)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	c.Error, c.Note = msg, note
	if held {
		c.Held, c.Answer = true, dec.Answer
	}
	renderPart(w, r, d, http.StatusOK, templates.DecisionCard(c))
}

// afterAnswer refreshes the page's live parts after a card's swap has
// settled. The target is the body: the form that asked is gone by then.
const afterAnswer = `{"vq:refresh":{"target":"body"}}`

// InboxCount is GET /inbox/count: the sidebar's Inbox count, its own
// live part (ruling T-R6's one query). A failed read draws it empty.
func InboxCount(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		n, err := d.R.CountInbox(ctx)
		if err != nil {
			if ctx.Err() == nil {
				d.Logger.WarnContext(ctx, "read inbox count", "err", err)
			}
			n = 0
		}
		renderPart(w, r, d, http.StatusOK, templates.InboxBadge(int(n)))
	}
}

// emptyCard answers a card that leaves the list.
func emptyCard(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
}

// refusal is core's refusal of err as one sentence for the person, and
// whether err was one (a *core.Invalid or core.ErrNotFound).
func refusal(err error) (string, bool) {
	var inv *core.Invalid
	switch {
	case errors.As(err, &inv):
		keys := make([]string, 0, len(inv.Fields))
		for k := range inv.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		msgs := make([]string, len(keys))
		for i, k := range keys {
			msgs[i] = inv.Fields[k]
		}
		return strings.Join(msgs, " "), true
	case errors.Is(err, core.ErrNotFound):
		return "That no longer exists.", true
	}
	return "", false
}

// DecisionLink is GET /decisions/{id} (the CLI's link, and what a decision
// id in a text links to, VAQ-226 AA-R6): an open decision's card in the
// inbox (Decide's), a held one's (On hold's), both #decision-{id}, an open
// assumption's on its project's trail (VAQ-345); an
// answered or withdrawn one is in Activity, where the answer, who gave it
// and the relayer's words are, filtered to its first ticket, else to the
// project's decisions. An id that isn't one, or isn't known, is the inbox.
func DecisionLink(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if !idgen.Valid(id) {
			http.Redirect(w, r, inboxPath, http.StatusFound)
			return
		}
		dec, err := d.R.GetDecision(r.Context(), id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			http.Redirect(w, r, inboxPath, http.StatusFound)
			return
		case err != nil:
			serverError(w, r, d, err)
			return
		}
		assumed := dec.State == "open" && dec.Basis == core.BasisAssumed
		if !assumed && (dec.State == "open" || (dec.State == "answered" && dec.Held == 1)) {
			http.Redirect(w, r, inboxPath+"#decision-"+id, http.StatusFound)
			return
		}
		ps, err := d.R.ListProjectKeysByIDs(r.Context(), []string{dec.ProjectID})
		if err != nil || len(ps) == 0 {
			if err != nil {
				serverError(w, r, d, err)
				return
			}
			http.Redirect(w, r, inboxPath, http.StatusFound)
			return
		}
		if assumed { // not in the inbox: on its project's trail
			http.Redirect(w, r, "/p/"+ps[0].Key+"/trail?kind=assumed#decision-"+id, http.StatusFound)
			return
		}
		to := "/p/" + ps[0].Key + "/activity?"
		ks, err := d.R.ListDecisionTicketKeys(r.Context(), []string{id})
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		if len(ks) > 0 {
			to += "ticket=" + ticketKeyOf(ks[0].ProjectKey, ks[0].Number) + "&"
		}
		http.Redirect(w, r, to+"kind=decisions", http.StatusFound)
	}
}

// TicketPlan is GET /t/{ticket}/plan: the ticket's plan as its page draws
// it, for a card's Show plan.
func TicketPlan(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, _, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		lk := newLinkSet(d, false)
		pv, err := planView(r, d, t.ID, d.Now(), lk)
		if err == nil {
			_, err = lk.finish(r.Context())
		}
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		renderPart(w, r, d, http.StatusOK, templates.PlanFragment(pv))
	}
}

// ticketDecisionCards is every held (VAQ-222) then open decision naming
// the ticket in its project now (a move leaves earlier ones in the old
// project, VAQ-195), newest first, as the inbox's cards with the ticket
// page as their back; then extra (the open plan approval readiness shows,
// which may name its epic instead), and goID's decision (the held
// approval readiness says to press Go on, maybe the epic's) when held,
// each when it isn't among them.
func ticketDecisionCards(ctx context.Context, d Deps, t gen.Ticket, extra *gen.Decision, goID, key string, lk *linkSet) ([]templates.DecisionCardView, error) {
	held, err := d.R.ListDecisions(ctx, gen.ListDecisionsParams{State: "answered", Held: 1, TicketID: t.ID, ProjectID: t.ProjectID, Lim: 50})
	if err != nil {
		return nil, err
	}
	has := func(decs []gen.Decision, id string) bool {
		return slices.ContainsFunc(decs, func(x gen.Decision) bool { return x.ID == id })
	}
	if goID != "" && !has(held, goID) {
		g, err := d.R.GetDecision(ctx, goID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil && g.State == "answered" && g.Held == 1 {
			held = append(held, g)
		}
	}
	decs, err := d.R.ListDecisions(ctx, gen.ListDecisionsParams{State: "open", TicketID: t.ID, ProjectID: t.ProjectID, Lim: 50})
	if err != nil {
		return nil, err
	}
	if extra != nil && !has(decs, extra.ID) {
		decs = append(decs, *extra)
	}
	return decisionCardsWith(ctx, d, slices.Concat(held, decs), "/t/"+key, lk)
}
