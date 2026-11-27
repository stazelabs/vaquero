-- name: SearchKeyHits :many
-- The tickets a typed key names (VAQ-223): the one with this project key
-- and number now, then one that had them before it moved away. Archived
-- projects count, as a URL finds them.
SELECT t.id, t.title, t.body, t.number, p.id AS project_id, p.key AS project_key, p.name AS project_name,
       p.icon_kind, p.icon_glyph, s.name AS status_name, s.category AS status_category, 0 AS via_old
FROM tickets t
JOIN projects p ON p.id = t.project_id
JOIN statuses s ON s.id = t.status_id
WHERE p.key = sqlc.arg(project_key) AND t.number = sqlc.arg(number)
UNION ALL
SELECT t.id, t.title, t.body, t.number, p.id, p.key, p.name,
       p.icon_kind, p.icon_glyph, s.name, s.category, 1
FROM ticket_old_keys k
JOIN projects op ON op.id = k.project_id
JOIN tickets t ON t.id = k.ticket_id
JOIN projects p ON p.id = t.project_id
JOIN statuses s ON s.id = t.status_id
WHERE op.key = sqlc.arg(project_key) AND k.number = sqlc.arg(number)
ORDER BY via_old, project_key;

-- name: SearchNumberHits :many
-- The tickets of every project not archived with this number (VAQ-223),
-- by project key.
SELECT t.id, t.title, t.body, t.number, p.id AS project_id, p.key AS project_key, p.name AS project_name,
       p.icon_kind, p.icon_glyph, s.name AS status_name, s.category AS status_category
FROM tickets t
JOIN projects p ON p.id = t.project_id
JOIN statuses s ON s.id = t.status_id
WHERE t.number = sqlc.arg(number) AND p.archived_at IS NULL
ORDER BY p.key;
