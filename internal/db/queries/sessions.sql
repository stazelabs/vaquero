-- name: InsertSession :exec
INSERT INTO sessions (id, name, actor_id, harness, model, harness_pid, worktree, repo_root, branch, project_id,
                      started_at, seen_at, changed_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSession :one
SELECT * FROM sessions WHERE id = ?;

-- name: ListLiveSessionNames :many
-- The names live sessions hold, for naming a new one (ruling Y-R3).
SELECT name FROM sessions WHERE ended_at IS NULL;

-- name: ListSharedSessions :many
-- The other live sessions in the same worktree, or on the same branch of
-- the same repo (ruling Y-R9): reported, never refused.
SELECT * FROM sessions
WHERE ended_at IS NULL AND id <> sqlc.arg(id)
  AND ((sqlc.arg(worktree) <> '' AND worktree = sqlc.arg(worktree))
    OR (sqlc.arg(branch) <> '' AND repo_root = sqlc.arg(repo_root) AND branch = sqlc.arg(branch)))
ORDER BY started_at, id;

-- name: ListRepoProjects :many
-- Projects with a repo set and not archived: a session's project is the one
-- whose repo_path is the session's repo root.
SELECT id, repo_path FROM projects WHERE repo_path <> '' AND archived_at IS NULL ORDER BY key;

-- name: TouchSession :exec
-- A sign of life (no event): seen_at, plus what it waits on and does.
UPDATE sessions SET seen_at = ?, waiting = ?, waiting_on = ?, doing = ?, changed_at = ? WHERE id = ?;

-- name: EndSession :exec
UPDATE sessions SET ended_at = ? WHERE id = ? AND ended_at IS NULL;

-- name: ListLapsedSessions :many
SELECT * FROM sessions WHERE ended_at IS NULL AND seen_at <= ? ORDER BY seen_at, id;

-- name: SetClaimSession :exec
-- The session a claim was taken in; no version bump (the claim's own
-- update already raised it).
UPDATE tickets SET claim_session_id = ? WHERE id = ?;
