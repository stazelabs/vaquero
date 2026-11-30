-- name: FirstUser :one
-- The one password row (the owner's; VAQ-104 adds more people).
SELECT * FROM users ORDER BY id LIMIT 1;

-- name: AnyUser :one
-- Whether any password is set.
SELECT EXISTS (SELECT 1 FROM users);

-- name: UpsertUserPassword :exec
INSERT INTO users (id, actor_id, password_hash, password_set_at, sessions_valid_after)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (actor_id) DO UPDATE SET
    password_hash = excluded.password_hash,
    password_set_at = excluded.password_set_at,
    sessions_valid_after = excluded.sessions_valid_after;

-- name: StampSessionsValidAfter :exec
UPDATE users SET sessions_valid_after = ? WHERE actor_id = ?;

-- name: DeleteWebSessions :exec
DELETE FROM web_sessions;

-- name: SessionsValidAfter :one
-- The instant a signed-in browser must have signed in after (hosted mode's
-- gate reads it once a request).
SELECT sessions_valid_after FROM users WHERE actor_id = ?;
