package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/middleware"
)

// maxBulk is the most items one bulk call takes. The 1 MiB body limit
// still applies, so 100 long comments don't fit in one call.
const maxBulk = 100

// bulkItem is one ticket's work in a bulk call. Its actions run in the
// order bulkActions names them. Its version is checked before any of them
// runs, and again by its update.
type bulkItem struct {
	Key       string          `json:"key"`
	Version   int64           `json:"version"`
	Project   *string         `json:"project"`
	Claim     *leaseBody      `json:"claim"`
	Heartbeat *leaseBody      `json:"heartbeat"`
	Update    *ticketRequest  `json:"update"`
	Criteria  []bulkCriterion `json:"criteria"`
	Comment   *string         `json:"comment"`
	Move      *string         `json:"move"`
	Unclaim   bool            `json:"unclaim"`
}

// bulkActions is the fixed order an item's actions run in.
// A move to another project runs first, so the rest of the item names the
// new project's statuses and milestones.
var bulkActions = []string{"project", "claim", "heartbeat", "update", "criteria", "comment", "move", "unclaim"}

// actions are the item's actions, in bulkActions order.
func (it bulkItem) actions() []string {
	has := map[string]bool{"project": it.Project != nil, "claim": it.Claim != nil, "heartbeat": it.Heartbeat != nil, "update": it.Update != nil, "criteria": len(it.Criteria) > 0, "comment": it.Comment != nil,
		"move": it.Move != nil, "unclaim": it.Unclaim}
	var out []string
	for _, a := range bulkActions {
		if has[a] {
			out = append(out, a)
		}
	}
	return out
}

// checkBulk names what keeps the call from running as sent, by field.
func checkBulk(items []bulkItem) map[string]string {
	fields := map[string]string{}
	switch {
	case len(items) == 0:
		fields["items"] = "Send at least one item."
	case len(items) > maxBulk:
		fields["items"] = fmt.Sprintf("Send at most %d items at a time.", maxBulk)
	}
	if len(fields) > 0 {
		return fields
	}
	for i, it := range items {
		at, n := fmt.Sprintf("items[%d]", i), i+1
		if strings.TrimSpace(it.Key) == "" {
			fields[at+".key"] = fmt.Sprintf("Item %d has no key.", n)
		}
		if len(it.actions()) == 0 {
			fields[at] = fmt.Sprintf("Item %d has nothing to do. Give it a project, claim, heartbeat, update, criteria, comment, move or unclaim.", n)
		}
		for j, c := range it.Criteria {
			if strings.TrimSpace(c.Criterion) == "" {
				fields[fmt.Sprintf("%s.criteria[%d].criterion", at, j)] = fmt.Sprintf("Name item %d's criterion, like AC-3.", n)
			}
		}
		if it.Version != 0 && it.Update == nil {
			fields[at+".version"] = fmt.Sprintf("Item %d has a version but no update to check it against.", n)
		}
		if it.Update != nil && it.Update.Version != 0 {
			fields[at+".update.version"] = fmt.Sprintf("Put item %d's version on the item, not in its update.", n)
		}
		if it.Claim != nil && it.Heartbeat != nil {
			fields[at+".heartbeat"] = fmt.Sprintf("Item %d can claim or renew, not both.", n)
		}
		if it.Project != nil && strings.TrimSpace(*it.Project) == "" {
			fields[at+".project"] = fmt.Sprintf("Name the project to move item %d to.", n)
		}
		if it.Move != nil && strings.TrimSpace(*it.Move) == "" {
			fields[at+".move"] = fmt.Sprintf("Name the status to move item %d to.", n)
		}
	}
	return fields
}

// APITicketsBulk is POST /api/v1/tickets/bulk {items: [{key, version?,
// project?, claim?, heartbeat?, update?, criteria?, comment?, move?,
// unclaim?}]}: up to 100
// items, each run on its own, in request order, as the request's actor.
// Each action is the same core operation its own endpoint makes, with its
// own transaction and event (a heartbeat has none, as on its endpoint);
// the call itself writes nothing. Within an item the actions run project
// (a move to another project, by key: the ticket and its sub-tickets, as
// POST /tickets/{ticket}/move-to; its own project is nothing to do), claim,
// heartbeat, update, criteria (each {criterion, state, evidence, note}, as
// POST /tickets/{ticket}/criteria/{n} takes it, one core change each),
// comment, move, unclaim, and the first failure skips
// the rest of that item. A key may appear more than once; its items run in
// order. A call that can't run as sent (no items, more than 100, an item
// with no key or nothing to do) is a 422 and runs nothing. When the
// request ends early (the client left, the server is stopping), the item
// it ends in and those not yet run are reported as cancelled, with the
// actions that didn't run in skipped.
func APITicketsBulk(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Items []bulkItem `json:"items"`
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		if fields := checkBulk(in.Items); len(fields) > 0 {
			api.WriteFailure(w, invalidFields(fields, "Some items can't be run as sent."))
			return
		}
		api.WriteJSON(w, http.StatusOK, api.BulkAnswer{Items: runBulk(r.Context(), d, apiActor(r), in.Items)})
	}
}

// runBulk runs checked items one after another as actor and reports each
// (AB-R12): the body of POST /api/v1/tickets/bulk after its checks, which
// the web's bulk bar runs too. A call that ends early reports the item it
// ended in and those after as cancelled.
func runBulk(ctx context.Context, d Deps, actor gen.Actor, items []bulkItem) []api.BulkResult {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make([]api.BulkResult, len(items))
	ran := 0
	for i, it := range items {
		bulkStep(i, "", cancel)
		if ctx.Err() != nil {
			break
		}
		out[i] = runBulkItem(ctx, d, actor, i, it, cancel)
		ran = i + 1
		if ctx.Err() != nil {
			break
		}
	}
	for j := ran; j < len(items) && ctx.Err() != nil; j++ {
		out[j] = api.BulkResult{Key: strings.TrimSpace(items[j].Key), Skipped: items[j].actions(), Error: bulkCancelled()}
	}
	if n := countCancelled(out); n > 0 {
		d.Logger.WarnContext(ctx, "api bulk cancelled", "err", ctx.Err(), "items", n,
			"request_id", middleware.GetRequestID(ctx))
	}
	return out
}

// lateReadTimeout bounds the one read an item makes after its request
// ended (the name of the ticket's status).
const lateReadTimeout = 2 * time.Second

// bulkStep runs before item i and before each of its actions (action ""
// for the item itself). It is a test hook: it can end the request with
// cancel, or change the ticket from outside, at that point.
var bulkStep = func(_ int, _ string, _ context.CancelFunc) {}

// countCancelled is how many results the request's end cut short.
func countCancelled(results []api.BulkResult) int {
	n := 0
	for _, res := range results {
		if res.Error != nil && res.Error.Code == "cancelled" {
			n++
		}
	}
	return n
}

// bulkCancelled is the result's error for an item the request ended in or
// before: the actions in skipped didn't run.
func bulkCancelled() *api.Failure {
	return api.Fail(http.StatusServiceUnavailable, "cancelled", "The request ended before this item finished; the actions in skipped didn't run.")
}

// runBulkItem runs item i's actions and reports how it went.
func runBulkItem(ctx context.Context, d Deps, actor gen.Actor, i int, it bulkItem, cancel context.CancelFunc) api.BulkResult {
	todo := it.actions()
	res := api.BulkResult{Key: strings.TrimSpace(it.Key)}
	fail := func(f *api.Failure, cause error, skipped []string) api.BulkResult {
		if f.Status >= 500 && cause != nil {
			d.Logger.ErrorContext(ctx, "api bulk item", "err", cause, "key", res.Key,
				"request_id", middleware.GetRequestID(ctx))
		}
		res.Error = f
		if len(skipped) > 0 {
			res.Skipped = skipped
		}
		return res
	}
	k, ok := core.ParseTicketKey(it.Key)
	if !ok {
		return fail(api.NotFound("That isn't a ticket key."), nil, todo)
	}
	res.Key = k.String()
	t, p, err := d.Core.ResolveTicket(ctx, d.R, k)
	if err == nil {
		res.Key = ticketKey(p, t.Number) // an old key answers for the new one
	}
	if errors.Is(err, core.ErrNotFound) {
		return fail(api.NotFound("No ticket "+k.String()+"."), nil, todo)
	}
	if err != nil && ctx.Err() != nil {
		res.Error, res.Skipped = bulkCancelled(), todo
		return res
	}
	if err != nil {
		return fail(api.Internal(), err, todo)
	}
	// A stale version stops the item before anything runs.
	if it.Version != 0 && t.Version != it.Version {
		fail(api.FromCore(&core.Conflict{Key: res.Key}, nil), nil, todo)
		todo = nil
	}
	by := actor.ID
	// held: the caller holds a live claim on the ticket, from before the
	// item or from its claim. ended: this item's update or move ended that
	// claim (a finishing move, a reassignment), so its unclaim has nothing
	// left to do. A claim ended any other way gets the normal unclaim.
	held := t.ClaimedBy.Valid && t.ClaimedBy.String == by && t.ClaimExpiresAt.String > timefmt.Format(d.Now())
	ended := false
	cur := t
	// The update checks the version again, atomically. A claim first bumps
	// it by one, so the update checks the claim's version, provided the
	// claim found the ticket at the caller's version (another writer may
	// have got in between).
	version := it.Version
	var failed *api.Failure
	var cause error
	// moved: a move or a status update ran, so the answer warns about open
	// criteria.
	moved := false
	// after notes a ticket an update or move returned.
	after := func(nt gen.Ticket) {
		cur = nt
		if held && !nt.ClaimedBy.Valid {
			ended = true
		}
	}
	for a, act := range todo {
		bulkStep(i, act, cancel)
		var nt gen.Ticket
		switch act {
		case "project":
			to, f, terr := moveTarget(ctx, d, *it.Project)
			if failed, cause = f, terr; failed == nil && to.ID != cur.ProjectID {
				if nt, err = d.Core.MoveTicketToProject(ctx, by, t.ID, to.ID, version); err == nil {
					cur, p, res.Key = nt, to, ticketKey(to, nt.Number)
					if version != 0 && nt.Version == version+1 {
						version = nt.Version
					}
				}
			}
		case "claim":
			nt, err = d.Core.Claim(ctx, by, t.ID, time.Duration(it.Claim.LeaseMinutes)*time.Minute)
			if err == nil {
				cur, held = nt, true
				if version != 0 && nt.Version == version+1 {
					version = nt.Version
				}
			}
		case "heartbeat":
			if nt, err = d.Core.Heartbeat(ctx, by, t.ID, time.Duration(it.Heartbeat.LeaseMinutes)*time.Minute); err == nil {
				cur = nt
			}
		case "update":
			n := &names{ctx: ctx, d: d, p: p, fields: map[string]string{}}
			pt := it.Update.patch(n)
			if failed, cause = n.failure(), n.err; failed == nil {
				prev := cur.StatusID
				if nt, err = d.Core.PatchTicket(ctx, by, t.ID, pt, version); err == nil {
					after(nt)
					// A status change is a move too (as PATCH warns).
					moved = moved || nt.StatusID != prev
				}
			}
		case "criteria":
			for _, c := range it.Criteria {
				if _, failed, cause = setCriterion(ctx, d, by, t, res.Key, c.Criterion, c.criterionChange); failed != nil {
					break
				}
			}
		case "comment":
			_, err = d.Core.AddComment(ctx, by, t.ID, *it.Comment)
		case "move":
			n := &names{ctx: ctx, d: d, p: p, fields: map[string]string{}}
			status := n.status(*it.Move)
			// A move to the status the ticket has is nothing to do: no
			// reorder, so a retried sweep leaves the columns alone.
			if failed, cause = n.failure(), n.err; failed == nil && status != cur.StatusID {
				if nt, err = d.Core.MoveTicket(ctx, by, t.ID, status, "", ""); err == nil {
					after(nt)
					moved = true
				}
			}
		case "unclaim":
			if !held || !ended {
				if nt, err = d.Core.Release(ctx, by, t.ID); err == nil {
					cur = nt
				}
			}
		}
		if (err != nil || failed != nil) && ctx.Err() != nil {
			res.Error, res.Skipped = bulkCancelled(), todo[a:]
			return res
		}
		if err != nil {
			failed, cause = api.FromCore(err, nil), err
		}
		if failed != nil {
			fail(failed, cause, todo[a+1:])
			break
		}
	}
	if ctx.Err() != nil {
		// The request ended after the item's last action: it ran, but the
		// ticket isn't read again. Its version is the one the last action
		// that returned the ticket left (a comment leaves it alone), and
		// its status that ticket's, named by one read the ended request
		// doesn't stop.
		res.OK = res.Error == nil
		res.Version = cur.Version
		sctx, done := context.WithTimeout(context.WithoutCancel(ctx), lateReadTimeout)
		defer done()
		if st, err := d.R.GetStatus(sctx, cur.StatusID); err == nil {
			res.Status = st.Name
		} else {
			d.Logger.WarnContext(ctx, "api bulk item status", "err", err, "key", res.Key, "request_id", middleware.GetRequestID(ctx))
		}
		return res
	}
	// The ticket as the item left it.
	b, err := ticketBriefFor(ctx, d, actor.ID, t, p)
	if err != nil {
		d.Logger.ErrorContext(ctx, "api bulk item", "err", err, "key", res.Key, "request_id", middleware.GetRequestID(ctx))
		if res.Error == nil {
			res.Error = api.Internal()
		}
		return res
	}
	res.Status, res.Version, res.OK, res.Warning = b.Status, b.Version, res.Error == nil, b.Warning
	if moved {
		warn, err := moveCriteriaWarning(ctx, d, cur)
		if err != nil {
			d.Logger.ErrorContext(ctx, "api bulk item warning", "err", err, "key", res.Key, "request_id", middleware.GetRequestID(ctx))
		}
		res.Warning = strings.TrimSpace(res.Warning + " " + warn)
	}
	return res
}
