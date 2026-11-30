-- name: CreateAttachment :one
INSERT INTO attachments (id, ticket_id, uploaded_by, name, content_type, size, blob_key, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetAttachment :one
SELECT * FROM attachments WHERE id = ?;

-- name: DeleteAttachment :exec
DELETE FROM attachments WHERE id = ?;

-- name: DeleteProjectAttachments :exec
DELETE FROM attachments WHERE ticket_id IN (SELECT id FROM tickets WHERE project_id = ?);

-- name: AttachmentByBlobKey :one
SELECT * FROM attachments WHERE blob_key = ?;

-- name: ListTicketAttachments :many
SELECT a.*, coalesce(nullif(u.display_name, ''), u.name) AS uploader_name
FROM attachments a JOIN actors u ON u.id = a.uploaded_by
WHERE a.ticket_id = ?
ORDER BY a.created_at, a.id;

-- Pending attachments (AD-R12): a new-ticket draft's files, waiting for
-- CreateTicket to claim them. Written only by core, with no event.

-- name: CreatePendingAttachment :one
INSERT INTO pending_attachments (id, draft_id, project_id, uploaded_by, name, content_type, size, blob_key, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetPendingAttachment :one
SELECT * FROM pending_attachments WHERE id = ?;

-- name: PendingByBlobKey :one
SELECT * FROM pending_attachments WHERE blob_key = ?;

-- name: ClaimPendingAttachments :many
-- A draft's rows, the same actor's in the same project, become the new
-- ticket's attachments, each keeping its id, blob key and created_at.
INSERT INTO attachments (id, ticket_id, uploaded_by, name, content_type, size, blob_key, created_at)
SELECT p.id, sqlc.arg(ticket_id), p.uploaded_by, p.name, p.content_type, p.size, p.blob_key, p.created_at
FROM pending_attachments p
WHERE p.draft_id = sqlc.arg(draft_id) AND p.uploaded_by = sqlc.arg(uploaded_by) AND p.project_id = sqlc.arg(project_id)
ORDER BY p.created_at, p.id
RETURNING *;

-- name: DeleteDraftPending :exec
DELETE FROM pending_attachments
WHERE draft_id = sqlc.arg(draft_id) AND uploaded_by = sqlc.arg(uploaded_by) AND project_id = sqlc.arg(project_id);

-- name: MovePendingDraft :exec
-- A draft's rows, the uploader's own, follow their form to another project.
UPDATE pending_attachments SET project_id = sqlc.arg(project_id)
WHERE draft_id = sqlc.arg(draft_id) AND uploaded_by = sqlc.arg(uploaded_by);

-- name: DeleteStalePending :many
DELETE FROM pending_attachments WHERE created_at < ? RETURNING blob_key;

-- name: DeleteProjectPendingAttachments :exec
DELETE FROM pending_attachments WHERE project_id = ?;
