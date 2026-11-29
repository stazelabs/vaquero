-- +goose Up
-- Run W (VAQ-137, rulings W-R1, W-R11 to W-R16, W-R24): runs. A run is a
-- named set of a project's tickets worked on one branch and merged
-- together. Its name is unique in its project, lower-case letters, digits
-- and hyphens; its branch defaults to the name. merged_head is the commit
-- the sweep found in main ('' while unmerged, W-R14): what "unmerged"
-- means to every rule (one unmerged run per ticket, two unmerged runs never
-- share a branch, a ticket in one doesn't move to another project).
CREATE TABLE runs (
    id          TEXT PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects (id),
    name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 40),
    branch      TEXT NOT NULL CHECK (length(branch) BETWEEN 1 AND 200),
    created_by  TEXT NOT NULL REFERENCES actors (id),
    created_at  TEXT NOT NULL,
    merged_head TEXT NOT NULL DEFAULT '',
    UNIQUE (project_id, name)
);
-- Two unmerged runs of a project never share a branch (core refuses it
-- first, naming the run that has it).
CREATE UNIQUE INDEX runs_open_branch ON runs (project_id, branch) WHERE merged_head = '';

-- A run's tickets, in the order they joined. A ticket is in at most one
-- unmerged run (core); merged runs keep theirs.
CREATE TABLE run_tickets (
    run_id    TEXT NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    ticket_id TEXT NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    position  INTEGER NOT NULL,
    added_at  TEXT NOT NULL,
    PRIMARY KEY (run_id, ticket_id)
);
CREATE INDEX run_tickets_ticket ON run_tickets (ticket_id);

-- decisions.run_id stays the run's name, not the foreign key 0009's
-- comment foresaw (W-R1): a decision asked naming a run before the run was
-- made lists under it once it is, and a removed run's decisions keep the
-- name. head is the branch head a merge approval pinned when asked (W-R4);
-- tag is a release approval's version tag (W-R16). Both '' otherwise.
ALTER TABLE decisions ADD COLUMN head TEXT NOT NULL DEFAULT '';
ALTER TABLE decisions ADD COLUMN tag TEXT NOT NULL DEFAULT '';
CREATE INDEX decisions_run ON decisions (project_id, run_id) WHERE run_id IS NOT NULL;

-- The runs a release approval covers, each with its merged head as asked
-- (W-R16).
CREATE TABLE release_runs (
    decision_id TEXT NOT NULL REFERENCES decisions (id),
    run_id      TEXT NOT NULL REFERENCES runs (id),
    head        TEXT NOT NULL,
    PRIMARY KEY (decision_id, run_id)
);
CREATE INDEX release_runs_run ON release_runs (run_id);

-- +goose Down
SELECT 1;
