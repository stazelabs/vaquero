-- name: InsertAudit :one
INSERT INTO audits (id, project_id, kind, at, actor_id, commit_sha, note)
VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: InsertAuditTicket :exec
INSERT INTO audit_tickets (audit_id, ticket_id, position) VALUES (?, ?, ?);

-- name: ListLatestAudits :many
-- The newest audit of each kind of a project (ties by id), one row per
-- kind that has one, through audits_project_kind, with the actor's names.
SELECT a.*, ac.name AS actor_name, ac.display_name AS actor_display_name
FROM audits a JOIN actors ac ON ac.id = a.actor_id
WHERE a.project_id = sqlc.arg(project_id)
  AND a.id = (SELECT b.id FROM audits b
              WHERE b.project_id = a.project_id AND b.kind = a.kind
              ORDER BY b.at DESC, b.id DESC LIMIT 1)
ORDER BY a.kind;

-- name: ListAuditHistory :many
-- One kind's audits of a project, newest first.
SELECT a.*, ac.name AS actor_name, ac.display_name AS actor_display_name
FROM audits a JOIN actors ac ON ac.id = a.actor_id
WHERE a.project_id = sqlc.arg(project_id) AND a.kind = sqlc.arg(kind)
ORDER BY a.at DESC, a.id DESC
LIMIT sqlc.arg(max);

-- name: ListAuditTicketKeys :many
-- The tickets the given audits filed, in the order given, each by its key
-- now; a ticket deleted since is gone.
SELECT at2.audit_id, at2.position, p.key AS project_key, t.number
FROM audit_tickets at2
JOIN tickets t ON t.id = at2.ticket_id
JOIN projects p ON p.id = t.project_id
WHERE at2.audit_id IN (sqlc.slice('audit_ids'))
ORDER BY at2.audit_id, at2.position;

-- name: CountRunMergesSince :one
-- A project's run.merged events after an instant, through events_kind.
SELECT COUNT(*) FROM events
WHERE kind = 'run.merged' AND project_id = sqlc.arg(project_id) AND at > sqlc.arg(at);

-- name: DeleteProjectAudits :exec
-- audit_tickets goes with its audits (ON DELETE CASCADE).
DELETE FROM audits WHERE project_id = ?;
