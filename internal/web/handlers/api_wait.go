package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/units"
)

// Waiting (run Y, VAQ-231, ruling Y-R5): GET /api/v1/wait holds one
// request until the owner answers the decisions it names, a ticket is
// ready, or a decision the caller asked changes, for at most
// MaxWaitSeconds. vaquero wait repeats it; the MCP tool wait holds 45 s.

// MaxWaitSeconds is the longest one wait request holds, and its default.
const MaxWaitSeconds = 50

// maxWaitDecisions is how many decisions one wait names at most (a
// session's waiting_on holds as many).
const maxWaitDecisions = core.MaxSessionWaitingOn

// waitStillOpen is the note on an answer that isn't done.
const waitStillOpen = "Still open; call wait again."

// waitRequest is a wait's query, read and checked.
type waitRequest struct {
	decisions []string // upper case, in the order named, no repeats
	ticketID  string   // the ready ticket's id, "" for none
	forMe     bool
	since     int64
	hold      time.Duration
}

// APIWait is GET /api/v1/wait?decision=ID…&ready=TICKET&for_me=1&since=SEQ&timeout=S:
// answers api.WaitAnswer once every condition given holds, a named
// decision is withdrawn, timeout seconds (1 to 50, default 50) pass, or
// the server shuts down (then done is false, so the caller asks again).
// It checks at once, then again each time the newest event sequence
// rises, polled every Deps.StreamPoll. While it holds, the caller's
// session waits on a decision (no event); once the wait is over (done, or
// withdrawn) it waits on nothing again, unless something else changed
// what it waits on meanwhile. A wait that isn't over keeps the mark.
func APIWait(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		start, err := d.R.MaxEventSeq(ctx)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		in, f := readWait(r, d, start)
		if f != nil {
			api.WriteFailure(w, f)
			return
		}
		ans, end, f, err := checkWait(r, d, in, start)
		if f != nil {
			apiFail(w, r, d, f, err)
			return
		}
		s, inSession := ownSession(r, d)
		if end {
			if inSession {
				waitOver(r, d, s)
			}
			api.WriteJSON(w, http.StatusOK, ans)
			return
		}
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
		if inSession {
			waitingOn(r, d, s, in)
		}
		poll := d.StreamPoll
		if poll <= 0 {
			poll = time.Second
		}
		tick := time.NewTicker(poll)
		defer tick.Stop()
		limit := time.NewTimer(in.hold)
		defer limit.Stop()
		last := start
		for !end {
			select {
			case <-ctx.Done():
				return
			case <-d.Shutdown:
				end = true
				continue
			case <-limit.C:
				end = true
				continue
			case <-tick.C:
			}
			seq, err := d.R.MaxEventSeq(ctx)
			if err != nil {
				apiFail(w, r, d, api.Internal(), err)
				return
			}
			if seq == last {
				continue
			}
			last = seq
			if ans, end, f, err = checkWait(r, d, in, seq); f != nil {
				apiFail(w, r, d, f, err)
				return
			}
		}
		withdrawn := slices.ContainsFunc(ans.Decisions, func(dec api.Decision) bool { return dec.State == "withdrawn" })
		switch {
		case ans.Done || withdrawn:
			// The wait is over: the session waits on nothing again.
			if inSession {
				waitOver(r, d, s)
			}
		default:
			// Not done (the timeout, or Shutdown): the caller asks again,
			// so the session keeps waiting on the decision; a hook or the
			// session's lapse clears it if no one does. Nothing writes
			// during a drain.
			ans.Note = waitStillOpen
		}
		api.WriteJSON(w, http.StatusOK, ans)
	}
}

// readWait reads a wait's query; start is the newest sequence, since's
// default. An unknown decision or ticket is a 404, before any hold.
func readWait(r *http.Request, d Deps, start int64) (waitRequest, *api.Failure) {
	ctx := r.Context()
	q := r.URL.Query()
	in := waitRequest{since: start, hold: MaxWaitSeconds * time.Second}
	fields := map[string]string{}
	for _, id := range q["decision"] {
		id = strings.ToUpper(strings.TrimSpace(id))
		if !idgen.Valid(id) {
			return in, api.NotFound("No decision " + units.Clip(clipID(id), 80) + ".")
		}
		if !slices.Contains(in.decisions, id) {
			in.decisions = append(in.decisions, id)
		}
	}
	if len(in.decisions) > maxWaitDecisions {
		fields["decision"] = "Wait on at most " + strconv.Itoa(maxWaitDecisions) + " decisions."
	}
	switch ready := q["ready"]; {
	case len(ready) > 1:
		fields["ready"] = "Wait on one ticket at most."
	case len(ready) == 1 && strings.TrimSpace(ready[0]) != "":
		k, ok := core.ParseTicketKey(ready[0])
		if !ok {
			return in, api.NotFound("That isn't a ticket key.")
		}
		t, _, err := d.Core.ResolveTicket(ctx, d.R, k)
		if errors.Is(err, core.ErrNotFound) {
			return in, api.NotFound("No ticket " + k.String() + ".")
		}
		if err != nil {
			return in, api.Internal()
		}
		in.ticketID = t.ID
	}
	switch v := q.Get("for_me"); v {
	case "", "0", "false":
	case "1", "true":
		in.forMe = true
	default:
		fields["for_me"] = "Use 1 or leave it out."
	}
	if v := q.Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			fields["since"] = "Give an event sequence number."
		}
		in.since = n
	}
	if v := q.Get("timeout"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxWaitSeconds {
			fields["timeout"] = "Wait 1 to " + strconv.Itoa(MaxWaitSeconds) + " seconds."
		}
		in.hold = time.Duration(n) * time.Second
	}
	if len(fields) > 0 {
		return in, invalidFields(fields, "Some of the wait's settings aren't right.")
	}
	if len(in.decisions) == 0 && in.ticketID == "" && !in.forMe {
		return in, api.Fail(http.StatusUnprocessableEntity, "invalid", "Say what to wait for: decision, ready or for_me.")
	}
	if len(in.decisions) > 0 {
		rows, err := d.R.ListDecisionsByIDs(ctx, in.decisions)
		if err != nil {
			return in, api.Internal()
		}
		for _, id := range in.decisions {
			if !slices.ContainsFunc(rows, func(dec gen.Decision) bool { return dec.ID == id }) {
				return in, api.NotFound("No decision " + id + ".")
			}
		}
	}
	return in, nil
}

// checkWait reads where in stands as of event sequence seq: the answer,
// whether the wait ends (done, or a named decision withdrawn), or a
// failure with its cause.
func checkWait(r *http.Request, d Deps, in waitRequest, seq int64) (api.WaitAnswer, bool, *api.Failure, error) {
	ctx := r.Context()
	ans := api.WaitAnswer{Done: true, Seq: seq, Decisions: []api.Decision{}, Tickets: []api.WaitTicket{}, Changed: []api.Decision{}}
	var named []gen.Decision
	if len(in.decisions) > 0 {
		rows, err := d.R.ListDecisionsByIDs(ctx, in.decisions)
		if err != nil {
			return ans, false, api.Internal(), err
		}
		for _, id := range in.decisions {
			i := slices.IndexFunc(rows, func(dec gen.Decision) bool { return dec.ID == id })
			if i < 0 { // deleted with its project while held
				return ans, false, api.NotFound("No decision " + id + "."), nil
			}
			named = append(named, rows[i])
		}
	}
	var changed []gen.Decision
	if in.forMe {
		rows, err := d.R.ListDecisionsChangedFor(ctx, gen.ListDecisionsChangedForParams{AskedBy: apiActor(r).ID, Since: in.since})
		if err != nil {
			return ans, false, api.Internal(), err
		}
		changed = rows
		ans.Done = len(rows) > 0
	}
	withdrawn := false
	for _, dec := range named {
		ans.Done = ans.Done && dec.State != "open"
		withdrawn = withdrawn || dec.State == "withdrawn"
	}
	if in.ticketID != "" {
		wt, err := waitTicket(ctx, d, in.ticketID)
		if errors.Is(err, sql.ErrNoRows) {
			return ans, false, api.NotFound("That ticket no longer exists."), nil
		}
		if err != nil {
			return ans, false, api.Internal(), err
		}
		ans.Tickets = append(ans.Tickets, wt)
		ans.Done = ans.Done && wt.Ready
	}
	dtos, err := decisionDTOs(ctx, d, append(slices.Clip(named), changed...))
	if err != nil {
		return ans, false, api.Internal(), err
	}
	ans.Decisions = append(ans.Decisions, dtos[:len(named)]...)
	ans.Changed = append(ans.Changed, dtos[len(named):]...)
	return ans, ans.Done || withdrawn, nil, nil
}

// waitTicket is ticket id as the ready list reads it: the board's ready
// rule, and with the workflow on readiness too.
func waitTicket(ctx context.Context, d Deps, id string) (api.WaitTicket, error) {
	t, err := d.R.GetTicket(ctx, id)
	if err != nil {
		return api.WaitTicket{}, err
	}
	p, err := d.R.GetProject(ctx, t.ProjectID)
	if err != nil {
		return api.WaitTicket{}, err
	}
	out := api.WaitTicket{Key: ticketKey(p, t.Number)}
	rows, err := d.R.ListBoardTickets(ctx, gen.ListBoardTicketsParams{ProjectID: p.ID, TicketID: sqlNull(t.ID)})
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		out.Ready = row.Ready
	}
	if p.Workflow == 1 {
		gate, err := readiness.CheckAll(ctx, d.R, d.files(), []string{t.ID})
		if err != nil {
			return out, err
		}
		rd := gate[t.ID]
		out.Readiness = apiReadiness(&rd)
		out.Ready = out.Ready && rd.Ready
	}
	return out, nil
}

// waitingOn marks session s as waiting on a decision while a wait holds:
// on the decisions it names, and for for_me also on the open decisions the
// caller asked as it begins (ruling Z-R4), at most maxWaitDecisions in all.
// A wait on a ticket alone names none, so the session reads as working. It
// writes no event, and a refusal (the session ended meanwhile) is only
// logged.
func waitingOn(r *http.Request, d Deps, s sessionRef, in waitRequest) {
	ctx := r.Context()
	waiting, ids := core.WaitingDecision, slices.Clone(in.decisions)
	if ids == nil {
		ids = []string{}
	}
	if in.forMe && len(ids) < maxWaitDecisions {
		asked, err := d.R.ListOpenDecisionIDsAskedBy(ctx, gen.ListOpenDecisionIDsAskedByParams{AskedBy: apiActor(r).ID, Lim: maxWaitDecisions})
		if err != nil {
			d.Logger.DebugContext(ctx, "wait open decisions", "err", err)
		}
		for _, id := range asked {
			if len(ids) < maxWaitDecisions && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if _, err := d.Core.TouchSession(ctx, apiActor(r).ID, s.ID, core.SessionState{Waiting: &waiting, WaitingOn: &ids}); err != nil {
		d.Logger.DebugContext(ctx, "wait session touch", "err", err)
	}
}

// waitOver ends what a wait marked: when it is over (done, or a named
// decision withdrawn), session s waits on nothing again, but only if it
// still waits on a decision (a hook may have changed it since; a race with
// one is acceptable). A wait that times out, or ends with Shutdown, leaves
// the mark for the caller's next request, so the session doesn't flicker
// between repeats and nothing writes during a drain. No event; a refusal
// is only logged.
func waitOver(r *http.Request, d Deps, s sessionRef) {
	ctx := context.WithoutCancel(r.Context())
	now, err := d.R.GetSession(ctx, s.ID)
	if err != nil || now.Waiting != core.WaitingDecision {
		return
	}
	none, empty := "", []string{}
	if _, err := d.Core.TouchSession(ctx, apiActor(r).ID, s.ID, core.SessionState{Waiting: &none, WaitingOn: &empty}); err != nil {
		d.Logger.DebugContext(ctx, "wait session restore", "err", err)
	}
}
