-- Where it stopped (VAQ-346): board.LoadStopped's reads, each one query
-- however many tickets, decisions or runs.

-- name: ListLatestWorkLog :many
-- For each given ticket, its newest entry of each kind ('' and 'next'),
-- with the author's names: at most two rows a ticket.
SELECT x.ticket_id, x.kind, x.body, x.at, x.author_name, x.author_display_name
FROM (
    SELECT w.ticket_id, w.kind, w.body, w.at, a.name AS author_name, a.display_name AS author_display_name,
           row_number() OVER (PARTITION BY w.ticket_id, w.kind ORDER BY w.at DESC, w.id DESC) AS rn
    FROM work_log w JOIN actors a ON a.id = w.actor_id
    WHERE w.ticket_id IN (sqlc.slice('ids'))
) x
WHERE x.rn = 1
ORDER BY x.ticket_id, x.kind;

-- name: CountStoppedDecisions :one
-- A project's open questions and its unconfirmed assumptions (open
-- questions with basis assumed), counted apart.
SELECT CAST(count(*) FILTER (WHERE basis <> 'assumed') AS INTEGER) AS questions,
       CAST(count(*) FILTER (WHERE basis = 'assumed') AS INTEGER) AS assumed
FROM decisions
WHERE project_id = sqlc.arg(project_id) AND state = 'open' AND kind = 'question';

-- name: ListStoppedQuestions :many
-- A project's first open questions, oldest first, assumptions left out.
SELECT id, question, asked_at FROM decisions
WHERE project_id = sqlc.arg(project_id) AND state = 'open' AND kind = 'question' AND basis <> 'assumed'
ORDER BY asked_at, id
LIMIT sqlc.arg(max);

-- name: ListStoppedRuns :many
-- A project's unmerged runs, oldest first, each with the head its newest
-- merge approval pinned when asked and when ('' for none): the last
-- branch head Vaquero recorded.
SELECT r.name, r.branch, r.created_at,
       CAST(coalesce((SELECT d.head FROM decisions d
             WHERE d.project_id = r.project_id AND d.run_id = r.name AND d.kind = 'approval'
               AND d.subject = 'merge' AND d.head <> ''
             ORDER BY d.asked_at DESC, d.id DESC LIMIT 1), '') AS TEXT) AS head,
       CAST(coalesce((SELECT d.asked_at FROM decisions d
             WHERE d.project_id = r.project_id AND d.run_id = r.name AND d.kind = 'approval'
               AND d.subject = 'merge' AND d.head <> ''
             ORDER BY d.asked_at DESC, d.id DESC LIMIT 1), '') AS TEXT) AS head_at
FROM runs r
WHERE r.project_id = sqlc.arg(project_id) AND r.merged_head = ''
ORDER BY r.created_at, r.id;

-- name: ProjectLastEventAt :one
-- When the project's newest event happened, '' with none.
SELECT CAST(coalesce((SELECT e.at FROM events e WHERE e.project_id = sqlc.arg(project_id)
                      ORDER BY e.seq DESC LIMIT 1), '') AS TEXT) AS at;
