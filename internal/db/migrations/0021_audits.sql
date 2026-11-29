-- +goose Up
-- Run AC (VAQ-105, rulings AC-R1, AC-R2, AC-R6): the audit record. One row
-- per audit run (qa, hygiene, continuity or docs) of a project: when, by
-- whom, the commit it looked at and a note. audit_tickets keeps the tickets
-- it filed, in the order given, after one moves to another project (the
-- answer shows each by its key now); a deleted ticket drops out. commit_sha
-- is the column because commit is an SQL keyword.
CREATE TABLE audits (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects (id),
    kind       TEXT NOT NULL CHECK (kind IN ('qa', 'hygiene', 'continuity', 'docs')),
    at         TEXT NOT NULL,
    actor_id   TEXT NOT NULL REFERENCES actors (id),
    commit_sha TEXT NOT NULL DEFAULT '' CHECK (length(commit_sha) <= 64),
    note       TEXT NOT NULL DEFAULT '' CHECK (length(note) <= 500)
);
CREATE INDEX audits_project_kind ON audits (project_id, kind, at);

CREATE TABLE audit_tickets (
    audit_id  TEXT NOT NULL REFERENCES audits (id) ON DELETE CASCADE,
    ticket_id TEXT NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    position  INTEGER NOT NULL,
    PRIMARY KEY (audit_id, ticket_id)
);
CREATE INDEX audit_tickets_ticket ON audit_tickets (ticket_id);

-- +goose Down
SELECT 1;
