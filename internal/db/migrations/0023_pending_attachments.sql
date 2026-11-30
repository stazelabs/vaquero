-- +goose Up
-- Run AD (VAQ-6, ruling AD-R12): pending attachments. A file pasted into
-- the new-ticket form is uploaded before its ticket exists; its row waits
-- here under the form's draft id until CreateTicket moves the draft's rows
-- (the same actor's, in the same project) into attachments, keeping each
-- id and blob key, so no bytes move. Shaped like attachments, with the
-- draft and project in place of the ticket. Core writes it with no event;
-- the sweep deletes rows older than core.PendingKeep. Never exported.
-- (0021 is Run AC's audits, 0022 Run AB's views.)
CREATE TABLE pending_attachments (
    id           TEXT PRIMARY KEY,
    draft_id     TEXT NOT NULL,
    project_id   TEXT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    uploaded_by  TEXT NOT NULL REFERENCES actors (id),
    name         TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size         INTEGER NOT NULL,
    blob_key     TEXT NOT NULL UNIQUE,
    created_at   TEXT NOT NULL
);
CREATE INDEX pending_attachments_draft ON pending_attachments (draft_id);
CREATE INDEX pending_attachments_created ON pending_attachments (created_at);

-- +goose Down
SELECT 1;
