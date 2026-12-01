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
