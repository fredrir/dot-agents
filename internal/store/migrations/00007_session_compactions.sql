-- +goose Up
-- session_compactions records each context compaction for a transcript session.
-- The transcript itself stays append-only: a compaction is a summary plus the
-- seq of the first message that remains exact. Keeping every record (instead of
-- upserting one row) lets undo drop the newest summary and fall back to the
-- previous boundary. first_kept_time fingerprints that boundary message so a
-- rewind that reused the row cannot reactivate a stale summary.
CREATE TABLE session_compactions (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id      TEXT    NOT NULL,
    team_id         TEXT    NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    summary         TEXT    NOT NULL,
    marker          TEXT    NOT NULL DEFAULT '',
    first_kept_seq  INTEGER NOT NULL,
    first_kept_time INTEGER NOT NULL DEFAULT 0,
    tokens_before   INTEGER NOT NULL,
    messages        INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL
);

CREATE INDEX session_compactions_latest ON session_compactions (session_id, id DESC);

-- +goose Down
DROP TABLE session_compactions;
