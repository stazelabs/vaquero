-- The needs-a-plan queue (VAQ-222): GET /api/v1/ready?work=plan.

-- name: ListPlanCandidates :many
-- The todo tickets of workflow-on, non-archived projects (one project when
-- project_id is given): the tickets readiness is asked about.
SELECT t.id FROM tickets t
JOIN statuses s ON s.id = t.status_id
JOIN projects p ON p.id = t.project_id
WHERE s.category = 'todo' AND p.workflow = 1 AND p.archived_at IS NULL
  AND (sqlc.narg(project_id) IS NULL OR t.project_id = sqlc.narg(project_id))
ORDER BY t.id;

-- name: ListPlanTargets :many
-- The tickets to plan, by key (keys: a JSON array): each with what the queue needs of it, and
-- whether it is open for planning (unassigned, unclaimed, not done or
-- cancelled, no open plan approval and no open question, but for an
-- assumption, naming it).
SELECT t.id, CAST(p.key || '-' || t.number AS TEXT) AS ticket_key, t.title, t.priority, t.version, t.tier, t.updated_at,
       s.name AS status_name, s.category AS status_category,
       coalesce(a.name, '') AS assignee_name, coalesce(t.claimed_by, '') AS claimed_by,
       coalesce(t.claim_expires_at, '') AS claim_expires_at
FROM tickets t
JOIN statuses s ON s.id = t.status_id
JOIN projects p ON p.id = t.project_id
LEFT JOIN actors a ON a.id = t.assignee_id
WHERE (p.key || '-' || t.number) IN (SELECT value FROM json_each(sqlc.arg(keys)))
  AND t.assignee_id IS NULL AND t.claimed_by IS NULL
  AND s.category NOT IN ('done', 'cancelled')
  AND NOT EXISTS (
      SELECT 1 FROM decisions d
      JOIN decision_tickets dt ON dt.decision_id = d.id
      WHERE dt.ticket_id = t.id AND d.state = 'open' AND d.project_id = t.project_id
        AND ((d.kind = 'question' AND d.basis <> 'assumed') OR (d.kind = 'approval' AND d.subject = 'plan')))
ORDER BY t.updated_at, t.id;
