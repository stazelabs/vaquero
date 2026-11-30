-- name: ListBoardTickets :many
-- A project's tickets for the board and list views. Every filter is
-- optional (NULL means any). ready: a todo ticket, unassigned and unclaimed, with no open
-- blocker, no open sub-ticket and no ancestor with an open blocker. epic_ready
-- (V-R19, Work this): the same, but with open sub-tickets, under the one
-- rule the work prompt's step 1 states (VAQ-256, VAQ-259): every open
-- sub-ticket, at any depth, must be unassigned and unclaimed, give no
-- readiness reason, and have no open blocker (one not done or cancelled)
-- from outside the epic. Here: depth up to 16 (sub), a blocker anywhere in
-- the subtree is inside, a cancelled blocker blocks nothing, and no open
-- sub-ticket is assigned or claimed. The readiness reason needs the
-- workflow and git, so ticketWork checks it after (ListOpenTodoDescendants).
-- ticket_id and parent_id narrow it to one
-- ticket or one ticket's sub-tickets, for the API's ticket answer.
WITH RECURSIVE down(id, depth, root, blocker_id) AS (
    -- Ruling S-R3 (VAQ-239): every ticket under an open one (root) with an
    -- open blocker, at most 16 levels down (readiness.MaxDepth: keep the
    -- two equal), with that blocker.
    SELECT ct.id AS id, 1 AS depth, l.to_id AS root, l.from_id AS blocker_id
    FROM ticket_links l
    JOIN tickets bt ON bt.id = l.from_id
    JOIN statuses bs ON bs.id = bt.status_id
    JOIN tickets rt ON rt.id = l.to_id
    JOIN statuses rs ON rs.id = rt.status_id
    JOIN tickets ct ON ct.parent_id = l.to_id
    WHERE l.kind = 'blocks' AND bs.category NOT IN ('done', 'cancelled')
      AND rs.category NOT IN ('done', 'cancelled')
      AND ct.project_id = sqlc.arg(project_id)
    UNION
    SELECT c.id, d.depth + 1, d.root, d.blocker_id
    FROM tickets c JOIN down d ON c.parent_id = d.id
    WHERE d.depth < 16
),
sub(root, id, depth) AS (
    -- VAQ-256: every descendant of a todo ticket (root), at most 16 levels
    -- down, the same bound as down.
    SELECT p.id, c.id, 1
    FROM tickets p
    JOIN statuses ps ON ps.id = p.status_id
    JOIN tickets c ON c.parent_id = p.id
    WHERE p.project_id = sqlc.arg(project_id) AND ps.category = 'todo'
    UNION
    SELECT s.root, c.id, s.depth + 1
    FROM tickets c JOIN sub s ON c.parent_id = s.id
    WHERE s.depth < 16
),
under_blocked(id, depth, blocker_id) AS (
    -- A blocker inside the blocked ticket's own subtree (a sub-ticket to
    -- do first) holds back only its parent, never the subtree.
    SELECT d.id, d.depth, d.blocker_id FROM down d
    WHERE NOT EXISTS (SELECT 1 FROM down x WHERE x.root = d.root AND x.id = d.blocker_id)
)
SELECT t.id, t.number, t.title, t.priority, t.status_id, t.position, t.status_changed_at, t.version, t.tier,
       s.name AS status_name, s.category AS status_category,
       coalesce(nullif(a.display_name, ''), a.name, '') AS assignee_name, coalesce(a.kind, '') AS assignee_kind,
       coalesce(nullif(ca.display_name, ''), ca.name, '') AS claimant_name, coalesce(ca.kind, '') AS claimant_kind,
       coalesce(t.claim_expires_at, '') AS claim_expires_at,
       coalesce(t.claimed_by, '') AS claimant_id,
       coalesce(t.assignee_id, '') AS assignee_id,
       coalesce(t.milestone_id, '') AS milestone_id,
       coalesce(ms.name, '') AS milestone_name,
       coalesce(ms.due_on, '') AS milestone_due,
       -- W-R21: the ticket's unmerged run (at most one) and its maker.
       CAST(coalesce((SELECT r.name FROM run_tickets rt JOIN runs r ON r.id = rt.run_id
                      WHERE rt.ticket_id = t.id AND r.merged_head = ''), '') AS TEXT) AS run_name,
       CAST(coalesce((SELECT coalesce(nullif(ma.display_name, ''), ma.name) FROM run_tickets rt
                      JOIN runs r ON r.id = rt.run_id JOIN actors ma ON ma.id = r.created_by
                      WHERE rt.ticket_id = t.id AND r.merged_head = ''), '') AS TEXT) AS run_maker,
       CAST(s.category = 'todo' AND t.assignee_id IS NULL AND t.claimed_by IS NULL
            AND NOT EXISTS (
                SELECT 1 FROM ticket_links l
                JOIN tickets bt ON bt.id = l.from_id
                JOIN statuses bs ON bs.id = bt.status_id
                WHERE l.to_id = t.id AND l.kind = 'blocks' AND bs.category NOT IN ('done', 'cancelled'))
            AND NOT EXISTS (
                SELECT 1 FROM tickets ct
                JOIN statuses cs ON cs.id = ct.status_id
                WHERE ct.parent_id = t.id AND cs.category NOT IN ('done', 'cancelled'))
            AND t.id NOT IN (SELECT id FROM under_blocked)
       AS BOOLEAN) AS ready,
       CAST(s.category = 'todo' AND t.assignee_id IS NULL AND t.claimed_by IS NULL
            AND NOT EXISTS (
                SELECT 1 FROM ticket_links l
                JOIN tickets bt ON bt.id = l.from_id
                JOIN statuses bs ON bs.id = bt.status_id
                WHERE l.to_id = t.id AND l.kind = 'blocks' AND bs.category NOT IN ('done', 'cancelled'))
            AND EXISTS (
                SELECT 1 FROM tickets ct
                JOIN statuses cs ON cs.id = ct.status_id
                WHERE ct.parent_id = t.id AND cs.category NOT IN ('done', 'cancelled'))
            AND NOT EXISTS (
                SELECT 1 FROM sub u
                JOIN tickets ct ON ct.id = u.id
                JOIN statuses cs ON cs.id = ct.status_id
                JOIN ticket_links l ON l.to_id = ct.id AND l.kind = 'blocks'
                JOIN tickets bt ON bt.id = l.from_id
                JOIN statuses bs ON bs.id = bt.status_id
                WHERE u.root = t.id AND cs.category NOT IN ('done', 'cancelled')
                  AND bs.category NOT IN ('done', 'cancelled')
                  AND bt.id NOT IN (SELECT x.id FROM sub x WHERE x.root = t.id))
            AND NOT EXISTS (
                SELECT 1 FROM sub u
                JOIN tickets ct ON ct.id = u.id
                JOIN statuses cs ON cs.id = ct.status_id
                WHERE u.root = t.id AND cs.category NOT IN ('done', 'cancelled')
                  AND (ct.assignee_id IS NOT NULL OR ct.claimed_by IS NOT NULL))
            AND t.id NOT IN (SELECT id FROM under_blocked)
       AS BOOLEAN) AS epic_ready
FROM tickets t
JOIN statuses s ON s.id = t.status_id
LEFT JOIN actors a ON a.id = t.assignee_id
LEFT JOIN actors ca ON ca.id = t.claimed_by
LEFT JOIN milestones ms ON ms.id = t.milestone_id
WHERE t.project_id = sqlc.arg(project_id)
  AND (sqlc.narg(ticket_id) IS NULL OR t.id = sqlc.narg(ticket_id))
  AND (sqlc.narg(parent_id) IS NULL OR t.parent_id = sqlc.narg(parent_id))
  AND (sqlc.narg(assignee_id) IS NULL OR t.assignee_id = sqlc.narg(assignee_id))
  AND (sqlc.narg(assignee_kind) IS NULL OR a.kind = sqlc.narg(assignee_kind))
  AND (sqlc.narg(priority) IS NULL OR t.priority = sqlc.narg(priority))
  AND (sqlc.narg(milestone_id) IS NULL OR t.milestone_id = sqlc.narg(milestone_id))
  AND (CAST(sqlc.arg(no_milestone) AS BOOLEAN) = 0 OR t.milestone_id IS NULL)
  AND (sqlc.narg(tag) IS NULL OR EXISTS (
        SELECT 1 FROM ticket_tags tt JOIN tags g ON g.id = tt.tag_id
        WHERE tt.ticket_id = t.id AND g.name = sqlc.narg(tag)))
ORDER BY s.position, t.position;

-- name: ListOpenTodoDescendants :many
-- The open todo tickets under root_id, at most 16 levels down (the bound of
-- ListBoardTickets' sub): the ones whose readiness an epic's Work this
-- checks (VAQ-259).
WITH RECURSIVE sub(id, depth) AS (
    SELECT c.id, 1 FROM tickets c WHERE c.parent_id = sqlc.arg(root_id)
    UNION
    SELECT c.id, s.depth + 1 FROM tickets c JOIN sub s ON c.parent_id = s.id WHERE s.depth < 16
)
SELECT t.id FROM sub u
JOIN tickets t ON t.id = u.id
JOIN statuses s ON s.id = t.status_id
WHERE s.category = 'todo'
ORDER BY t.id;

-- name: ListMilestoneProgress :many
-- Per milestone: tickets done, and all tickets except cancelled ones.
SELECT m.id, m.name, m.due_on, m.closed_at,
       CAST(coalesce(sum(s.category = 'done'), 0) AS INTEGER) AS done,
       CAST(coalesce(sum(s.category <> 'cancelled'), 0) AS INTEGER) AS total
FROM milestones m
LEFT JOIN tickets t ON t.milestone_id = m.id
LEFT JOIN statuses s ON s.id = t.status_id
WHERE m.project_id = ?
GROUP BY m.id
ORDER BY m.closed_at IS NOT NULL, m.due_on IS NULL, m.due_on, m.name;

-- name: CountOpenWithoutMilestone :one
SELECT count(*) FROM tickets t JOIN statuses s ON s.id = t.status_id
WHERE t.project_id = ? AND t.milestone_id IS NULL AND s.category NOT IN ('done', 'cancelled');

-- name: ListOpenBlockers :many
-- For the Focus view's waiting reasons: each of a project's tickets with
-- an open blocker (from any project), and that blocker's key.
SELECT l.to_id AS ticket_id, bp.key AS blocker_project, bt.number AS blocker_number
FROM ticket_links l
JOIN tickets t ON t.id = l.to_id
JOIN tickets bt ON bt.id = l.from_id
JOIN statuses bs ON bs.id = bt.status_id
JOIN projects bp ON bp.id = bt.project_id
WHERE t.project_id = ? AND l.kind = 'blocks' AND bs.category NOT IN ('done', 'cancelled')
ORDER BY l.to_id, bp.key, bt.number;

-- name: ListAncestorBlockers :many
-- For the Focus view's waiting reasons (S-R3): each of a project's tickets
-- under an ancestor with an open blocker, that blocker's key, and how many
-- levels up the blocked ancestor is (1 is the parent).
WITH RECURSIVE down(id, depth, root, blocker_id) AS (
    -- Ruling S-R3 (VAQ-239): every ticket under an open one (root) with an
    -- open blocker, at most 16 levels down (readiness.MaxDepth: keep the
    -- two equal), with that blocker.
    SELECT ct.id AS id, 1 AS depth, l.to_id AS root, l.from_id AS blocker_id
    FROM ticket_links l
    JOIN tickets bt ON bt.id = l.from_id
    JOIN statuses bs ON bs.id = bt.status_id
    JOIN tickets rt ON rt.id = l.to_id
    JOIN statuses rs ON rs.id = rt.status_id
    JOIN tickets ct ON ct.parent_id = l.to_id
    WHERE l.kind = 'blocks' AND bs.category NOT IN ('done', 'cancelled')
      AND rs.category NOT IN ('done', 'cancelled')
      AND ct.project_id = ?
    UNION
    SELECT c.id, d.depth + 1, d.root, d.blocker_id
    FROM tickets c JOIN down d ON c.parent_id = d.id
    WHERE d.depth < 16
),
under_blocked(id, depth, blocker_id) AS (
    -- A blocker inside the blocked ticket's own subtree (a sub-ticket to
    -- do first) holds back only its parent, never the subtree.
    SELECT d.id, d.depth, d.blocker_id FROM down d
    WHERE NOT EXISTS (SELECT 1 FROM down x WHERE x.root = d.root AND x.id = d.blocker_id)
)
SELECT u.id AS ticket_id, bp.key AS blocker_project, bt.number AS blocker_number, CAST(u.depth AS INTEGER) AS depth
FROM under_blocked u
JOIN tickets bt ON bt.id = u.blocker_id
JOIN projects bp ON bp.id = bt.project_id
ORDER BY u.id, u.depth, bp.key, bt.number;

-- name: ListParentsWithOpenSubTickets :many
-- For the Focus view's waiting reasons: a project's tickets with an open
-- sub-ticket (sub-tickets share their parent's project).
SELECT DISTINCT CAST(ct.parent_id AS TEXT) AS parent_id
FROM tickets ct
JOIN statuses cs ON cs.id = ct.status_id
WHERE ct.project_id = ? AND ct.parent_id IS NOT NULL AND cs.category NOT IN ('done', 'cancelled')
ORDER BY 1;

-- name: ListMyWork :many
-- My work (VAQ-171, ruling T-R3): the actor's open tickets (not done, not
-- cancelled) in projects not archived, by project name, then priority
-- (urgent first, none last), then the newest change first.
SELECT t.id, t.number, t.title, t.priority, t.version,
       p.id AS project_id, p.key AS project_key, p.name AS project_name, p.icon_kind, p.icon_glyph,
       s.name AS status_name,
       coalesce(nullif(ca.display_name, ''), ca.name, '') AS claimant_name, coalesce(ca.kind, '') AS claimant_kind,
       coalesce(t.claim_expires_at, '') AS claim_expires_at,
       coalesce(t.claimed_by, '') AS claimant_id
FROM tickets t
JOIN projects p ON p.id = t.project_id
JOIN statuses s ON s.id = t.status_id
LEFT JOIN actors ca ON ca.id = t.claimed_by
WHERE t.assignee_id = ? AND p.archived_at IS NULL AND s.category NOT IN ('done', 'cancelled')
ORDER BY p.name, p.key, CASE WHEN t.priority = 0 THEN 5 ELSE t.priority END, t.updated_at DESC, t.number;

-- name: ListInboxReview :many
-- The inbox's Review (ruling T-R5): every ticket in an in-review status of
-- a workflow-on project not archived, the longest waiting first, with who
-- last moved it (its newest status change, else who created or moved it
-- to this project).
SELECT t.id, t.number, t.title, t.priority, t.status_changed_at,
       p.id AS project_id, p.key AS project_key, s.name AS status_name,
       CAST(coalesce((SELECT coalesce(nullif(a.display_name, ''), a.name) FROM events e
                 JOIN actors a ON a.id = e.actor_id
                 WHERE e.ticket_id = t.id AND (e.kind IN ('ticket.created', 'ticket.moved')
                   OR (e.kind = 'ticket.updated' AND json_extract(e.payload, '$.changes.status') IS NOT NULL))
                 ORDER BY e.seq DESC LIMIT 1), '') AS TEXT) AS moved_by
FROM tickets t
JOIN projects p ON p.id = t.project_id
JOIN statuses s ON s.id = t.status_id
WHERE s.category = 'in_review' AND p.workflow = 1 AND p.archived_at IS NULL
ORDER BY t.status_changed_at, p.key, t.number;

-- name: ListRecentLapses :many
-- The inbox's Check (ruling T-R5): claims that lapsed since the given
-- instant (events_claim_lapsed) on tickets not done or cancelled, in
-- projects not archived, oldest first.
SELECT e.seq, e.at, coalesce(nullif(a.display_name, ''), a.name) AS agent_name,
       t.id AS ticket_id, t.number, t.title, p.id AS project_id, p.key AS project_key,
       CAST(t.claimed_by IS NOT NULL AS INTEGER) AS claimed_now
FROM events e
JOIN actors a ON a.id = e.actor_id
JOIN tickets t ON t.id = e.ticket_id
JOIN projects p ON p.id = t.project_id
JOIN statuses s ON s.id = t.status_id
WHERE e.kind = 'ticket.claim_lapsed' AND e.at >= sqlc.arg(since)
  AND s.category NOT IN ('done', 'cancelled') AND p.archived_at IS NULL
ORDER BY e.seq;
