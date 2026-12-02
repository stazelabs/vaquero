-- name: InsertWorkLog :one
INSERT INTO work_log (id, ticket_id, actor_id, body, at, kind)
VALUES (?, ?, ?, ?, ?, ?) RETURNING *;

-- name: ListWorkLog :many
-- A ticket's entries, newest first, with the author's name and display name.
SELECT w.*, a.name AS author_name, a.display_name AS author_display_name
FROM work_log w JOIN actors a ON a.id = w.actor_id
WHERE w.ticket_id = sqlc.arg(ticket_id)
ORDER BY w.at DESC, w.id DESC
LIMIT sqlc.arg(max);

-- name: ListWorkLogByIDs :many
-- The given entries' ids and text, in one read (a page of Activity's folded
-- work log rows).
SELECT id, body FROM work_log WHERE id IN (sqlc.slice('ids'));

-- name: CountWorkLog :one
SELECT COUNT(*) FROM work_log WHERE ticket_id = ?;

-- name: DeleteProjectWorkLog :exec
DELETE FROM work_log WHERE ticket_id IN (SELECT id FROM tickets WHERE project_id = ?);

-- name: ListSessionLastWorkLog :many
-- Each named session's newest work.logged event (by the session's id in
-- meta, through events_session, as ListSessionLastEvents) joined to its
-- entry: the entry's text and instant. A session with none has no row.
-- The id is compared as +s.id so the index matches (see ListSessionLastEvents).
SELECT s.id AS session_id, w.body, w.at
FROM sessions s
JOIN events e ON e.seq = (
    SELECT MAX(x.seq) FROM events x
    WHERE json_extract(x.meta, '$.session_id') = +s.id AND x.actor_id = s.actor_id
      AND x.kind = 'work.logged')
JOIN work_log w ON w.id = json_extract(e.payload, '$.entry_id')
WHERE s.id IN (sqlc.slice('ids'))
ORDER BY s.id;
