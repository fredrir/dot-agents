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

CREATE TRIGGER transcript_fts_delete AFTER DELETE ON transcripts BEGIN
    DELETE FROM transcript_fts WHERE session_id = OLD.session_id AND seq = OLD.seq;
END;

CREATE TRIGGER teams_fts_cwd AFTER UPDATE OF cwd ON teams
WHEN NEW.cwd <> OLD.cwd
BEGIN
    UPDATE transcript_fts SET cwd_key = hex(NEW.cwd) WHERE team_id = NEW.id;
END;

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
