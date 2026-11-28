-- +goose Up
-- VAQ-222: an answer that moves something on can be held instead. A held
-- decision is answered and waits for the owner's Go, which clears held and
-- takes the step. Older decisions are not held.
ALTER TABLE decisions ADD COLUMN held INTEGER NOT NULL DEFAULT 0 CHECK (held IN (0, 1));

-- +goose Down
SELECT 1;
