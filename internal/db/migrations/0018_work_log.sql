-- +goose Up
-- Run V (VAQ-182, rulings V-R1, V-R9): the work log. An entry is what an
-- agent (or the owner) did on a ticket, apart from the comments, which stay
-- for questions. Append-only; core writes it, one work.logged event each.
-- An entry's session is its event's (meta.session_id), not a column here.
CREATE TABLE work_log (
    id        TEXT PRIMARY KEY,
    ticket_id TEXT NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    actor_id  TEXT NOT NULL REFERENCES actors (id),
    body      TEXT NOT NULL,
    at        TEXT NOT NULL
);

CREATE INDEX work_log_ticket ON work_log (ticket_id, at);

-- +goose Down
SELECT 1;
