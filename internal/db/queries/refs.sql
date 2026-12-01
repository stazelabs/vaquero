-- name: CreateTicketRef :one
INSERT INTO ticket_refs (id, ticket_id, kind, target, anchor, label, created_by, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetTicketRef :one
SELECT * FROM ticket_refs WHERE id = ?;

-- name: DeleteTicketRef :exec
DELETE FROM ticket_refs WHERE id = ?;

-- name: CountTicketRef :one
SELECT count(*) FROM ticket_refs WHERE ticket_id = ? AND target = ? AND anchor = ?;

-- name: ListTicketRefs :many
SELECT * FROM ticket_refs WHERE ticket_id = ? ORDER BY created_at, id;

-- name: DeleteProjectRefs :exec
DELETE FROM ticket_refs WHERE ticket_id IN (SELECT t.id FROM tickets t WHERE t.project_id = ?);

-- name: ListProjectRepoRefs :many
-- The repo paths a project's tickets reference (not the URLs), one row per
-- path and ticket number, for the Docs page (VAQ-175).
SELECT r.target, t.number FROM ticket_refs r
JOIN tickets t ON t.id = r.ticket_id
WHERE t.project_id = ? AND r.target NOT LIKE 'http://%' AND r.target NOT LIKE 'https://%'
GROUP BY r.target, t.number
ORDER BY r.target, t.number;

-- name: ListRefsToFile :many
-- The references to one repo file from a project's tickets, for the file
-- view's spec panel (VAQ-151): ticket, status and anchor, in ticket order.
SELECT t.id AS ticket_id, t.number, t.title, s.name AS status_name, s.category AS status_category, r.anchor
FROM ticket_refs r
JOIN tickets t ON t.id = r.ticket_id
JOIN statuses s ON s.id = t.status_id
WHERE t.project_id = ? AND r.target = ?
ORDER BY t.number, r.anchor;
