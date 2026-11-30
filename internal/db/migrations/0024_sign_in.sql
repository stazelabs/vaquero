-- +goose Up
-- Run AE (VAQ-267, rulings AE-R3 to AE-R5): the owner's sign-in in hosted
-- mode. Two tables, neither ever exported (the archive leaves them out).
--
-- users (id TEXT PK, actor_id TEXT NOT NULL UNIQUE REFERENCES actors(id),
-- password_hash TEXT NOT NULL, password_set_at TEXT NOT NULL,
-- sessions_valid_after TEXT NOT NULL): the owner's password as an argon2id
-- PHC string, one row per human actor (VAQ-104 extends it to more people).
-- Core writes it (SetPassword, one owner.password_set event). A browser
-- session made before sessions_valid_after is refused.
--
-- web_sessions (token TEXT PRIMARY KEY, data BLOB NOT NULL, expiry REAL NOT
-- NULL, index on expiry): the signed-in browsers, in the layout the scs
-- sqlite3 store reads and writes. Written by that store and by core's
-- SetPassword and EndSignIns, which delete every row. Not a record, so no
-- event for a sign-in or a sign-out.
CREATE TABLE users (
    id                   TEXT PRIMARY KEY,
    actor_id             TEXT NOT NULL UNIQUE REFERENCES actors (id),
    password_hash        TEXT NOT NULL,
    password_set_at      TEXT NOT NULL,
    sessions_valid_after TEXT NOT NULL
);

CREATE TABLE web_sessions (
    token  TEXT PRIMARY KEY,
    data   BLOB NOT NULL,
    expiry REAL NOT NULL
);

CREATE INDEX web_sessions_expiry ON web_sessions (expiry);

-- +goose Down
SELECT 1;
