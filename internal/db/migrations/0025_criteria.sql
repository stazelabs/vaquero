-- +goose Up
-- Run AF (VAQ-331): acceptance criteria, tracked. Core marks the list items
-- under a ticket's "Acceptance criteria" heading with "AC-{n}: " on each
-- description save, numbering them from tickets.next_ac (per ticket, never
-- reused), and keeps one criteria row per number. No existing ticket is
-- rewritten here: its criteria are taken up on its next description save.
--
-- criteria: the text as last saved, its form (a plain line, or gwt: Given,
-- When, Then lines), its state (open, met, waived, or removed when its item
-- left the text; the row and its evidence stay). marked_by is who marked it
-- met or waived (NULL while open): the owner or that actor reopens it. A
-- state change doesn't touch the ticket's version or updated_at; the row
-- has its own updated_by and updated_at.
--
-- criterion_evidence: append-only, what a criterion was marked met or
-- waived with: a test (path:Name), a commit (hex), a review (a decision id
-- in the ticket's project) or a note. Whether a test, commit or review
-- checks out is worked out on read, never stored.
ALTER TABLE tickets ADD COLUMN next_ac INTEGER NOT NULL DEFAULT 1;

CREATE TABLE criteria (
    ticket_id  TEXT NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    number     INTEGER NOT NULL CHECK (number >= 1),
    text       TEXT NOT NULL,
    form       TEXT NOT NULL CHECK (form IN ('line', 'gwt')),
    state      TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'met', 'waived', 'removed')),
    marked_by  TEXT REFERENCES actors (id),
    updated_by TEXT NOT NULL REFERENCES actors (id),
    updated_at TEXT NOT NULL,
    PRIMARY KEY (ticket_id, number)
);

CREATE TABLE criterion_evidence (
    id        TEXT PRIMARY KEY,
    ticket_id TEXT NOT NULL,
    number    INTEGER NOT NULL,
    kind      TEXT NOT NULL CHECK (kind IN ('test', 'commit', 'review', 'note')),
    target    TEXT NOT NULL CHECK (length(trim(target)) BETWEEN 1 AND 2000),
    by        TEXT NOT NULL REFERENCES actors (id),
    at        TEXT NOT NULL,
    FOREIGN KEY (ticket_id, number) REFERENCES criteria (ticket_id, number) ON DELETE CASCADE
);

CREATE INDEX criterion_evidence_criterion ON criterion_evidence (ticket_id, number);

-- +goose Down
SELECT 1;
