-- name: CreateView :one
INSERT INTO views (id, actor_id, name, query, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetView :one
-- A view by id, only its own actor's (anyone else's is no row).
SELECT * FROM views WHERE id = sqlc.arg(id) AND actor_id = sqlc.arg(actor_id);

-- name: ListViews :many
-- An actor's views; the caller orders them by name with case folded.
SELECT * FROM views WHERE actor_id = ? ORDER BY name, id;

-- name: ListViewNames :many
-- An actor's views' ids and names, for the name check.
SELECT id, name FROM views WHERE actor_id = ?;

-- name: UpdateView :exec
UPDATE views SET name = ?, query = ?, updated_at = ? WHERE id = ?;

-- name: DeleteView :exec
DELETE FROM views WHERE id = ?;
