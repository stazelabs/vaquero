-- +goose Up
-- Run X (VAQ-176, ruling X-R15): Activity's filters. who= reads
-- events by actor, kind= by kind, from= and to= by instant; each is read in
-- sequence order, so each index ends in seq (the instant's rowid is the
-- sequence). events_claim_lapsed (0015) stays.
CREATE INDEX events_actor ON events (actor_id, seq);
CREATE INDEX events_kind ON events (kind, seq);
CREATE INDEX events_at ON events (at);

-- +goose Down
SELECT 1;
