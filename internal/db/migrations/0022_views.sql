-- +goose Up
-- Run AB (VAQ-178, ruling AB-R8): saved views. A view is a list's canonical
-- query (board.Filter.Query: filters, project= ids, by, sort) kept under a
-- name, its own actor's alone. Core writes it, one view.* event each. A
-- deleted project leaves its views alone: its id matches nothing.
-- (0021 is Run AC's audits.)
CREATE TABLE views (
    id         TEXT PRIMARY KEY,
    actor_id   TEXT NOT NULL REFERENCES actors (id),
    name       TEXT NOT NULL,
    query      TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX views_actor ON views (actor_id);

-- +goose Down
SELECT 1;
