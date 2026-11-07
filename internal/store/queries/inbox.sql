INSERT INTO inbox (team_id, agent_id, sender_id, kind, body, created_at)
VALUES (@team_id, @agent_id, @sender_id, @kind, @body, @now)
RETURNING seq;

SELECT * FROM inbox WHERE agent_id = @agent_id AND delivered_at IS NULL ORDER BY seq;

UPDATE inbox SET delivered_at = CAST(@now AS INTEGER) WHERE agent_id = @agent_id AND seq = @seq AND delivered_at IS NULL;

SELECT CAST(COALESCE(MAX(seq), 0) AS INTEGER) AS seq FROM inbox WHERE agent_id = @agent_id;

SELECT EXISTS (
    SELECT 1 FROM inbox
    WHERE agent_id = @agent_id AND kind <> 'task' AND (seq > @after OR delivered_at IS NULL)
) AS pending;

SELECT inbox.seq, inbox.kind, inbox.body, inbox.sender_id,
       CAST(CASE WHEN sender.id IS NULL THEN 0 ELSE 1 END AS INTEGER) AS sender_found,
       CAST(COALESCE(sender.path, '') AS TEXT) AS sender_path
FROM inbox
LEFT JOIN agents AS sender ON sender.id = inbox.sender_id
WHERE inbox.agent_id = @agent_id AND inbox.delivered_at IS NULL
ORDER BY inbox.seq;

UPDATE inbox
SET delivered_at = CAST(@now AS INTEGER)
WHERE agent_id = @agent_id AND delivered_at IS NULL AND seq IN (sqlc.slice('seqs'));
