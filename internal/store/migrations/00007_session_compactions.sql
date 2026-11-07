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

DROP TABLE session_compactions;
