-- +goose Up
-- Run AH: a project's brief, its trail of decisions and where work stopped.
-- One migration for the run's three tickets; only internal/core writes
-- these tables and columns.
--
-- briefs (VAQ-344): a project's brief, at most one per project: what it
-- is, who it is for, its constraints and its first architectural choices,
-- in Markdown. brief_revisions keeps every revision, the current one
-- included, as plan_revisions does for plans (0009).
--
-- decisions.basis and decisions.source (VAQ-345): how a decision on the
-- trail stands. basis is '' (asked or ruled as before), 'assumed' (a call
-- made without the owner, open to overruling) or 'found' (read from
-- somewhere); source says where, at most 500 characters, '' for none.
--
-- work_log.kind (VAQ-346): '' for an ordinary entry, 'next' for where the
-- work stopped and what comes next.
CREATE TABLE briefs (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL UNIQUE REFERENCES projects (id),
    revision   INTEGER NOT NULL CHECK (revision >= 1),
    body       TEXT NOT NULL CHECK (length(body) <= 200000),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL REFERENCES actors (id)
);

CREATE TABLE brief_revisions (
    brief_id TEXT NOT NULL REFERENCES briefs (id),
    revision INTEGER NOT NULL CHECK (revision >= 1),
    body     TEXT NOT NULL CHECK (length(body) <= 200000),
    at       TEXT NOT NULL,
    actor_id TEXT NOT NULL REFERENCES actors (id),
    PRIMARY KEY (brief_id, revision)
);

ALTER TABLE decisions ADD COLUMN basis TEXT NOT NULL DEFAULT '' CHECK (basis IN ('', 'assumed', 'found'));
ALTER TABLE decisions ADD COLUMN source TEXT NOT NULL DEFAULT '' CHECK (length(source) <= 500);

ALTER TABLE work_log ADD COLUMN kind TEXT NOT NULL DEFAULT '' CHECK (kind IN ('', 'next'));

-- +goose Down
SELECT 1;
