package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// Event kinds. Payloads, all JSON objects:
//
//   - project.created: {"key", "name"}. milestone.created: {"name"}.
//     status.created: {"name", "category"}. ticket.created:
//     TicketCreatedPayload ({"title", "attachments"?}), attachments the
//     draft's files the creation attached ([{"id", "name"}], VAQ-6).
//   - *.updated: {"changes": {field: {"from", "to"}}}, only changed fields;
//     ticket tags are sorted name lists. milestone.updated also carries
//     {"name"}; a project key change is project.updated with a "key" change.
//     A ticket.updated that changes the body also carries "body_before" and
//     "body_after" (the whole text, from 0.1.5 on), or "body_too_long": true
//     when either side is over BodyHistoryMax bytes. One that added,
//     removed or reset acceptance criteria to open carries "criteria":
//     {"added", "removed", "reset"}, each a list of numbers (VAQ-331).
//   - criterion.updated: CriterionPayload ({"number", "state", "evidence":
//     [{"kind", "target"}], "note"?}), a criterion's state change through
//     SetCriterion, on its ticket. A criterion removed from the text has no
//     event of its own: its description save's ticket.updated says so.
//   - project.archived, project.restored, milestone.closed,
//     milestone.reopened: {}.
//   - status.moved: {"name", "from": position, "to": position}.
//   - ticket.reordered: {"status": name}, a move within one column.
//   - status.deleted: {"name"}.
//   - project.deleted: {"key", "name"}, with no project id (it is gone).
//   - comment.*: {"comment_id"}.
//   - work.logged: {"entry_id"}, a work log entry (VAQ-182).
//   - attachment.added, attachment.deleted: {"attachment_id", "name"}.
//   - link.*: {"link_id", "kind", "to": "VAQ-7", "to_id"}, the
//     target ticket by id (migration 0008 gave older events theirs where
//     it could be known; a ticket's history matches link events by to_id).
//   - project.linked, project.unlinked: {"link_id", "kind", "to": "OTH",
//     "to_id"}, on the link's from project: kind is "depends on" or
//     "relates", to the other project's key then and to_id its id.
//   - actor.created: {"kind", "name"}.
//   - actor.updated: {"changes": {"display_name": {"from", "to"}}} or
//     {"changes": {"avatar": {"from", "to"}}}, the avatar by etag (null for
//     none); the event's actor is the owner, whose profile it is (VAQ-149).
//   - token.created, token.revoked: {"name", "prefix"}.
//   - ticket.claimed: ClaimPayload. ticket.released: {}.
//   - ticket.claim_lapsed: {"status"}, the status the ticket was left in;
//     its actor is the claimant whose lease ran out.
//   - tag.renamed, tag.merged: {"from", "to", "tickets", "ticket_ids"};
//     tag.deleted: {"name", "tickets", "ticket_ids"}: TagPayload, a project
//     event (no ticket); ticket_ids names the project's tickets whose tags
//     changed, tickets how many.
//   - plan.created, plan.revised: PlanPayload, the plan's revision only;
//     the text stays in plans and plan_revisions, never in an event.
//   - brief.created, brief.revised: BriefPayload, the brief's revision
//     only, a project event (VAQ-344); the text stays in briefs and
//     brief_revisions.
//   - decision.asked, decision.ruled, decision.answered,
//     decision.withdrawn: DecisionPayload. The event's ticket is the
//     decision's one ticket; a decision naming several (a group approval)
//     or none is a project event, ticket_ids naming them. A group answer is
//     one event, however many approval rows it writes.
//     decision.resumed is a held answer's Go (VAQ-222). held is the
//     answer's hold (false on resumed: the hold is cleared); moved
//     ({"ticket_id", "from_status", "to_status"}, MovedTicket) the tickets
//     an answer or a Go moved on to Todo, written in the same transaction
//     with no event of their own, only tickets still in the decision's
//     project; words a relayed Go's quote of the owner, cut to 200. A
//     merge approval's decision.asked moves the run's backlog, todo and
//     in-progress tickets to In review the same way (W-R13).
//   - ticket.moved: {"from": "VAQ-7", "to": "OTH-3", "from_project",
//     "from_project_id", "to_project", "changes"?, "sub_tickets",
//     "ticket_ids", "open_decisions"?}, on the moved ticket in its new
//     project. changes holds the status and milestone when the move changed
//     their names; sub_tickets the sub-tickets that moved along
//     (MovedSubTicket), ticket_ids their ids (their histories find the move
//     through it); open_decisions how many open decisions naming them stay
//     in the old project, left out when none do.
//   - session.started, session.ended, session.lapsed: SessionPayload
//     ({"session_id", "name", "branch"?, "worktree"?}), by the session's
//     actor (an end by the owner is the owner's), a project event when the
//     session has a project, else on no project. A lapse is its actor's,
//     one event per session (run Y, ruling Y-R4).
//   - run.created, run.updated, run.removed, run.merged: RunPayload, a
//     project event by the run's project (VAQ-137). ticket_ids names the
//     run's tickets on created, removed and merged, and the tickets added
//     or removed on updated (their histories find it through it); branch
//     is the run's branch on created and the new one on an updated that
//     changes it; added and removed the tickets an update added and
//     removed; moved (MovedTicket) the tickets the operation moved on
//     (joining moves backlog and todo to In progress, W-R13; merged moves
//     the rest to Done, W-R14); head the merged commit on run.merged.
//   - audit.recorded: AuditPayload ({"audit_id", "kind", "commit"?,
//     "tickets", "ticket_ids"}), a project event by whoever recorded it
//     (VAQ-105, AC-R7). tickets are the filed tickets' keys as recorded,
//     ticket_ids their ids (their histories find it through it).
//   - view.created, view.updated, view.deleted: ViewPayload ({"view_id",
//     "name", "changes"?}), on no project and no ticket, by the view's
//     actor (VAQ-178, AB-R8). changes is {"name"?: [old, new], "query"?:
//     true}; name is the view's name after the change.
//
// Every successful operation appends exactly one event, with two
// exceptions that are signs of life, not changes (a busy agent would
// otherwise fill the history): Heartbeat, which only extends a lease, and
// TouchSession, which only says a session is alive and what it waits on
// or does. ExpireClaims and ExpireSessions write one event per claim or
// session they end. The pending attachments' writes (AddPendingAttachment,
// MoveDraft, DeleteStalePending, VAQ-6) write none either, by the owner's ruling: a
// draft's file is not tracker history until CreateTicket attaches it, and
// that creation's ticket.created names it.
const (
	EvProjectCreated    = "project.created"
	EvProjectUpdated    = "project.updated"
	EvProjectArchived   = "project.archived"
	EvProjectRestored   = "project.restored"
	EvProjectDeleted    = "project.deleted"
	EvProjectLinked     = "project.linked"
	EvProjectUnlinked   = "project.unlinked"
	EvStatusCreated     = "status.created"
	EvStatusUpdated     = "status.updated"
	EvStatusMoved       = "status.moved"
	EvStatusDeleted     = "status.deleted"
	EvMilestoneCreated  = "milestone.created"
	EvMilestoneUpdated  = "milestone.updated"
	EvMilestoneClosed   = "milestone.closed"
	EvMilestoneReopened = "milestone.reopened"
	EvTicketCreated     = "ticket.created"
	EvTicketUpdated     = "ticket.updated"
	EvTicketReordered   = "ticket.reordered"
	EvCriterionUpdated  = "criterion.updated"
	EvCommentCreated    = "comment.created"
	EvCommentUpdated    = "comment.updated"
	EvCommentDeleted    = "comment.deleted"
	EvWorkLogged        = "work.logged"
	EvAttachmentAdded   = "attachment.added"
	EvAttachmentDeleted = "attachment.deleted"
	EvLinkCreated       = "link.created"
	EvLinkDeleted       = "link.deleted"
	EvActorCreated      = "actor.created"
	EvActorUpdated      = "actor.updated"
	EvTokenCreated      = "token.created"
	EvTokenRevoked      = "token.revoked"
	EvTicketClaimed     = "ticket.claimed"
	EvTicketReleased    = "ticket.released"
	EvClaimLapsed       = "ticket.claim_lapsed"
	EvTagRenamed        = "tag.renamed"
	EvTagMerged         = "tag.merged"
	EvTagDeleted        = "tag.deleted"
	EvPlanCreated       = "plan.created"
	EvPlanRevised       = "plan.revised"
	EvBriefCreated      = "brief.created"
	EvBriefRevised      = "brief.revised"
	EvDecisionAsked     = "decision.asked"
	EvDecisionRuled     = "decision.ruled"
	EvDecisionAnswered  = "decision.answered"
	EvDecisionWithdrawn = "decision.withdrawn"
	EvDecisionResumed   = "decision.resumed"
	EvTicketMoved       = "ticket.moved"
	EvRefAdded          = "ref.added"
	EvRefRemoved        = "ref.removed"
	EvSessionStarted    = "session.started"
	EvSessionEnded      = "session.ended"
	EvSessionLapsed     = "session.lapsed"
	EvRunCreated        = "run.created"
	EvRunUpdated        = "run.updated"
	EvRunRemoved        = "run.removed"
	EvRunMerged         = "run.merged"
	EvAuditRecorded     = "audit.recorded"
	EvViewCreated       = "view.created"
	EvViewUpdated       = "view.updated"
	EvViewDeleted       = "view.deleted"
	EvOwnerPasswordSet  = "owner.password_set"
)

// AttachmentRef names an attachment in an event payload.
type AttachmentRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TicketCreatedPayload is a ticket.created event's payload. Attachments
// lists the draft's files the creation attached (VAQ-6, AD-R12) and is
// left out when there are none, so a ticket created without them writes
// {"title"} as before.
type TicketCreatedPayload struct {
	Title       string          `json:"title"`
	Attachments []AttachmentRef `json:"attachments,omitempty"`
}

// AuditPayload is an audit.recorded event's payload.
type AuditPayload struct {
	AuditID   string   `json:"audit_id"`
	Kind      string   `json:"kind"`
	Commit    string   `json:"commit,omitempty"`
	Tickets   []string `json:"tickets"`
	TicketIDs []string `json:"ticket_ids"`
}

// RunPayload is a run event's payload (see the event kinds above).
type RunPayload struct {
	RunID     string        `json:"run_id"`
	Name      string        `json:"name"`
	Branch    string        `json:"branch,omitempty"`
	Added     []string      `json:"added,omitempty"`
	Removed   []string      `json:"removed,omitempty"`
	TicketIDs []string      `json:"ticket_ids"`
	Moved     []MovedTicket `json:"moved,omitempty"`
	Head      string        `json:"head,omitempty"`
}

// RefPayload is a ref.added or ref.removed event's payload.
type RefPayload struct {
	RefID  string `json:"ref_id"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Anchor string `json:"anchor,omitempty"`
}

// PlanPayload is a plan.created or plan.revised event's payload.
type PlanPayload struct {
	Revision int64 `json:"revision"`
}

// BriefPayload is a brief.created or brief.revised event's payload.
type BriefPayload struct {
	Revision int64 `json:"revision"`
}

// ClaimPayload is a ticket.claimed event's payload: the lease's end, the
// status before and after, and whether it renewed the claimant's own claim.
type ClaimPayload struct {
	Until   string `json:"until"`
	From    string `json:"from"`
	To      string `json:"to"`
	Renewed bool   `json:"renewed,omitempty"`
}

// Change is one field's value before and after an update.
type Change struct {
	From any `json:"from"`
	To   any `json:"to"`
}

// emit appends one event inside the caller's transaction. Empty ids are
// stored as NULL; a nil payload is {}. The Origin on ctx is stored as meta.
// A payload with ticket_ids also gets its event_tickets rows, the lookup a
// ticket's history reads (ruling P-R1): derived data, not a second event.
// So is the active_at of the session the origin names, when it is the
// actor's own live one (ruling Z-R8).
func (c *Core) emit(ctx context.Context, q *gen.Queries, actorID, kind, projectID, ticketID string, payload any) error {
	body := []byte("{}")
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return fmt.Errorf("event payload: %w", err)
		}
	}
	origin := OriginFrom(ctx)
	at := timefmt.Format(c.Now())
	seq, err := q.AppendEvent(ctx, gen.AppendEventParams{
		At:        at,
		ActorID:   actorID,
		Kind:      kind,
		ProjectID: nullString(projectID),
		TicketID:  nullString(ticketID),
		Payload:   string(body),
		Meta:      origin.meta(),
	})
	if err != nil {
		return fmt.Errorf("append event: %w", err)
	}
	if origin.SessionID != "" {
		if err := q.MarkSessionActive(ctx, gen.MarkSessionActiveParams{At: at, ID: origin.SessionID, ActorID: actorID}); err != nil {
			return fmt.Errorf("session active: %w", err)
		}
	}
	// Most payloads have no ticket_ids; skip the insert for them.
	if bytes.Contains(body, []byte(`"ticket_ids"`)) {
		if err := q.AddEventTickets(ctx, seq); err != nil {
			return fmt.Errorf("event tickets: %w", err)
		}
	}
	return nil
}

// EventKinds lists every event kind core emits.
func EventKinds() []string {
	return []string{
		EvProjectCreated, EvProjectUpdated, EvProjectArchived, EvProjectRestored, EvProjectDeleted,
		EvProjectLinked, EvProjectUnlinked,
		EvStatusCreated, EvStatusUpdated, EvStatusMoved, EvStatusDeleted,
		EvMilestoneCreated, EvMilestoneUpdated, EvMilestoneClosed, EvMilestoneReopened,
		EvTicketCreated, EvTicketUpdated, EvTicketReordered, EvCriterionUpdated,
		EvCommentCreated, EvCommentUpdated, EvCommentDeleted, EvWorkLogged,
		EvAttachmentAdded, EvAttachmentDeleted,
		EvLinkCreated, EvLinkDeleted,
		EvActorCreated, EvActorUpdated, EvTokenCreated, EvTokenRevoked,
		EvTicketClaimed, EvTicketReleased, EvClaimLapsed,
		EvTagRenamed, EvTagMerged, EvTagDeleted,
		EvPlanCreated, EvPlanRevised, EvBriefCreated, EvBriefRevised, EvTicketMoved, EvRefAdded, EvRefRemoved,
		EvDecisionAsked, EvDecisionRuled, EvDecisionAnswered, EvDecisionWithdrawn, EvDecisionResumed,
		EvSessionStarted, EvSessionEnded, EvSessionLapsed,
		EvRunCreated, EvRunUpdated, EvRunRemoved, EvRunMerged,
		EvAuditRecorded,
		EvViewCreated, EvViewUpdated, EvViewDeleted,
		EvOwnerPasswordSet,
	}
}

// BodyHistoryMax is the most bytes of a description a ticket.updated event
// keeps on either side of an edit.
const BodyHistoryMax = 64 << 10
