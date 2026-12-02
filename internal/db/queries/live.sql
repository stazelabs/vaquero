-- Live (VAQ-176, run X): what the Live page counts, each read once across
-- every project.

-- name: ListLiveFlow :many
-- Per project not archived: tickets in an in-progress or in-review status,
-- and tickets now in a done status since the day's and the week's start
-- (status_changed_at, UTC; a ticket reopened since doesn't count).
SELECT p.id AS project_id,
       CAST(coalesce(sum(s.category IN ('in_progress', 'in_review')), 0) AS INTEGER) AS in_flight,
       CAST(coalesce(sum(s.category = 'done' AND t.status_changed_at >= sqlc.arg(day)), 0) AS INTEGER) AS done_today,
       CAST(coalesce(sum(s.category = 'done' AND t.status_changed_at >= sqlc.arg(week)), 0) AS INTEGER) AS done_week
FROM projects p
LEFT JOIN tickets t ON t.project_id = p.id
LEFT JOIN statuses s ON s.id = t.status_id
WHERE p.archived_at IS NULL
GROUP BY p.id;

-- name: CountInboxByProject :many
-- CountInbox's two counts for each project not archived, so the rows sum
-- to CountInbox.
SELECT p.id AS project_id,
       CAST((SELECT count(*) FROM decisions d
             WHERE d.project_id = p.id AND d.state = 'open' AND d.kind IN ('question', 'approval') AND d.basis <> 'assumed')
          + (SELECT count(*) FROM tickets t JOIN statuses s ON s.id = t.status_id
             WHERE t.project_id = p.id AND s.category = 'in_review' AND p.workflow = 1) AS INTEGER) AS n
FROM projects p
WHERE p.archived_at IS NULL;

-- name: ListLooseClaims :many
-- Live claims no live session holds (none recorded, or its session ended
-- or lapsed while the lease runs), in projects not archived: the
-- claimant's shown name, the ticket and its project now, the lease's end,
-- the newest ticket.claimed event's time and the ticket's newest event's
-- time (each through events_ticket), by key.
SELECT coalesce(nullif(a.display_name, ''), a.name) AS agent_name,
       t.id AS ticket_id, p.id AS project_id, p.key AS project_key, t.number, t.title, t.claim_expires_at,
       CAST(coalesce((SELECT e.at FROM events e WHERE e.ticket_id = t.id AND e.kind = 'ticket.claimed'
                      ORDER BY e.seq DESC LIMIT 1), '') AS TEXT) AS claimed_at,
       CAST(coalesce((SELECT e.at FROM events e WHERE e.ticket_id = t.id ORDER BY e.seq DESC LIMIT 1), '') AS TEXT) AS last_at
FROM tickets t
JOIN actors a ON a.id = t.claimed_by
JOIN projects p ON p.id = t.project_id
WHERE t.claimed_by IS NOT NULL AND t.claim_expires_at > sqlc.arg(now) AND p.archived_at IS NULL
  AND (t.claim_session_id IS NULL OR NOT EXISTS (
        SELECT 1 FROM sessions s
        WHERE s.id = t.claim_session_id AND s.ended_at IS NULL AND s.seen_at > sqlc.arg(live_after)))
ORDER BY p.key, t.number;
