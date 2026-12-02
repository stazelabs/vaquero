-- Decisions (questions, rulings, approvals), the tickets each names, and
-- the approvals a plan approval records. Only internal/core writes them.

-- name: CreateDecision :exec
INSERT INTO decisions (id, project_id, run_id, kind, subject, question, options, recommendation, why,
    state, answer, answer_note, answered_by, answered_at, relayed_by, relayed_words, asked_by, asked_at, recommended, held, head, tag, basis, source)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: AddDecisionTicket :exec
INSERT INTO decision_tickets (decision_id, ticket_id, requirement_hash, plan_revision, parent_id, children, files)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListDecisionTicketPins :many
-- What a plan approval asked about for each of its tickets, by number.
SELECT dt.ticket_id, dt.requirement_hash, dt.plan_revision, dt.parent_id, dt.children, dt.files,
       t.title, t.body, coalesce(t.parent_id, '') AS current_parent_id, p.key AS project_key, t.number,
       t.project_id
FROM decision_tickets dt
JOIN tickets t ON t.id = dt.ticket_id
JOIN projects p ON p.id = t.project_id
WHERE dt.decision_id = ?
ORDER BY t.number;

-- name: GetDecision :one
SELECT * FROM decisions WHERE id = ?;

-- name: ListDecisionIDs :many
-- The decisions of some ids (a JSON array), for the links a page draws
-- (VAQ-226): the id, its kind and its question.
SELECT id, kind, question FROM decisions WHERE id IN (SELECT value FROM json_each(sqlc.arg(ids)));

-- name: AnswerDecision :exec
UPDATE decisions SET state = 'answered', answer = ?, answer_note = ?, answered_by = ?, answered_at = ?,
    relayed_by = ?, relayed_words = ?, held = ?
WHERE id = ?;

-- name: ResumeDecision :exec
-- Go: a held decision goes ahead (VAQ-222).
UPDATE decisions SET held = 0 WHERE id = ?;

-- name: ListStepTickets :many
-- The tickets each given decision names that are still in its project,
-- with what the move-on step reads of each (core.StepFor): its status's
-- category, and how many open questions of that project other than this
-- decision name it (an assumption, VAQ-345, holds nothing up). A ticket
-- moved to another project since is left out:
-- a decision counts only in the ticket's own project. One read for any
-- number of decisions.
SELECT dt.decision_id, dt.ticket_id, s.category AS status_category,
       CAST((SELECT count(*) FROM decision_tickets o
             JOIN decisions od ON od.id = o.decision_id
             WHERE o.ticket_id = dt.ticket_id AND od.id <> dt.decision_id
               AND od.project_id = d.project_id
               AND od.state = 'open' AND od.kind = 'question' AND od.basis <> 'assumed') AS INTEGER) AS other_open
FROM decision_tickets dt
JOIN decisions d ON d.id = dt.decision_id
JOIN tickets t ON t.id = dt.ticket_id AND t.project_id = d.project_id
JOIN statuses s ON s.id = t.status_id
WHERE dt.decision_id IN (sqlc.slice('ids'))
ORDER BY dt.decision_id, t.number;

-- name: WithdrawDecision :exec
UPDATE decisions SET state = 'withdrawn' WHERE id = ?;

-- name: ListDecisionTicketIDs :many
SELECT ticket_id FROM decision_tickets WHERE decision_id = ? ORDER BY ticket_id;

-- name: ListDecisionTicketKeys :many
-- The tickets each given decision names, by key, in ticket number order:
-- one read for a page of decisions.
SELECT dt.decision_id, p.key AS project_key, t.number, t.title
FROM decision_tickets dt
JOIN tickets t ON t.id = dt.ticket_id
JOIN projects p ON p.id = t.project_id
WHERE dt.decision_id IN (sqlc.slice('ids'))
ORDER BY dt.decision_id, t.number;

-- name: ListDecisionsAsked :many
-- What each given plan approval asked about for each of its tickets, by
-- number: one read for a page of decisions (the API's asked).
SELECT dt.decision_id, dt.plan_revision, dt.parent_id, dt.children, p.key AS project_key, t.number
FROM decision_tickets dt
JOIN tickets t ON t.id = dt.ticket_id
JOIN projects p ON p.id = t.project_id
WHERE dt.decision_id IN (sqlc.slice('ids'))
ORDER BY dt.decision_id, t.number;

-- name: ListDecisions :many
-- Newest first, optionally narrowed to a project, a state, a kind, held
-- (1: answered and on hold), a ticket or a run (its name, with the project).
SELECT d.* FROM decisions d
WHERE (sqlc.narg(project_id) IS NULL OR d.project_id = sqlc.narg(project_id))
  AND (sqlc.narg(state) IS NULL OR d.state = sqlc.narg(state))
  AND (sqlc.narg(kind) IS NULL OR d.kind = sqlc.narg(kind))
  AND (sqlc.narg(held) IS NULL OR d.held = sqlc.narg(held))
  AND (sqlc.narg(ticket_id) IS NULL OR EXISTS (
      SELECT 1 FROM decision_tickets dt WHERE dt.decision_id = d.id AND dt.ticket_id = sqlc.narg(ticket_id)))
  AND (sqlc.narg(run) IS NULL OR d.run_id = sqlc.narg(run))
ORDER BY d.asked_at DESC, d.id DESC
LIMIT sqlc.arg(lim);

-- name: AddApproval :exec
INSERT INTO approvals (id, ticket_id, decision_id, requirement_hash, plan_revision, pins, at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListDecisionApprovals :many
-- The approvals each given decision wrote, in ticket number order: one
-- read for a page of decisions.
SELECT a.*, p.key AS project_key, t.number
FROM approvals a
JOIN tickets t ON t.id = a.ticket_id
JOIN projects p ON p.id = t.project_id
WHERE a.decision_id IN (sqlc.slice('ids'))
ORDER BY a.decision_id, t.number;

-- name: DeleteProjectApprovals :exec
DELETE FROM approvals
WHERE ticket_id IN (SELECT tk.id FROM tickets tk WHERE tk.project_id = sqlc.arg(project))
   OR decision_id IN (SELECT dc.id FROM decisions dc WHERE dc.project_id = sqlc.arg(project));

-- name: DeleteProjectDecisionTickets :exec
DELETE FROM decision_tickets
WHERE ticket_id IN (SELECT tk.id FROM tickets tk WHERE tk.project_id = sqlc.arg(project))
   OR decision_id IN (SELECT dc.id FROM decisions dc WHERE dc.project_id = sqlc.arg(project));

-- name: DeleteProjectDecisions :exec
DELETE FROM decisions WHERE project_id = ?;

-- name: CountOpenDecisionsNaming :one
-- Open decisions naming any of the given tickets (a ticket that moves
-- leaves them in its old project).
SELECT count(DISTINCT d.id) FROM decisions d
JOIN decision_tickets dt ON dt.decision_id = d.id
WHERE d.state = 'open' AND dt.ticket_id IN (sqlc.slice('ids'));

-- name: DeleteTicketApprovals :exec
-- The approvals of the given tickets: a move to another project re-keys
-- them, and an approval never follows a ticket out of its project.
DELETE FROM approvals WHERE ticket_id IN (sqlc.slice('ids'));

-- name: ListApprovalsCovering :many
-- The approvals whose pinned descendants name any of the tickets in ids,
-- a JSON array of ticket ids.
SELECT a.id, a.pins FROM approvals a
WHERE EXISTS (
    SELECT 1 FROM json_each(a.pins, '$.children') c
    WHERE json_extract(c.value, '$.id') IN (SELECT value FROM json_each(sqlc.arg(ids))))
ORDER BY a.id;

-- name: SetApprovalPins :exec
UPDATE approvals SET pins = ? WHERE id = ?;

-- The inbox (VAQ-172). Each reads only projects not archived.

-- name: ListInboxDecisions :many
-- Decide: the open questions and approvals, oldest first. An assumption
-- (basis assumed, VAQ-345) waits on the trail, not here.
SELECT d.* FROM decisions d
JOIN projects p ON p.id = d.project_id
WHERE d.state = 'open' AND d.kind IN ('question', 'approval') AND d.basis <> 'assumed' AND p.archived_at IS NULL
ORDER BY d.asked_at, d.id;

-- name: ListAgentRulings :many
-- Rulings agents made (ruling T-R5): asked by an agent since the given
-- instant and not overruled (still answered by who made them), oldest
-- first.
SELECT d.* FROM decisions d
JOIN projects p ON p.id = d.project_id
JOIN actors a ON a.id = d.asked_by
WHERE d.kind = 'ruling' AND a.kind = 'agent' AND d.answered_by = d.asked_by
  AND d.asked_at >= sqlc.arg(since) AND p.archived_at IS NULL
ORDER BY d.asked_at, d.id;

-- name: ListAnsweredSince :many
-- Answered today: what the owner answered since the given instant,
-- newest first, held answers left out (they are On hold); a ruling the owner made is its maker's call, not an
-- answer, and is left out.
SELECT d.* FROM decisions d
JOIN projects p ON p.id = d.project_id
WHERE d.state = 'answered' AND d.answered_by = sqlc.arg(owner) AND d.answered_at >= sqlc.arg(since)
  AND NOT (d.kind = 'ruling' AND d.asked_by = d.answered_by) AND d.held = 0 AND p.archived_at IS NULL
ORDER BY d.answered_at DESC, d.id DESC;

-- name: ListHeldDecisions :many
-- On hold (VAQ-222): every answered and held decision, oldest answer
-- first.
SELECT d.* FROM decisions d
JOIN projects p ON p.id = d.project_id
WHERE d.state = 'answered' AND d.held = 1 AND p.archived_at IS NULL
ORDER BY d.answered_at, d.id;

-- name: CountInbox :one
-- The sidebar's count (ruling T-R6): the open questions and approvals,
-- plus Review's tickets. Assumptions (VAQ-345) never count.
SELECT (SELECT count(*) FROM decisions d JOIN projects p ON p.id = d.project_id
        WHERE d.state = 'open' AND d.kind IN ('question', 'approval') AND d.basis <> 'assumed' AND p.archived_at IS NULL)
     + (SELECT count(*) FROM tickets t JOIN projects p ON p.id = t.project_id JOIN statuses s ON s.id = t.status_id
        WHERE s.category = 'in_review' AND p.workflow = 1 AND p.archived_at IS NULL) AS n;

-- Waiting (run Y, VAQ-231).

-- name: ListDecisionsByIDs :many
-- The given decisions, in no particular order (callers order them).
SELECT * FROM decisions WHERE id IN (sqlc.slice('ids'));

-- name: ListDecisionsChangedFor :many
-- The decisions asked_by asked that were answered, withdrawn or resumed in
-- an event after since, oldest asked first: what GET /api/v1/wait's
-- for_me waits for. The events are read by sequence from since, so only
-- the events since are scanned.
SELECT d.* FROM decisions d
WHERE d.asked_by = sqlc.arg(asked_by) AND d.id IN (
    SELECT json_extract(e.payload, '$.decision_id') FROM events e
    WHERE e.seq > sqlc.arg(since) AND e.kind IN ('decision.answered', 'decision.withdrawn', 'decision.resumed'))
ORDER BY d.asked_at, d.id;

-- name: ListOpenDecisionIDsAskedBy :many
-- The open decisions asked_by asked, oldest first, at most lim: what a
-- for_me wait records its session as waiting on (ruling Z-R4). An
-- assumption (VAQ-345) is nothing to wait on.
SELECT id FROM decisions
WHERE asked_by = sqlc.arg(asked_by) AND state = 'open' AND basis <> 'assumed'
ORDER BY asked_at, id
LIMIT sqlc.arg(lim);

-- name: InsertReleaseRun :exec
-- A release approval's run, with its merged head as asked (W-R16).
INSERT INTO release_runs (decision_id, run_id, head) VALUES (?, ?, ?);

-- name: ListReleaseRuns :many
-- The runs each given release approval covers, with the head pinned.
SELECT rr.decision_id, rr.run_id, rr.head, r.name
FROM release_runs rr JOIN runs r ON r.id = rr.run_id
WHERE rr.decision_id IN (sqlc.slice('ids'))
ORDER BY rr.decision_id, r.name;

-- name: ListFollowCandidates :many
-- The runs the sweep follows (W-R14): unmerged, in a non-archived project
-- with a repo, whose latest answered merge approval was answered Approve
-- and pinned a head, not held (W-R28: a held approval waits for Go). With
-- run, that run alone (the transaction's re-read).
SELECT r.id, r.name, r.branch, r.project_id, r.created_by, p.repo_path, p.main_branch, p.remote,
       d.id AS decision_id, d.head
FROM runs r
JOIN projects p ON p.id = r.project_id
JOIN decisions d ON d.id = (
    SELECT d2.id FROM decisions d2
    WHERE d2.project_id = r.project_id AND d2.run_id = r.name
      AND d2.kind = 'approval' AND d2.subject = 'merge' AND d2.state = 'answered'
    ORDER BY d2.answered_at DESC, d2.id DESC LIMIT 1)
WHERE r.merged_head = '' AND p.archived_at IS NULL AND p.repo_path <> ''
  AND d.head <> '' AND d.answer = 'Approve' COLLATE NOCASE AND d.held = 0
  AND (sqlc.narg(run) IS NULL OR r.id = sqlc.narg(run))
ORDER BY r.id;

-- The trail (VAQ-345).

-- name: ListTrailDecisions :many
-- A project's decisions on its trail, newest first, at most lim; with
-- kind, those of that kind alone. Decided: answered by a person, or a
-- ruling found in a document, ticket or commit (basis found). Called: a
-- ruling an agent made that nobody has overruled. Assumed: an assumption
-- not yet confirmed or changed (once answered it is decided). Open
-- questions and approvals (they wait in Decide) and withdrawn decisions
-- are not on it. at is when it was answered, or asked while open.
SELECT d.id, d.kind, d.subject, d.question, d.answer, d.basis, d.source, d.held,
       CAST(CASE WHEN d.state = 'open' THEN d.asked_at ELSE coalesce(d.answered_at, d.asked_at) END AS TEXT) AS at,
       CAST(CASE WHEN d.state = 'open' THEN 'assumed'
                 WHEN d.kind = 'ruling' AND d.basis <> 'found' AND an.kind = 'agent' THEN 'called'
                 ELSE 'decided' END AS TEXT) AS trail_kind,
       coalesce(nullif(ask.display_name, ''), ask.name) AS asked_by_name,
       CAST(coalesce(nullif(an.display_name, ''), an.name, '') AS TEXT) AS answered_by_name,
       CAST(coalesce(nullif(rl.display_name, ''), rl.name, '') AS TEXT) AS relayed_by_name
FROM decisions d
JOIN actors ask ON ask.id = d.asked_by
LEFT JOIN actors an ON an.id = d.answered_by
LEFT JOIN actors rl ON rl.id = d.relayed_by
WHERE d.project_id = sqlc.arg(project_id)
  AND (d.state = 'answered' OR (d.state = 'open' AND d.basis = 'assumed'))
  AND (sqlc.narg(kind) IS NULL OR sqlc.narg(kind) = CASE
          WHEN d.state = 'open' THEN 'assumed'
          WHEN d.kind = 'ruling' AND d.basis <> 'found' AND an.kind = 'agent' THEN 'called'
          ELSE 'decided' END)
ORDER BY at DESC, d.id DESC
LIMIT sqlc.arg(lim);
