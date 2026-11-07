-- +goose Up
-- cwd_key makes the project filter part of the FTS match instead of a join
-- that runs after it. The old path joined teams for every matched row: a
-- cwd-filtered query at 100k rows spent ~180ms scanning all matches and
-- probing a text primary key per row. cwd_key is hex(cwd), a single
-- alphanumeric token, so an FTS token match is exact (hex is injective) and
-- intersects with the body doclist before bm25. The exact cwd still lives in
-- teams; nothing user-visible changes.
--
-- FTS5 cannot add a column to an existing virtual table, so this migration
-- rebuilds the table once. The rebuild copies every indexed body a second
-- time; SQLite's temp store covers the overlap on small databases, but a
-- multi-million-row ledger needs room for the copy. The added index costs one
-- long token per row plus its position, which is small next to the body copy.
DROP TRIGGER IF EXISTS transcript_fts_insert;
DROP TRIGGER IF EXISTS transcript_fts_delete;

CREATE VIRTUAL TABLE transcript_fts_new USING fts5(
    session_id UNINDEXED,
    team_id UNINDEXED,
    agent_id UNINDEXED,
    seq UNINDEXED,
    role UNINDEXED,
    origin UNINDEXED,
    created_at UNINDEXED,
    body,
    cwd_key,
    tokenize = 'unicode61 remove_diacritics 2',
    prefix = '2 3'
);

INSERT INTO transcript_fts_new
    (rowid, session_id, team_id, agent_id, seq, role, origin, created_at, body, cwd_key)
SELECT transcript_fts.rowid,
       transcript_fts.session_id,
       transcript_fts.team_id,
       transcript_fts.agent_id,
       transcript_fts.seq,
       transcript_fts.role,
       transcript_fts.origin,
       transcript_fts.created_at,
       transcript_fts.body,
       COALESCE(hex(t.cwd), '')
FROM transcript_fts
LEFT JOIN teams AS t ON t.id = transcript_fts.team_id;

DROP TABLE transcript_fts;
ALTER TABLE transcript_fts_new RENAME TO transcript_fts;

-- The insert trigger now derives cwd_key from the owning team. Every row is
-- inserted after its team exists (transcripts.team_id is a foreign key), so
-- the lookup always resolves for new rows.
-- +goose StatementBegin
CREATE TRIGGER transcript_fts_insert AFTER INSERT ON transcripts BEGIN
    INSERT INTO transcript_fts (session_id, team_id, agent_id, seq, role, origin, created_at, body, cwd_key)
    VALUES (NEW.session_id,
            NEW.team_id,
            NEW.agent_id,
            NEW.seq,
            NEW.role,
            NEW.origin,
            NEW.created_at,
            CASE WHEN json_valid(NEW.body) THEN COALESCE((
                SELECT group_concat(
                    CASE json_extract(part.value, '$.kind')
                        WHEN 'text' THEN json_extract(part.value, '$.text')
                        WHEN 'toolCall' THEN trim(COALESCE(json_extract(part.value, '$.name'), '') || ' ' ||
                                                  COALESCE(json_extract(part.value, '$.arguments'), ''))
                        WHEN 'toolResult' THEN trim(COALESCE(json_extract(part.value, '$.name'), '') || ' ' ||
                                                    COALESCE(json_extract(part.value, '$.text'), '') || ' ' ||
                                                    COALESCE(json_extract(part.value, '$.summary'), ''))
                    END, char(10))
                FROM json_each(json_extract(NEW.body, '$.parts')) AS part
                WHERE json_extract(part.value, '$.kind') IN ('text', 'toolCall', 'toolResult')
            ), '') ELSE NEW.body END,
            COALESCE(hex((SELECT cwd FROM teams WHERE id = NEW.team_id)), ''));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER transcript_fts_delete AFTER DELETE ON transcripts BEGIN
    DELETE FROM transcript_fts WHERE session_id = OLD.session_id AND seq = OLD.seq;
END;
-- +goose StatementEnd

-- SetTeamCwd is the only way a conversation changes project. Rewriting the
-- affected team's cwd_key is a full scan of the FTS table because team_id is
-- UNINDEXED, but moves are rare and this keeps the filter exact. The WHEN
-- guard skips the common UpsertTeam touch, which only refreshes updated_at.
-- +goose StatementBegin
CREATE TRIGGER teams_fts_cwd AFTER UPDATE OF cwd ON teams
WHEN NEW.cwd <> OLD.cwd
BEGIN
    UPDATE transcript_fts SET cwd_key = hex(NEW.cwd) WHERE team_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS teams_fts_cwd;

DROP TRIGGER IF EXISTS transcript_fts_insert;
DROP TRIGGER IF EXISTS transcript_fts_delete;

CREATE VIRTUAL TABLE transcript_fts_old USING fts5(
    session_id UNINDEXED,
    team_id UNINDEXED,
    agent_id UNINDEXED,
    seq UNINDEXED,
    role UNINDEXED,
    origin UNINDEXED,
    created_at UNINDEXED,
    body,
    tokenize = 'unicode61 remove_diacritics 2',
    prefix = '2 3'
);

INSERT INTO transcript_fts_old
    (rowid, session_id, team_id, agent_id, seq, role, origin, created_at, body)
SELECT rowid, session_id, team_id, agent_id, seq, role, origin, created_at, body
FROM transcript_fts;

DROP TABLE transcript_fts;
ALTER TABLE transcript_fts_old RENAME TO transcript_fts;

-- +goose StatementBegin
CREATE TRIGGER transcript_fts_insert AFTER INSERT ON transcripts BEGIN
    INSERT INTO transcript_fts (session_id, team_id, agent_id, seq, role, origin, created_at, body)
    VALUES (NEW.session_id,
            NEW.team_id,
            NEW.agent_id,
            NEW.seq,
            NEW.role,
            NEW.origin,
            NEW.created_at,
            CASE WHEN json_valid(NEW.body) THEN COALESCE((
                SELECT group_concat(
                    CASE json_extract(part.value, '$.kind')
                        WHEN 'text' THEN json_extract(part.value, '$.text')
                        WHEN 'toolCall' THEN trim(COALESCE(json_extract(part.value, '$.name'), '') || ' ' ||
                                                  COALESCE(json_extract(part.value, '$.arguments'), ''))
                        WHEN 'toolResult' THEN trim(COALESCE(json_extract(part.value, '$.name'), '') || ' ' ||
                                                    COALESCE(json_extract(part.value, '$.text'), '') || ' ' ||
                                                    COALESCE(json_extract(part.value, '$.summary'), ''))
                    END, char(10))
                FROM json_each(json_extract(NEW.body, '$.parts')) AS part
                WHERE json_extract(part.value, '$.kind') IN ('text', 'toolCall', 'toolResult')
            ), '') ELSE NEW.body END);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER transcript_fts_delete AFTER DELETE ON transcripts BEGIN
    DELETE FROM transcript_fts WHERE session_id = OLD.session_id AND seq = OLD.seq;
END;
-- +goose StatementEnd
