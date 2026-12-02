-- name: InsertSession :exec
INSERT INTO sessions (id, name, actor_id, harness, model, harness_pid, worktree, repo_root, branch, project_id,
                      started_at, seen_at, changed_at, active_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSession :one
SELECT * FROM sessions WHERE id = ?;

-- name: ListLiveSessionNames :many
-- The names live sessions hold, for naming a new one (ruling Y-R3).
SELECT name FROM sessions WHERE ended_at IS NULL;

-- name: ListSharedSessions :many
-- The other live sessions in the same worktree, or on the same branch of
-- the same repo (ruling Y-R9): reported, never refused. The branch arm
-- needs a repo root on both sides: two sessions outside any repo share
-- nothing however their branches read. Twins (the same nonzero harness
-- pid: two bridges under one harness) share nothing with each other.
SELECT * FROM sessions
WHERE ended_at IS NULL AND id <> sqlc.arg(id)
  AND NOT (CAST(sqlc.arg(harness_pid) AS INTEGER) > 0 AND harness_pid = CAST(sqlc.arg(harness_pid) AS INTEGER))
  AND ((sqlc.arg(worktree) <> '' AND worktree = sqlc.arg(worktree))
    OR (sqlc.arg(branch) <> '' AND sqlc.arg(repo_root) <> '' AND repo_root = sqlc.arg(repo_root) AND branch = sqlc.arg(branch)))
ORDER BY started_at, id;

-- name: ListRepoProjects :many
-- Projects with a repo set and not archived: a session's project is the one
-- whose repo_path is the session's repo root (several may share one).
SELECT id, key, repo_path FROM projects WHERE repo_path <> '' AND archived_at IS NULL ORDER BY key;

-- name: TouchSession :exec
-- A sign of life (no event): seen_at, plus what it waits on and does, the
-- branch it is on now, when it was last active and when its wait began, and
-- the harness's own session id once a hook names it.
UPDATE sessions SET seen_at = ?, waiting = ?, waiting_on = ?, doing = ?, changed_at = ?, harness_session = ?,
                    branch = ?, active_at = ?, waiting_since = ?
WHERE id = ?;

-- name: MarkSessionActive :exec
-- An event the session caused (ruling Z-R8): derived data written in the
-- event's transaction, not a second event. Only the actor's own live
-- session is marked.
UPDATE sessions SET active_at = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND actor_id = sqlc.arg(actor_id) AND ended_at IS NULL;

-- name: ListSessionLastEvents :many
-- Each named session's newest event, by the session's id in meta (never its
-- name, which a later session may reuse), through events_session: the
-- sequence, kind, instant and the ticket's key now ('' for none). A session
-- with no event has no row. Only the session's own actor's events count.
-- The id is compared as +s.id, with no affinity: compared with the TEXT
-- column itself, the expression takes its affinity, the index no longer
-- matches, and MAX(seq) walks events down from the newest rowid.
SELECT s.id AS session_id, e.seq, e.kind, e.at,
       CAST(COALESCE(p.key || '-' || t.number, '') AS TEXT) AS ticket_key
FROM sessions s
JOIN events e ON e.seq = (
    SELECT MAX(x.seq) FROM events x
    WHERE json_extract(x.meta, '$.session_id') = +s.id AND x.actor_id = s.actor_id)
LEFT JOIN tickets t ON t.id = e.ticket_id
LEFT JOIN projects p ON p.id = t.project_id
WHERE s.id IN (sqlc.slice('ids'))
ORDER BY s.id;

-- name: EndSession :exec
UPDATE sessions SET ended_at = ? WHERE id = ? AND ended_at IS NULL;

-- name: ListLapsedSessions :many
SELECT * FROM sessions WHERE ended_at IS NULL AND seen_at <= ? ORDER BY seen_at, id;

-- name: SetClaimSession :exec
-- The session a claim was taken in; no version bump (the claim's own
-- update already raised it).
UPDATE tickets SET claim_session_id = ? WHERE id = ?;

-- name: ListSharingSessions :many
-- The live sessions in a worktree, or on a branch of a repo (a hook's
-- SessionStart, before its own session may have registered): the caller
-- leaves out its own by harness pid.
SELECT * FROM sessions
WHERE ended_at IS NULL AND seen_at > sqlc.arg(live_after)
  AND ((sqlc.arg(worktree) <> '' AND worktree = sqlc.arg(worktree))
    OR (sqlc.arg(branch) <> '' AND sqlc.arg(repo_root) <> '' AND repo_root = sqlc.arg(repo_root) AND branch = sqlc.arg(branch)))
ORDER BY started_at, id;

-- name: ListSessionsByPIDs :many
-- The live sessions whose harness pid is among a caller's ancestors
-- (ruling Y-R2), newest first; the caller picks by actor and position.
SELECT id, name, actor_id, harness_pid, started_at FROM sessions
WHERE ended_at IS NULL AND seen_at > sqlc.arg(live_after) AND harness_pid > 0
  AND harness_pid IN (sqlc.slice('pids'))
ORDER BY started_at DESC, id DESC;

-- name: ListSessions :many
-- The live sessions, and with with_ended those ended since ended_after
-- (and any past its lapse not yet swept), oldest start first; with only_id,
-- that one session whatever its state.
SELECT s.*, a.name AS actor_name, a.display_name AS actor_display_name, COALESCE(p.key, '') AS project_key
FROM sessions s
JOIN actors a ON a.id = s.actor_id
LEFT JOIN projects p ON p.id = s.project_id
WHERE s.id = CAST(sqlc.arg(only_id) AS TEXT)
   OR (CAST(sqlc.arg(only_id) AS TEXT) = ''
       AND ((s.ended_at IS NULL AND s.seen_at > sqlc.arg(live_after))
         OR (CAST(sqlc.arg(with_ended) AS INTEGER) = 1 AND (s.ended_at IS NULL OR s.ended_at >= sqlc.arg(ended_after)))))
ORDER BY s.started_at, s.id;

-- name: ListSessionClaims :many
-- The live claims taken in some sessions, by ticket key: the ticket's
-- project now and its title.
SELECT t.claim_session_id AS session_id, t.id AS ticket_id, p.key AS project_key, t.number, t.title
FROM tickets t JOIN projects p ON p.id = t.project_id
WHERE t.claim_session_id IN (sqlc.slice('ids')) AND t.claimed_by IS NOT NULL AND t.claim_expires_at > sqlc.arg(now)
ORDER BY p.key, t.number;

-- name: SessionsMark :one
-- What the live stream compares to wake pages on a session change that
-- wrote no event (a touch that changed waiting or doing): the count and
-- the newest change, start and end.
SELECT CAST(CAST(COUNT(*) AS TEXT) || '|' || COALESCE(MAX(changed_at), '') || '|' || COALESCE(MAX(started_at), '') || '|' || COALESCE(MAX(ended_at), '') AS TEXT) AS mark
FROM sessions;

-- name: CountLiveSessions :one
-- The sessions not ended: while there are any, the live stream wakes pages
-- once a minute so a quiet state and the ages stay current.
SELECT COUNT(*) FROM sessions WHERE ended_at IS NULL;

-- name: PruneSessions :execrows
-- Ended sessions past keeping; a claim's session reference is set NULL.
DELETE FROM sessions WHERE ended_at IS NOT NULL AND ended_at < ?;

-- name: ListNowDecisions :many
-- Of the given decisions, the open ones the owner can answer (a question
-- or an approval, not an assumption, in a project not archived), each with the first ticket it
-- names by number, in its project now ('' and 0 for none): what Now reads
-- for sessions waiting on decisions (ruling Z-R4).
SELECT d.id, d.kind, d.subject, d.question,
       CAST(COALESCE(tp.key, '') AS TEXT) AS ticket_project_key,
       CAST(COALESCE(t.number, 0) AS INTEGER) AS ticket_number,
       CAST(COALESCE(t.title, '') AS TEXT) AS ticket_title
FROM decisions d
JOIN projects dp ON dp.id = d.project_id
LEFT JOIN tickets t ON t.id = (
    SELECT dt.ticket_id FROM decision_tickets dt JOIN tickets x ON x.id = dt.ticket_id
    WHERE dt.decision_id = d.id ORDER BY x.number, x.id LIMIT 1)
LEFT JOIN projects tp ON tp.id = t.project_id
WHERE d.id IN (sqlc.slice('ids')) AND d.state = 'open' AND d.kind IN ('question', 'approval') AND d.basis <> 'assumed'
  AND dp.archived_at IS NULL
ORDER BY d.id;
