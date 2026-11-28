-- +goose Up
-- Run Y (VAQ-234): agent sessions. A session is one agent harness at work
-- (rulings Y-R1 to Y-R4): presence, not a tracker record, so it is never
-- exported. Core writes it; start, end and lapse each write one event,
-- while a touch (seen_at, waiting, waiting_on, doing) writes none.
-- name is unique among live sessions (claude, claude-2, …); harness_pid is
-- the harness process the bridge runs under, matched against a hook's
-- ancestors (Y-R2). waiting is what the session waits on, waiting_on the
-- decision ids it waits for (a JSON array, or ''), doing a short line of
-- what it does; changed_at moves only when one of those three changes.
-- harness_session is the harness's own session id, recorded from the first
-- hook matched to the session by ancestry; a hook naming another id then
-- doesn't match it ('' until recorded).
CREATE TABLE sessions (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    actor_id    TEXT NOT NULL REFERENCES actors (id),
    harness     TEXT NOT NULL DEFAULT '',
    model       TEXT NOT NULL DEFAULT '',
    harness_pid INTEGER NOT NULL DEFAULT 0,
    harness_session TEXT NOT NULL DEFAULT '',
    worktree    TEXT NOT NULL DEFAULT '',
    repo_root   TEXT NOT NULL DEFAULT '',
    branch      TEXT NOT NULL DEFAULT '',
    project_id  TEXT REFERENCES projects (id) ON DELETE SET NULL,
    started_at  TEXT NOT NULL,
    seen_at     TEXT NOT NULL,
    ended_at    TEXT,
    waiting     TEXT NOT NULL DEFAULT '' CHECK (waiting IN ('', 'input', 'permission', 'decision')),
    waiting_on  TEXT NOT NULL DEFAULT '',
    doing       TEXT NOT NULL DEFAULT '' CHECK (length(doing) <= 120),
    changed_at  TEXT NOT NULL
);
CREATE UNIQUE INDEX sessions_live_name ON sessions (name) WHERE ended_at IS NULL;
CREATE INDEX sessions_live_seen ON sessions (seen_at) WHERE ended_at IS NULL;

-- The session a claim was taken in. It goes with the claim: whatever ends
-- the claim (unclaim, a lapse, done or cancelled, a new assignee) clears
-- claimed_by, and this trigger clears the session with it.
ALTER TABLE tickets ADD COLUMN claim_session_id TEXT REFERENCES sessions (id) ON DELETE SET NULL;

-- +goose StatementBegin
CREATE TRIGGER tickets_claim_session_ends AFTER UPDATE OF claimed_by ON tickets
WHEN NEW.claimed_by IS NULL AND NEW.claim_session_id IS NOT NULL
BEGIN
    UPDATE tickets SET claim_session_id = NULL WHERE id = NEW.id;
END;
-- +goose StatementEnd

-- +goose Down
SELECT 1;
