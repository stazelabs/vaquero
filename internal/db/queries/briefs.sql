-- A project's brief and its revisions. brief_revisions keeps every
-- revision, the current one included, so any revision reads the same way.

-- name: GetBriefByProject :one
SELECT * FROM briefs WHERE project_id = ?;

-- name: CreateBrief :exec
INSERT INTO briefs (id, project_id, revision, body, created_at, updated_at, updated_by)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: UpdateBrief :exec
UPDATE briefs SET revision = ?, body = ?, updated_at = ?, updated_by = ? WHERE id = ?;

-- name: AddBriefRevision :exec
INSERT INTO brief_revisions (brief_id, revision, body, at, actor_id) VALUES (?, ?, ?, ?, ?);

-- name: GetProjectBrief :one
SELECT b.*, coalesce(nullif(a.display_name, ''), a.name) AS updated_by_name
FROM briefs b JOIN actors a ON a.id = b.updated_by
WHERE b.project_id = ?;

-- name: GetBriefRevision :one
SELECT r.*, coalesce(nullif(a.display_name, ''), a.name) AS actor_name
FROM brief_revisions r JOIN actors a ON a.id = r.actor_id
WHERE r.brief_id = ? AND r.revision = ?;

-- name: ListBriefRevisions :many
SELECT r.revision, r.at, coalesce(nullif(a.display_name, ''), a.name) AS actor_name
FROM brief_revisions r JOIN actors a ON a.id = r.actor_id
WHERE r.brief_id = ?
ORDER BY r.revision DESC;

-- name: DeleteProjectBriefRevisions :exec
DELETE FROM brief_revisions WHERE brief_id IN (SELECT id FROM briefs WHERE project_id = ?);

-- name: DeleteProjectBrief :exec
DELETE FROM briefs WHERE project_id = ?;

-- name: ListTrailBriefRevisions :many
-- A project's brief revisions for its trail (VAQ-345), newest first, at
-- most lim.
SELECT r.revision, r.at, coalesce(nullif(a.display_name, ''), a.name) AS actor_name
FROM brief_revisions r
JOIN briefs b ON b.id = r.brief_id
JOIN actors a ON a.id = r.actor_id
WHERE b.project_id = sqlc.arg(project_id)
ORDER BY r.revision DESC
LIMIT sqlc.arg(lim);
