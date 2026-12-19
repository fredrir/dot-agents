-- +goose Up
CREATE TABLE teams (
    id           TEXT    PRIMARY KEY,
    cwd          TEXT    NOT NULL,
    kernel_epoch INTEGER NOT NULL DEFAULT 0,
    next_task    INTEGER NOT NULL DEFAULT 1,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);

CREATE TABLE agents (
    id               TEXT    PRIMARY KEY,
    team_id          TEXT    NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    parent_id        TEXT    REFERENCES agents (id) ON DELETE CASCADE,
    name             TEXT    NOT NULL,
    path             TEXT    NOT NULL,
    description      TEXT    NOT NULL,
    depth            INTEGER NOT NULL,
    mode             TEXT    NOT NULL,
    status           TEXT    NOT NULL,
    lease_epoch      INTEGER NOT NULL DEFAULT 0,
    session_file     TEXT    NOT NULL DEFAULT '',
    cwd              TEXT    NOT NULL,
    model            TEXT    NOT NULL DEFAULT '',
    thinking         TEXT    NOT NULL DEFAULT '',
    turns            INTEGER NOT NULL DEFAULT 0,
    tool_calls       INTEGER NOT NULL DEFAULT 0,
    input_tokens     INTEGER NOT NULL DEFAULT 0,
    output_tokens    INTEGER NOT NULL DEFAULT 0,
    cache_read       INTEGER NOT NULL DEFAULT 0,
    cache_write      INTEGER NOT NULL DEFAULT 0,
    context_tokens   INTEGER NOT NULL DEFAULT 0,
    current_tool     TEXT    NOT NULL DEFAULT '',
    last_stop_reason TEXT    NOT NULL DEFAULT '',
    last_error       TEXT    NOT NULL DEFAULT '',
    resume_pending   INTEGER NOT NULL DEFAULT 0,
    started_at       INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    UNIQUE (team_id, path)
);

CREATE INDEX agents_parent ON agents (parent_id);

CREATE TABLE inbox (
    seq          INTEGER PRIMARY KEY AUTOINCREMENT,
    team_id      TEXT    NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    agent_id     TEXT    NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    sender_id    TEXT    NOT NULL DEFAULT '',
    kind         TEXT    NOT NULL,
    body         TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    delivered_at INTEGER
);

CREATE INDEX inbox_pending ON inbox (agent_id, seq) WHERE delivered_at IS NULL;

CREATE TABLE waits (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    agent_id    TEXT    NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    lease_epoch INTEGER NOT NULL,
    call_id     TEXT    NOT NULL,
    deadline    INTEGER NOT NULL,
    created_at  INTEGER NOT NULL,
    resolved_at INTEGER,
    outcome     TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX waits_open ON waits (agent_id) WHERE resolved_at IS NULL;

CREATE TABLE tasks (
    team_id      TEXT    NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    id           TEXT    NOT NULL,
    number       INTEGER NOT NULL,
    revision     INTEGER NOT NULL,
    subject      TEXT    NOT NULL,
    description  TEXT    NOT NULL,
    status       TEXT    NOT NULL,
    owner_id     TEXT    NOT NULL DEFAULT '',
    owner_name   TEXT    NOT NULL DEFAULT '',
    blocked_by   TEXT    NOT NULL,
    write_scopes TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (team_id, id)
);

CREATE TABLE pins (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    agent_id   TEXT    NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    author     TEXT    NOT NULL,
    body       TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    removed_at INTEGER
);

CREATE TABLE receipts (
    agent_id      TEXT    PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    request_count INTEGER NOT NULL,
    captured_at   INTEGER NOT NULL,
    payload_path  TEXT    NOT NULL,
    payload_bytes INTEGER NOT NULL,
    breakdown     TEXT    NOT NULL,
    context_files TEXT    NOT NULL,
    skills        TEXT    NOT NULL,
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_read    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE journal (
    seq      INTEGER PRIMARY KEY AUTOINCREMENT,
    team_id  TEXT    NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    agent_id TEXT    NOT NULL DEFAULT '',
    at       INTEGER NOT NULL,
    kind     TEXT    NOT NULL,
    data     TEXT    NOT NULL
);

CREATE INDEX journal_agent ON journal (agent_id, seq);

-- +goose Down
DROP TABLE journal;
DROP TABLE receipts;
DROP TABLE pins;
DROP TABLE tasks;
DROP TABLE waits;
DROP TABLE inbox;
DROP TABLE agents;
DROP TABLE teams;
