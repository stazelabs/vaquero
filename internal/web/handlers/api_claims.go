package handlers

import (
	"bufio"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
)

// readyLimit is how many tickets GET /api/v1/ready gives without a limit.
const readyLimit = 50

// priorityRank orders priorities urgent (1) to low (4), then none (0).
func priorityRank(p int64) int64 {
	if p == 0 {
		return 5
	}
	return p
}

// ReadyTickets is the ready queue: the ready tickets of project (every
// active project when nil), urgent to low then no priority, each in board
// order, at most limit. It is the board's ready rule, read from the board;
// in a project with the agent workflow on, the board's ready cards also
// passed readiness.Check (board.Card.Readiness), so each carries it.
func ReadyTickets(r *http.Request, d Deps, project *gen.Project, limit int64) ([]api.TicketSummary, error) {
	var projects []gen.Project
	if project != nil {
		projects = []gen.Project{*project}
	} else {
		rows, err := d.R.ListProjects(r.Context())
		if err != nil {
			return nil, err
		}
		for _, p := range rows {
			if !p.ArchivedAt.Valid {
				projects = append(projects, gen.Project{ID: p.ID, Key: p.Key, Name: p.Name, Workflow: p.Workflow})
			}
		}
	}
	type item struct {
		s     api.TicketSummary
		order int
	}
	var items []item
	for _, p := range projects {
		cols, _, err := board.LoadList(r.Context(), d.R, d.files(), p, apiActor(r), board.Filter{Priority: -1})
		if err != nil {
			return nil, err
		}
		for _, c := range cols {
			for _, k := range c.Cards {
				if k.Ready {
					items = append(items, item{summary(k, c.Status), len(items)})
				}
			}
		}
	}
	slices.SortStableFunc(items, func(a, b item) int {
		return cmp.Or(cmp.Compare(priorityRank(a.s.Priority), priorityRank(b.s.Priority)), cmp.Compare(a.order, b.order))
	})
	out := []api.TicketSummary{}
	for _, it := range items {
		if int64(len(out)) >= limit {
			break
		}
		out = append(out, it.s)
	}
	return out, nil
}

// planningWork says whether a readiness answer is work for a planner: the
// plan is missing or went stale. "Can't check its files" and an approval on
// hold are not, whatever their action says (VAQ-222, ruling 8).
func planningWork(r readiness.Readiness) bool {
	if r.Ready || len(r.Reasons) != 1 {
		return false
	}
	reason := r.Reasons[0]
	return reason == readiness.AskForApproval ||
		strings.HasPrefix(reason, "Changed since approval: ") ||
		strings.HasPrefix(reason, "Its epic changed since approval: ")
}

// PlanTickets is the needs-a-plan queue: the tickets to plan in the
// workflow-on projects (project, when given), oldest change first, at most
// limit. A todo whose readiness asks for a plan approval puts a ticket on
// the list: the epic named by its readiness, else itself, once however many
// todos name it. The ticket to plan must be unassigned and unclaimed, not
// done or cancelled, with no open plan approval and no open question
// naming it. Planning takes no claim. It reads in a fixed number of
// queries: the candidates, one readiness batch, their keys, the targets
// and their tags.
func PlanTickets(r *http.Request, d Deps, project *gen.Project, limit int64) ([]api.TicketSummary, error) {
	ctx := r.Context()
	var pid sql.NullString
	if project != nil {
		pid = sql.NullString{String: project.ID, Valid: true}
	}
	ids, err := d.R.ListPlanCandidates(ctx, pid)
	if err != nil {
		return nil, err
	}
	out := []api.TicketSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	all, err := readiness.CheckAll(ctx, d.R, d.files(), ids)
	if err != nil {
		return nil, err
	}
	rows, err := d.R.ListReadinessTickets(ctx, ids)
	if err != nil {
		return nil, err
	}
	// why[key] is the readiness that put the ticket to plan on the list.
	why := map[string]readiness.Readiness{}
	var keys []string
	for _, row := range rows {
		rd := all[row.ID]
		if !planningWork(rd) {
			continue
		}
		key := rd.Epic
		if key == "" {
			key = core.TicketKey{Project: row.ProjectKey, Number: row.Number}.String()
		}
		if _, seen := why[key]; !seen {
			why[key] = rd
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return out, nil
	}
	keysJSON, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	targets, err := d.R.ListPlanTargets(ctx, string(keysJSON))
	if err != nil {
		return nil, err
	}
	if int64(len(targets)) > limit {
		targets = targets[:limit]
	}
	tids := make([]string, len(targets))
	for i, t := range targets {
		tids[i] = t.ID
	}
	pairs, err := d.R.ListTagsForTickets(ctx, tids)
	if err != nil {
		return nil, err
	}
	tags := map[string][]string{}
	for _, g := range pairs {
		tags[g.TicketID] = append(tags[g.TicketID], g.Name)
	}
	for _, t := range targets {
		tg := tags[t.ID]
		if tg == nil {
			tg = []string{}
		}
		rd := why[t.TicketKey]
		out = append(out, api.TicketSummary{Key: t.TicketKey, Title: t.Title, Status: t.StatusName,
			Category: t.StatusCategory, Priority: t.Priority, Tags: tg, Version: t.Version,
			Tier: t.Tier, Readiness: apiReadiness(&rd)})
	}
	return out, nil
}

// APIReady is GET /api/v1/ready?project=KEY&limit=N&work=build|plan.
func APIReady(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var project *gen.Project
		if key := strings.TrimSpace(r.URL.Query().Get("project")); key != "" {
			p, err := d.R.GetProjectByKey(r.Context(), strings.ToUpper(key))
			if errors.Is(err, sql.ErrNoRows) {
				api.WriteFailure(w, api.Fail(http.StatusNotFound, "not_found", "No project "+strings.ToUpper(key)+"."))
				return
			}
			if err != nil {
				apiFail(w, r, d, api.Internal(), err)
				return
			}
			project = &p
		}
		limit := limitParam(r, readyLimit, maxAPIList)
		var out []api.TicketSummary
		var err error
		switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("work"))) {
		case "", "build":
			out, err = ReadyTickets(r, d, project, limit)
		case "plan":
			out, err = PlanTickets(r, d, project, limit)
		default:
			api.WriteFailure(w, api.Fail(http.StatusUnprocessableEntity, "invalid", "Use build or plan."))
			return
		}
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, out)
	}
}

// leaseBody is a claim or heartbeat request: {lease_minutes?}. The body may
// be empty.
type leaseBody struct {
	LeaseMinutes int64 `json:"lease_minutes"`
}

// decodeLease reads an optional leaseBody.
func decodeLease(w http.ResponseWriter, r *http.Request) (time.Duration, bool) {
	br := bufio.NewReader(r.Body)
	r.Body = struct {
		io.Reader
		io.Closer
	}{br, r.Body}
	if _, err := br.Peek(1); err != nil {
		return 0, true
	}
	var in leaseBody
	if f := api.Decode(r, &in); f != nil {
		api.WriteFailure(w, f)
		return 0, false
	}
	return time.Duration(in.LeaseMinutes) * time.Minute, true
}

// claimAction is POST /api/v1/tickets/{ticket}/claim, /heartbeat or
// /unclaim: op runs as the request's actor and the ticket is the answer,
// short with ?view=summary. A claim's answer also warns when the session
// it was made in shares its worktree or branch with another live session
// (sharedWarning).
func claimAction(d Deps, withLease bool, op func(r *http.Request, by, ticketID string, lease time.Duration) (gen.Ticket, error)) http.HandlerFunc {
	return claimActionWarning(d, withLease, op, false)
}

func claimActionWarning(d Deps, withLease bool, op func(r *http.Request, by, ticketID string, lease time.Duration) (gen.Ticket, error), warnShared bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		short, ok := viewParam(w, r)
		if !ok {
			return
		}
		t, p, ok := apiTicket(w, r, d)
		if !ok {
			return
		}
		var lease time.Duration
		if withLease {
			if lease, ok = decodeLease(w, r); !ok {
				return
			}
		}
		nt, err := op(r, apiActor(r).ID, t.ID, lease)
		if err != nil {
			apiCoreFail(w, r, d, p, err)
			return
		}
		more := ""
		if warnShared {
			more = sharedWarning(r, d)
		}
		writeTicketViewWarning(w, r, d, nt, p, http.StatusOK, short, more)
	}
}

// APIClaim is POST /api/v1/tickets/{ticket}/claim {lease_minutes?}.
func APIClaim(d Deps) http.HandlerFunc {
	return claimActionWarning(d, true, func(r *http.Request, by, id string, lease time.Duration) (gen.Ticket, error) {
		return d.Core.Claim(r.Context(), by, id, lease)
	}, true)
}

// sharedWarning is a claim's warning that its session shares the work: for
// each other live session in the request's session's worktree, or on its
// branch of the same repo (its twins left out), "{name} also works on
// branch {b} in {worktree}; ask the owner whether to continue.", joined
// with a space. "" outside a session, when none shares, or when a read
// fails (logged).
func sharedWarning(r *http.Request, d Deps) string {
	ctx := r.Context()
	id := core.OriginFrom(ctx).SessionID
	if id == "" {
		return ""
	}
	s, err := d.R.GetSession(ctx, id)
	if err != nil {
		d.Logger.DebugContext(ctx, "claim session", "err", err)
		return ""
	}
	if s.Worktree == "" && (s.Branch == "" || s.RepoRoot == "") {
		return ""
	}
	rows, err := d.R.ListSharingSessions(ctx, gen.ListSharingSessionsParams{
		LiveAfter: sessionLiveAfter(d), Worktree: s.Worktree, Branch: s.Branch, RepoRoot: s.RepoRoot,
	})
	if err != nil {
		d.Logger.DebugContext(ctx, "claim shared sessions", "err", err)
		return ""
	}
	var out []string
	for _, o := range rows {
		if o.ID == s.ID || s.HarnessPid > 0 && o.HarnessPid == s.HarnessPid {
			continue
		}
		out = append(out, sharedClaimLine(o.Name, o.Branch, o.Worktree))
	}
	return strings.Join(out, " ")
}

// sharedClaimLine says where a sharing session works, for a claim's
// warning.
func sharedClaimLine(name, branch, worktree string) string {
	const ask = "; ask the owner whether to continue."
	switch {
	case branch != "" && worktree != "":
		return name + " also works on branch " + branch + " in " + worktree + ask
	case branch != "":
		return name + " also works on branch " + branch + ask
	default:
		return name + " also works in " + worktree + ask
	}
}

// APIHeartbeat is POST /api/v1/tickets/{ticket}/heartbeat {lease_minutes?}.
func APIHeartbeat(d Deps) http.HandlerFunc {
	return claimAction(d, true, func(r *http.Request, by, id string, lease time.Duration) (gen.Ticket, error) {
		return d.Core.Heartbeat(r.Context(), by, id, lease)
	})
}

// APIUnclaim is POST /api/v1/tickets/{ticket}/unclaim (R-Q8).
func APIUnclaim(d Deps) http.HandlerFunc {
	return claimAction(d, false, func(r *http.Request, by, id string, _ time.Duration) (gen.Ticket, error) {
		return d.Core.Release(r.Context(), by, id)
	})
}
