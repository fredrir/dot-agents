-- name: InsertWait :one
INSERT INTO waits (agent_id, lease_epoch, call_id, deadline, created_at)
VALUES (@agent_id, @lease_epoch, @call_id, @deadline, @now)
RETURNING id;

-- name: ResolveWait :execrows
UPDATE waits SET resolved_at = CAST(@now AS INTEGER), outcome = @outcome WHERE id = @id AND resolved_at IS NULL;

-- name: ListOpenWaits :many
SELECT * FROM waits WHERE agent_id = @agent_id AND resolved_at IS NULL ORDER BY id;

-- name: InterruptTeamWaits :exec
UPDATE waits SET resolved_at = CAST(@now AS INTEGER), outcome = 'interrupted'
WHERE resolved_at IS NULL AND agent_id IN (SELECT id FROM agents WHERE team_id = @team_id);

-- name: LatestInterruptedWait :one
SELECT * FROM waits WHERE agent_id = @agent_id AND outcome = 'interrupted' ORDER BY id DESC LIMIT 1;
