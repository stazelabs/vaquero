package handlers

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/units"
)

// decisionRequest is POST /api/v1/decisions' body. Answer is for a ruling
// only, which is recorded already answered by the caller.
type decisionRequest struct {
	Project        string               `json:"project"`
	Tickets        []string             `json:"tickets"`
	Run            string               `json:"run"`
	Runs           []string             `json:"runs"`
	Tag            string               `json:"tag"`
	Kind           string               `json:"kind"`
	Subject        string               `json:"subject"`
	Question       string               `json:"question"`
	Options        []api.DecisionOption `json:"options"`
	Recommended    string               `json:"recommended"`
	Recommendation string               `json:"recommendation"`
	Why            string               `json:"why"`
	Basis          string               `json:"basis"`
	Source         string               `json:"source"`
	Answer         *rulingAnswerRequest `json:"answer"`
}

type rulingAnswerRequest struct {
	Option string `json:"option"`
	Text   string `json:"text"`
	Note   string `json:"note"`
}

// projectByKey resolves a project named in a body or query; an unknown
// key is a field message.
func projectByKey(ctx context.Context, d Deps, n *names, field, key string) gen.Project {
	k := strings.ToUpper(strings.TrimSpace(key))
	if k == "" {
		n.fields[field] = "Name the project, by key."
		return gen.Project{}
	}
	p, err := d.R.GetProjectByKey(ctx, k)
	if errors.Is(err, sql.ErrNoRows) {
		n.fields[field] = "No project " + units.Clip(k, 80) + "."
		return p
	}
	n.lookup(err)
	return p
}

// APIDecisionCreate is POST /api/v1/decisions: asks a question or an
// approval as the caller, or records the caller's ruling with its answer.
// Answers 201 with the decision.
func APIDecisionCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in decisionRequest
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		ctx := r.Context()
		n := &names{ctx: ctx, d: d, fields: map[string]string{}}
		p := projectByKey(ctx, d, n, "project", in.Project)
		n.p = p
		var ids []string
		for _, key := range in.Tickets {
			if id := n.ticket("tickets", key); id != "" {
				ids = append(ids, id)
			}
		}
		if in.Answer != nil && strings.TrimSpace(in.Kind) != core.DecisionRuling {
			n.fields["answer"] = "Only a ruling is recorded with its answer; answer a question or an approval through /decisions/{id}/answer."
		}
		if n.fail(w, r) {
			return
		}
		opts := make([]core.Option, len(in.Options))
		for i, o := range in.Options {
			opts[i] = core.Option{Label: o.Label, Tradeoff: o.Tradeoff}
		}
		di := core.DecisionInput{
			ProjectID: p.ID, TicketIDs: ids, RunID: in.Run, Runs: in.Runs, Tag: in.Tag, Kind: strings.TrimSpace(in.Kind), Subject: in.Subject,
			Question: in.Question, Options: opts, Recommended: in.Recommended, Recommendation: in.Recommendation, Why: in.Why,
			Basis: in.Basis, Source: in.Source,
		}
		by := apiActor(r).ID
		var dec gen.Decision
		var err error
		if di.Kind == core.DecisionRuling {
			var a core.Answer
			if in.Answer != nil {
				a = core.Answer{Option: in.Answer.Option, Text: in.Answer.Text, Note: in.Answer.Note}
			}
			dec, err = d.Core.RecordRuling(ctx, by, di, a)
		} else {
			dec, err = d.Core.AskDecision(ctx, by, di)
		}
		if err != nil {
			apiFail(w, r, d, api.FromCore(err, nil), err)
			return
		}
		writeDecision(w, r, d, dec, http.StatusCreated)
	}
}

// APIDecisions is GET /api/v1/decisions: newest first, narrowed by
// project, state, kind, ticket (a key) and run (a name, with project); an
// unknown one is a 422.
func APIDecisions(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q := r.URL.Query()
		n := &names{ctx: ctx, d: d, fields: map[string]string{}}
		arg := gen.ListDecisionsParams{Lim: limitParam(r, 100, maxAPIList)}
		if key := q.Get("project"); key != "" {
			if p := projectByKey(ctx, d, n, "project", key); p.ID != "" {
				arg.ProjectID = p.ID
			}
		}
		if s := q.Get("state"); s != "" {
			// held is answered from the held column, not a stored state.
			switch {
			case s == "held":
				arg.Held = int64(1)
			case !slices.Contains(core.DecisionStates(), s):
				n.fields["state"] = "No state " + units.Clip(s, 80) + ". Use " + orList(append(core.DecisionStates(), "held")) + "."
				arg.State = s
			default:
				arg.State = s
			}
		}
		if k := q.Get("kind"); k != "" {
			if !slices.Contains(core.DecisionKinds(), k) {
				n.fields["kind"] = "No kind " + units.Clip(k, 80) + ". Use " + orList(core.DecisionKinds()) + "."
			}
			arg.Kind = k
		}
		if key := q.Get("ticket"); key != "" {
			if id := n.ticket("ticket", key); id != "" {
				arg.TicketID = id
			}
		}
		if name := q.Get("run"); name != "" {
			switch {
			case arg.ProjectID == nil:
				if q.Get("project") == "" {
					n.fields["project"] = "Give the project, with run."
				}
			default:
				run, err := core.ResolveRun(ctx, d.R, arg.ProjectID.(string), name)
				switch {
				case errors.Is(err, core.ErrNotFound):
					n.fields["run"] = "No run " + units.Clip(strings.ToLower(strings.TrimSpace(name)), 80) + " in " + strings.ToUpper(q.Get("project")) + "."
				case err != nil:
					apiFail(w, r, d, api.Internal(), err)
					return
				default:
					arg.Run = run.Name
				}
			}
		}
		if n.fail(w, r) {
			return
		}
		rows, err := d.R.ListDecisions(ctx, arg)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		out, err := decisionDTOs(ctx, d, rows)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, out)
	}
}

// apiDecision loads the {id} decision.
func apiDecision(w http.ResponseWriter, r *http.Request, d Deps) (gen.Decision, bool) {
	id := chi.URLParam(r, "id")
	dec, err := d.R.GetDecision(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		api.WriteFailure(w, api.NotFound("No decision "+units.Clip(id, 80)+"."))
		return dec, false
	}
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return dec, false
	}
	return dec, true
}

// APIDecision is GET /api/v1/decisions/{id}.
func APIDecision(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if dec, ok := apiDecision(w, r, d); ok {
			writeDecision(w, r, d, dec, http.StatusOK)
		}
	}
}

// APIDecisionAnswer is POST /api/v1/decisions/{id}/answer {option | text,
// note, words}. Only the owner answers. A request acting as an agent (the
// owner's token with Vaquero-Agent) relays the owner's answer, and must
// quote it in words; without the header the owner answers directly.
func APIDecisionAnswer(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dec, ok := apiDecision(w, r, d)
		if !ok {
			return
		}
		var in struct {
			Option string `json:"option"`
			Text   string `json:"text"`
			Note   string `json:"note"`
			Words  string `json:"words"`
			// MoveOn says whether the answer moves its step on (true) or
			// holds it for Go (false). Absent, it holds where the pair
			// applies (ruling 1): an agent that doesn't say never moves
			// things on by accident. Where no step applies, absent answers
			// plainly and false is refused.
			MoveOn *bool `json:"move_on"`
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		ctx := r.Context()
		a := core.Answer{Option: in.Option, Text: in.Text, Note: in.Note, Words: in.Words}
		owner, relayedBy, ok := answeringOwner(w, r, d)
		if !ok {
			return
		}
		a.RelayedBy = relayedBy
		if in.MoveOn != nil {
			a.Hold = !*in.MoveOn
		} else {
			applies, err := answerHasStep(ctx, d, dec, in.Option)
			if err != nil {
				apiFail(w, r, d, api.Internal(), err)
				return
			}
			a.Hold = applies
		}
		answered, err := d.Core.AnswerDecision(ctx, owner, dec.ID, a)
		if err != nil {
			apiFail(w, r, d, api.FromCore(err, nil), err)
			return
		}
		writeDecision(w, r, d, answered, http.StatusOK)
	}
}

// answeringOwner is who answers or resumes as the request's actor: the
// owner directly, or, for an agent, the owner with the agent as relayer.
func answeringOwner(w http.ResponseWriter, r *http.Request, d Deps) (owner, relayedBy string, ok bool) {
	actor := apiActor(r)
	if actor.Kind != "agent" {
		return actor.ID, "", true
	}
	o, err := d.R.GetActorByKindName(r.Context(), gen.GetActorByKindNameParams{Kind: "human", Name: core.OwnerName})
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return "", "", false
	}
	return o.ID, actor.ID, true
}

// answerHasStep says whether answering dec with option moves something on
// (core.StepFor), so an answer that doesn't say holds exactly where it
// could be held. An approval answered with anything but an option has no
// step.
func answerHasStep(ctx context.Context, d Deps, dec gen.Decision, option string) (bool, error) {
	if dec.Kind == core.DecisionApproval && strings.TrimSpace(option) == "" {
		return false, nil
	}
	p, err := d.R.GetProject(ctx, dec.ProjectID)
	if err != nil {
		return false, err
	}
	steps, err := decisionSteps(ctx, d, []gen.Decision{dec}, map[string]bool{p.ID: p.Workflow == 1}, option)
	if err != nil {
		return false, err
	}
	return steps[dec.ID].Applies, nil
}

// decisionSteps is each of decs' step as core.StepFor reads it, by id, in
// one read for all of them; workflow says which projects have it on. A
// ruling and a decision in a workflow-off project have none.
func decisionSteps(ctx context.Context, d Deps, decs []gen.Decision, workflow map[string]bool, option string) (map[string]core.Step, error) {
	out := map[string]core.Step{}
	tickets, err := stepTicketsOf(ctx, d, decs, workflow)
	if err != nil {
		return nil, err
	}
	for _, dec := range decs {
		if hasStep(dec, workflow) {
			out[dec.ID] = core.StepFor(dec, true, option, tickets[dec.ID])
		}
	}
	return out, nil
}

// hasStep says whether dec can have a step at all: not a ruling or an
// assumption, in a project with the workflow on.
func hasStep(dec gen.Decision, workflow map[string]bool) bool {
	return workflow[dec.ProjectID] && dec.Kind != core.DecisionRuling && dec.Basis != core.BasisAssumed
}

// stepTicketsOf is the step's view of the tickets each of decs names
// (core.StepTicket), by decision id, in one read for those that can have
// a step (hasStep) and none when no decision can.
func stepTicketsOf(ctx context.Context, d Deps, decs []gen.Decision, workflow map[string]bool) (map[string][]core.StepTicket, error) {
	tickets := map[string][]core.StepTicket{}
	var ids []string
	for _, dec := range decs {
		if hasStep(dec, workflow) {
			ids = append(ids, dec.ID)
		}
	}
	if len(ids) == 0 {
		return tickets, nil
	}
	rows, err := d.R.ListStepTickets(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		tickets[r.DecisionID] = append(tickets[r.DecisionID], core.StepTicket{ID: r.TicketID, Category: r.StatusCategory, OtherOpen: r.OtherOpen})
	}
	return tickets, nil
}

// APIDecisionGo is POST /api/v1/decisions/{id}/go {words}: the owner's Go
// on a held answer (VAQ-222), resuming its step. An agent relays it with
// the owner's words, as for an answer.
func APIDecisionGo(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dec, ok := apiDecision(w, r, d)
		if !ok {
			return
		}
		var in struct {
			Words string `json:"words"`
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		owner, relayedBy, ok := answeringOwner(w, r, d)
		if !ok {
			return
		}
		resumed, err := d.Core.GoDecision(r.Context(), owner, dec.ID, core.Answer{RelayedBy: relayedBy, Words: in.Words})
		if err != nil {
			apiFail(w, r, d, api.FromCore(err, nil), err)
			return
		}
		writeDecision(w, r, d, resumed, http.StatusOK)
	}
}

// APIDecisionWithdraw is POST /api/v1/decisions/{id}/withdraw: by who
// asked, or the owner, while the decision is open.
func APIDecisionWithdraw(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dec, ok := apiDecision(w, r, d)
		if !ok {
			return
		}
		if err := d.Core.WithdrawDecision(r.Context(), apiActor(r).ID, dec.ID); err != nil {
			apiFail(w, r, d, api.FromCore(err, nil), err)
			return
		}
		if dec, ok = apiDecision(w, r, d); ok {
			writeDecision(w, r, d, dec, http.StatusOK)
		}
	}
}

func writeDecision(w http.ResponseWriter, r *http.Request, d Deps, dec gen.Decision, status int) {
	out, err := decisionDTO(r.Context(), d, dec)
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return
	}
	api.WriteJSON(w, status, out)
}

// decisionDTO is dec as the API answers it, read through the reader pool.
func decisionDTO(ctx context.Context, d Deps, dec gen.Decision) (api.Decision, error) {
	out, err := decisionDTOs(ctx, d, []gen.Decision{dec})
	if err != nil {
		return api.Decision{}, err
	}
	return out[0], nil
}

// decisionDTOs is each of decs as the API answers it, in order, read
// through the reader pool in a fixed number of queries however many there
// are (VAQ-145): their projects, people, tickets, approvals, what the plan
// approvals asked, and the tickets those name, a read each.
func decisionDTOs(ctx context.Context, d Deps, decs []gen.Decision) ([]api.Decision, error) {
	out := make([]api.Decision, 0, len(decs))
	if len(decs) == 0 {
		return out, nil
	}
	ids := make([]string, len(decs))
	var projectIDs, actorIDs, planApprovals, releases []string
	for i, dec := range decs {
		ids[i] = dec.ID
		projectIDs = append(projectIDs, dec.ProjectID)
		actorIDs = append(actorIDs, dec.AskedBy)
		for _, n := range []sql.NullString{dec.AnsweredBy, dec.RelayedBy} {
			if n.Valid {
				actorIDs = append(actorIDs, n.String)
			}
		}
		if dec.Kind == core.DecisionApproval && dec.Subject == "plan" {
			planApprovals = append(planApprovals, dec.ID)
		}
		if dec.Kind == core.DecisionApproval && dec.Subject == "release" {
			releases = append(releases, dec.ID)
		}
	}
	projectRows, err := d.R.ListProjectKeysByIDs(ctx, distinct(projectIDs))
	if err != nil {
		return nil, err
	}
	projectKeys := map[string]string{}
	workflow := map[string]bool{}
	for _, p := range projectRows {
		projectKeys[p.ID], workflow[p.ID] = p.Key, p.Workflow == 1
	}
	steps, err := decisionSteps(ctx, d, decs, workflow, "")
	if err != nil {
		return nil, err
	}
	actorRows, err := d.R.ListActorsByIDs(ctx, distinct(actorIDs))
	if err != nil {
		return nil, err
	}
	actors := map[string]gen.Actor{}
	for _, a := range actorRows {
		actors[a.ID] = a
	}
	keyRows, err := d.R.ListDecisionTicketKeys(ctx, ids)
	if err != nil {
		return nil, err
	}
	keys := map[string][]string{}
	for _, k := range keyRows {
		keys[k.DecisionID] = append(keys[k.DecisionID], core.TicketKey{Project: k.ProjectKey, Number: k.Number}.String())
	}
	approvalRows, err := d.R.ListDecisionApprovals(ctx, ids)
	if err != nil {
		return nil, err
	}
	approvals := map[string][]api.DecisionApproval{}
	for _, a := range approvalRows {
		approvals[a.DecisionID] = append(approvals[a.DecisionID], api.DecisionApproval{
			Ticket: core.TicketKey{Project: a.ProjectKey, Number: a.Number}.String(), RequirementHash: a.RequirementHash, PlanRevision: a.PlanRevision, At: a.At,
		})
	}
	asked, err := decisionsAsked(ctx, d, planApprovals)
	if err != nil {
		return nil, err
	}
	// A release approval's runs, in one more read, only when the page has one.
	covered := map[string][]string{}
	if len(releases) > 0 {
		rows, err := d.R.ListReleaseRuns(ctx, releases)
		if err != nil {
			return nil, err
		}
		for _, rr := range rows {
			covered[rr.DecisionID] = append(covered[rr.DecisionID], rr.Name)
		}
	}
	for _, dec := range decs {
		key, ok := projectKeys[dec.ProjectID]
		if !ok {
			return nil, fmt.Errorf("decision %s: no project %s: %w", dec.ID, dec.ProjectID, sql.ErrNoRows)
		}
		name := func(id string) (string, error) {
			if id == "" {
				return "", nil
			}
			a, ok := actors[id]
			if !ok {
				return "", fmt.Errorf("decision %s: no actor %s: %w", dec.ID, id, sql.ErrNoRows)
			}
			return core.ActorName(a), nil
		}
		o := api.Decision{
			ID: dec.ID, Project: key, Tickets: []string{}, Run: dec.RunID.String, Kind: dec.Kind, Subject: dec.Subject,
			Question: dec.Question, Options: []api.DecisionOption{}, Recommended: dec.Recommended, Recommendation: dec.Recommendation, Why: dec.Why,
			Head: dec.Head, Tag: dec.Tag,
			State: dec.State, Answer: dec.Answer, Note: dec.AnswerNote, AnsweredAt: dec.AnsweredAt.String,
			Words: dec.RelayedWords, AskedAt: dec.AskedAt, Held: dec.Held == 1, Basis: dec.Basis, Source: dec.Source,
		}
		if st, ok := steps[dec.ID]; ok {
			o.Step = &api.DecisionStep{Applies: st.Applies, Label: st.Label}
		}
		if err := json.Unmarshal([]byte(dec.Options), &o.Options); err != nil {
			return nil, err
		}
		if dec.Kind == core.DecisionApproval {
			for _, opt := range o.Options {
				if strings.EqualFold(opt.Label, core.ApproveLabel) {
					o.Approves = opt.Label
				}
			}
		}
		for _, s := range []struct {
			into *string
			id   string
		}{{&o.AskedBy, dec.AskedBy}, {&o.AnsweredBy, dec.AnsweredBy.String}, {&o.RelayedBy, dec.RelayedBy.String}} {
			if *s.into, err = name(s.id); err != nil {
				return nil, err
			}
		}
		// An answer by the owner is direct or relayed; a ruling an agent
		// made is its own call, and is neither until the owner overrules it.
		if dec.AnsweredBy.Valid && core.IsOwner(actors[dec.AnsweredBy.String]) {
			o.Answered = "direct"
			if dec.RelayedBy.Valid {
				o.Answered = "relayed"
			}
		}
		o.Runs = covered[dec.ID]
		o.Tickets = append(o.Tickets, keys[dec.ID]...)
		o.Approvals = approvals[dec.ID]
		if dec.Kind == core.DecisionApproval && dec.Subject == "plan" {
			o.Asked = asked[dec.ID]
			if o.Asked == nil {
				o.Asked = []api.DecisionAsked{}
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// distinct is ids without repeats, in first-seen order.
func distinct(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// decisionsAsked is what each of the plan approvals decisionIDs asked
// about for each of its tickets, by decision id, in two reads however
// many: the pins, then the keys and titles they name.
func decisionsAsked(ctx context.Context, d Deps, decisionIDs []string) (map[string][]api.DecisionAsked, error) {
	out := map[string][]api.DecisionAsked{}
	if len(decisionIDs) == 0 {
		return out, nil
	}
	pins, err := d.R.ListDecisionsAsked(ctx, decisionIDs)
	if err != nil {
		return nil, err
	}
	children := make([][]core.PinnedChild, len(pins))
	var ids []string
	for i, p := range pins {
		if err := json.Unmarshal([]byte(p.Children), &children[i]); err != nil {
			return nil, err
		}
		if p.ParentID != "" {
			ids = append(ids, p.ParentID)
		}
		for _, c := range children[i] {
			ids = append(ids, c.ID)
		}
	}
	type brief struct {
		item   api.DecisionItem
		number int64
	}
	briefs := map[string]brief{}
	if len(ids) > 0 {
		rows, err := d.R.ListTicketBriefs(ctx, distinct(ids))
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			briefs[r.ID] = brief{api.DecisionItem{Key: core.TicketKey{Project: r.ProjectKey, Number: r.Number}.String(), Title: r.Title}, r.Number}
		}
	}
	for i, p := range pins {
		a := api.DecisionAsked{Ticket: core.TicketKey{Project: p.ProjectKey, Number: p.Number}.String(), PlanRevision: p.PlanRevision,
			Parent: briefs[p.ParentID].item.Key, Children: []api.DecisionItem{}}
		var kids []brief // in ticket number order (sub-tickets share the epic's project)
		for _, c := range children[i] {
			if b, ok := briefs[c.ID]; ok {
				kids = append(kids, b)
			}
		}
		slices.SortFunc(kids, func(x, y brief) int { return cmp.Compare(x.number, y.number) })
		for _, k := range kids {
			a.Children = append(a.Children, k.item)
		}
		out[p.DecisionID] = append(out[p.DecisionID], a)
	}
	return out, nil
}
