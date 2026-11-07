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

CREATE TRIGGER transcript_fts_delete AFTER DELETE ON transcripts BEGIN
    DELETE FROM transcript_fts WHERE session_id = OLD.session_id AND seq = OLD.seq;
END;

DROP TRIGGER IF EXISTS transcript_fts_delete;
DROP TRIGGER IF EXISTS transcript_fts_insert;
DROP TABLE IF EXISTS transcript_fts;
