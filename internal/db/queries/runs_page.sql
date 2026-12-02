-- name: ListRunWorkLog :many
-- Every entry of each of a run's tickets together, newest first, with the
-- author's names and the ticket's key now (VAQ-182, W-R20).
SELECT w.id, w.ticket_id, w.actor_id, w.body, w.at, w.kind,
       a.name AS author_name, a.display_name AS author_display_name,
       p.key AS project_key, t.number AS ticket_number
FROM run_tickets rt
JOIN work_log w ON w.ticket_id = rt.ticket_id
JOIN actors a ON a.id = w.actor_id
JOIN tickets t ON t.id = w.ticket_id
JOIN projects p ON p.id = t.project_id
WHERE rt.run_id = sqlc.arg(run_id)
ORDER BY w.at DESC, w.id DESC
LIMIT sqlc.arg(max);

-- name: ListRunReleaseDecisions :many
-- The release approvals naming a run, open or answered (release_runs).
SELECT d.* FROM release_runs rr JOIN decisions d ON d.id = rr.decision_id
WHERE rr.run_id = ?
ORDER BY d.asked_at, d.id;

-- name: ListRunSessions :many
-- The live sessions on a run's branch in its project's repository (run Y's
-- sessions; runs store no worktree, W-R20).
SELECT id, name, worktree FROM sessions
WHERE ended_at IS NULL AND branch = sqlc.arg(branch) AND repo_root = sqlc.arg(repo_root)
ORDER BY started_at, id;
