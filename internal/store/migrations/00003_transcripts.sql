-- +goose Up
CREATE TABLE transcripts (
    session_id TEXT    NOT NULL,
    seq        INTEGER NOT NULL,
    team_id    TEXT    NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    agent_id   TEXT    NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    role       TEXT    NOT NULL,
    origin     TEXT    NOT NULL DEFAULT '',
    body       TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (session_id, seq)
);

CREATE INDEX transcripts_team ON transcripts (team_id);

-- +goose Down
DROP TABLE transcripts;
