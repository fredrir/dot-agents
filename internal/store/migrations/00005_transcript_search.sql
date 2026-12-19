-- +goose Up
-- transcript_fts is the engineering ledger: one searchable row per transcript
-- row. It is a standalone FTS5 table rather than an external-content table
-- because transcripts have a composite natural key and no stable integer id,
-- and rather than a contentless table because snippet()/highlight() need the
-- original text and rewind deletes by (session_id, seq), which contentless
-- tables cannot do without a rowid mapping that would break whenever SQLite
-- rewrites rowids (VACUUM). The trade-off is a second copy of the searchable
-- text; the original JSON body stays in transcripts.
CREATE VIRTUAL TABLE transcript_fts USING fts5(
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

-- Backfill existing transcripts. Bodies are opaque JSON, so the extraction
-- lives in SQL: prose, tool-call names/arguments and tool-result
-- names/output/summary (which is where diffs land). Thinking and image parts
-- are deliberately not indexed: reasoning stays private and image data URLs
-- are enormous. Invalid JSON is indexed verbatim so older or foreign rows stay
-- searchable. The same expression is used by the insert trigger below.
INSERT INTO transcript_fts (session_id, team_id, agent_id, seq, role, origin, created_at, body)
SELECT session_id,
       team_id,
       agent_id,
       seq,
       role,
       origin,
       created_at,
       CASE WHEN json_valid(body) THEN COALESCE((
           SELECT group_concat(
               CASE json_extract(part.value, '$.kind')
                   WHEN 'text' THEN json_extract(part.value, '$.text')
                   WHEN 'toolCall' THEN trim(COALESCE(json_extract(part.value, '$.name'), '') || ' ' ||
                                             COALESCE(json_extract(part.value, '$.arguments'), ''))
                   WHEN 'toolResult' THEN trim(COALESCE(json_extract(part.value, '$.name'), '') || ' ' ||
                                               COALESCE(json_extract(part.value, '$.text'), '') || ' ' ||
                                               COALESCE(json_extract(part.value, '$.summary'), ''))
               END, char(10))
           FROM json_each(json_extract(body, '$.parts')) AS part
           WHERE json_extract(part.value, '$.kind') IN ('text', 'toolCall', 'toolResult')
       ), '') ELSE body END
FROM transcripts;

-- Transcripts are append-only except for rewind truncation, which deletes a
-- seq range and later reuses the freed seqs. Triggers keep the index correct
-- for both paths, including the foreign-key cascades that delete transcripts
-- with a team or agent.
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

-- +goose Down
DROP TRIGGER IF EXISTS transcript_fts_delete;
DROP TRIGGER IF EXISTS transcript_fts_insert;
DROP TABLE IF EXISTS transcript_fts;
