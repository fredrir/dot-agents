-- +goose Up
CREATE TABLE dialogs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    team_id         TEXT    NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    agent_id        TEXT    NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    agent_epoch     INTEGER NOT NULL,
    request_id      TEXT    NOT NULL,
    method          TEXT    NOT NULL,
    request         TEXT    NOT NULL,
    stage           TEXT    NOT NULL,
    status          TEXT    NOT NULL,
    responder_epoch INTEGER NOT NULL DEFAULT 0,
    answered_by     TEXT    NOT NULL DEFAULT '',
    answer          TEXT    NOT NULL DEFAULT '',
    deadline        INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    resolved_at     INTEGER
);

CREATE INDEX dialogs_pending ON dialogs (agent_id) WHERE status = 'pending';

-- +goose Down
DROP TABLE dialogs;
