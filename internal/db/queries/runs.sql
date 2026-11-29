-- name: InsertRun :one
INSERT INTO runs (id, project_id, name, branch, created_by, created_at)
VALUES (?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetRun :one
SELECT * FROM runs WHERE id = ?;

-- name: GetRunByName :one
SELECT * FROM runs WHERE project_id = ? AND name = ?;

-- name: SetRunBranch :exec
UPDATE runs SET branch = ? WHERE id = ?;

-- name: ListProjectRuns :many
-- A project's runs, unmerged first, each group newest first, with how many
-- tickets each holds and its maker's names.
SELECT r.*, a.name AS maker_name, a.display_name AS maker_display_name,
       (SELECT count(*) FROM run_tickets rt WHERE rt.run_id = r.id) AS ticket_count
FROM runs r JOIN actors a ON a.id = r.created_by
WHERE r.project_id = ?
ORDER BY r.merged_head <> '', r.created_at DESC, r.id DESC;

-- name: ListRunTickets :many
-- A run's tickets in the order they joined, each with its key now (a
-- merged run's ticket may since have moved to another project), status,
-- category and tier.
SELECT t.id, t.title, t.number, t.tier, t.version, p.key AS project_key, t.project_id,
       s.name AS status_name, s.category, rt.position, rt.added_at
FROM run_tickets rt
JOIN tickets t ON t.id = rt.ticket_id
JOIN projects p ON p.id = t.project_id
JOIN statuses s ON s.id = t.status_id
WHERE rt.run_id = ?
ORDER BY rt.position, t.id;

-- name: CountRunTickets :one
SELECT count(*) FROM run_tickets WHERE run_id = ?;

-- name: AddRunTicket :exec
-- At the end of the run's order.
INSERT INTO run_tickets (run_id, ticket_id, position, added_at)
VALUES (sqlc.arg(run_id), sqlc.arg(ticket_id),
        (SELECT coalesce(max(position), 0) + 1 FROM run_tickets WHERE run_id = sqlc.arg(run_id)),
        sqlc.arg(added_at));

-- name: RemoveRunTicket :exec
DELETE FROM run_tickets WHERE run_id = ? AND ticket_id = ?;

-- name: UnmergedRunOfTickets :many
-- Each given ticket's unmerged run (at most one each, core's rule).
SELECT rt.ticket_id, r.id AS run_id, r.name
FROM run_tickets rt JOIN runs r ON r.id = rt.run_id
WHERE r.merged_head = '' AND rt.ticket_id IN (sqlc.slice('ids'))
ORDER BY rt.ticket_id;

-- name: RunOnBranch :one
-- The project's unmerged run on a branch, if any.
SELECT * FROM runs WHERE project_id = ? AND branch = ? AND merged_head = '' LIMIT 1;

-- name: CountOpenRunMerges :one
-- Open merge approvals naming a run (by its name, W-R1).
SELECT count(*) FROM decisions
WHERE project_id = ? AND run_id = CAST(sqlc.arg(name) AS TEXT) AND kind = 'approval' AND subject = 'merge' AND state = 'open';

-- name: ListRunDecisions :many
-- Every decision naming a run, by its name in its project (W-R1): those
-- asked before the run was made too. Oldest first.
SELECT * FROM decisions
WHERE project_id = ? AND run_id = CAST(sqlc.arg(name) AS TEXT)
ORDER BY asked_at, id;

-- name: ListTicketRuns :many
-- Each given ticket's newest run, and whether it is merged.
SELECT rt.ticket_id, r.id AS run_id, r.name, r.branch, CAST(r.merged_head <> '' AS INTEGER) AS merged
FROM run_tickets rt JOIN runs r ON r.id = rt.run_id
WHERE rt.ticket_id IN (sqlc.slice('ids'))
  AND r.id = (SELECT rt2.run_id FROM run_tickets rt2 WHERE rt2.ticket_id = rt.ticket_id ORDER BY rt2.run_id DESC LIMIT 1)
ORDER BY rt.ticket_id;

-- name: DeleteRun :exec
-- Its tickets go with it (run_tickets cascades).
DELETE FROM runs WHERE id = ?;

-- name: DeleteProjectReleaseRuns :exec
DELETE FROM release_runs
WHERE decision_id IN (SELECT d.id FROM decisions d WHERE d.project_id = sqlc.arg(project))
   OR run_id IN (SELECT r.id FROM runs r WHERE r.project_id = sqlc.arg(project));

-- name: DeleteProjectRunTickets :exec
-- The project's runs' tickets, and its tickets in any run (a ticket of a
-- merged run may have moved away, or here).
DELETE FROM run_tickets
WHERE run_id IN (SELECT r.id FROM runs r WHERE r.project_id = sqlc.arg(project))
   OR ticket_id IN (SELECT t.id FROM tickets t WHERE t.project_id = sqlc.arg(project));

-- name: DeleteProjectRuns :exec
DELETE FROM runs WHERE project_id = ?;
