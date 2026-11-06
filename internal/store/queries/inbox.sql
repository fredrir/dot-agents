-- name: InsertInbox :one
INSERT INTO inbox (team_id, agent_id, sender_id, kind, body, created_at)
VALUES (@team_id, @agent_id, @sender_id, @kind, @body, @now)
RETURNING seq;

-- name: ListPendingInbox :many
SELECT * FROM inbox WHERE agent_id = @agent_id AND delivered_at IS NULL ORDER BY seq;

-- name: MarkInboxDelivered :execrows
UPDATE inbox SET delivered_at = CAST(@now AS INTEGER) WHERE agent_id = @agent_id AND seq = @seq AND delivered_at IS NULL;

-- name: MaxInboxSeq :one
SELECT CAST(COALESCE(MAX(seq), 0) AS INTEGER) AS seq FROM inbox WHERE agent_id = @agent_id;

-- name: HasInputSince :one
SELECT EXISTS (
    SELECT 1 FROM inbox
    WHERE agent_id = @agent_id AND kind <> 'task' AND (seq > @after OR delivered_at IS NULL)
) AS pending;
