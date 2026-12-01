-- name: ListCriteria :many
-- Every criterion of a ticket, removed ones included, by number.
SELECT * FROM criteria WHERE ticket_id = ? ORDER BY number;

-- name: GetCriterion :one
SELECT * FROM criteria WHERE ticket_id = ? AND number = ?;

-- name: ListCriterionEvidence :many
-- Every piece of evidence of a ticket's criteria, by number, oldest first.
SELECT * FROM criterion_evidence WHERE ticket_id = ? ORDER BY number, added_at, rowid;

-- name: CriteriaCounts :many
-- Each ticket's criteria that aren't removed: how many are met or waived
-- (done) and how many there are. A ticket with none has no row.
SELECT ticket_id,
       CAST(coalesce(sum(state IN ('met', 'waived')), 0) AS INTEGER) AS met_or_waived,
       count(*) AS total
FROM criteria
WHERE ticket_id IN (sqlc.slice('ids')) AND state <> 'removed'
GROUP BY ticket_id
ORDER BY ticket_id;

-- name: InsertCriterion :exec
INSERT INTO criteria (ticket_id, number, text, form, state, marked_by, updated_by, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateCriterionText :exec
-- A kept criterion whose text or form changed in a description save, and
-- its state (back to open when its text changed while met).
UPDATE criteria SET text = ?, form = ?, state = ?, marked_by = ?, updated_by = ?, updated_at = ?
WHERE ticket_id = ? AND number = ?;

-- name: RemoveCriterion :exec
UPDATE criteria SET state = 'removed', updated_by = ?, updated_at = ?
WHERE ticket_id = ? AND number = ?;

-- name: SetCriterionState :one
UPDATE criteria SET state = ?, marked_by = ?, updated_by = ?, updated_at = ?
WHERE ticket_id = ? AND number = ?
RETURNING *;

-- name: AddCriterionEvidence :exec
INSERT INTO criterion_evidence (id, ticket_id, number, kind, target, added_by, added_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: SetTicketNextAC :exec
-- Core's criteria marking only: not a ticket change of its own (no version).
UPDATE tickets SET next_ac = ? WHERE id = ?;

-- name: SetCreatedTicketBody :exec
-- A new ticket's marked description, in the transaction that created it.
UPDATE tickets SET body = ? WHERE id = ?;

-- name: DeleteProjectCriterionEvidence :exec
DELETE FROM criterion_evidence WHERE ticket_id IN (SELECT id FROM tickets WHERE project_id = ?);

-- name: DeleteProjectCriteria :exec
DELETE FROM criteria WHERE ticket_id IN (SELECT id FROM tickets WHERE project_id = ?);

-- name: ListDecisionRunCriteria :many
-- For each given decision naming a run (a merge approval), the run's
-- tickets that have criteria, in the run's order: each ticket's key now and
-- how many of its criteria that aren't removed are met or waived, of how
-- many. One read for a page of cards (VAQ-331).
SELECT d.id AS decision_id, p.key AS project_key, t.number,
       CAST(coalesce(sum(c.state IN ('met', 'waived')), 0) AS INTEGER) AS met_or_waived,
       count(*) AS total
FROM decisions d
JOIN runs r ON r.project_id = d.project_id AND r.name = d.run_id
JOIN run_tickets rt ON rt.run_id = r.id
JOIN tickets t ON t.id = rt.ticket_id
JOIN projects p ON p.id = t.project_id
JOIN criteria c ON c.ticket_id = t.id AND c.state <> 'removed'
WHERE d.id IN (sqlc.slice('ids'))
GROUP BY d.id, rt.position, t.id
ORDER BY d.id, rt.position, t.id;
