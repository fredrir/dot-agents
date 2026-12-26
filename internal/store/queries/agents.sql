-- name: InsertAgent :exec
INSERT INTO agents (
    id, team_id, parent_id, name, path, description, depth, mode, status,
    cwd, model, thinking, session_file, created_at, updated_at
) VALUES (
    @id, @team_id, sqlc.narg(parent_id), @name, @path, @description, @depth, @mode, @status,
    @cwd, @model, @thinking, @session_file, @now, @now
);

-- name: GetAgent :one
SELECT * FROM agents WHERE id = @id;

-- name: GetAgentByPath :one
SELECT * FROM agents WHERE team_id = @team_id AND path = @path;

-- name: ListAgents :many
SELECT * FROM agents WHERE team_id = @team_id ORDER BY depth, created_at, path;

-- name: ListChildNames :many
SELECT name FROM agents WHERE parent_id = @parent_id;

-- name: BumpAgentEpoch :one
UPDATE agents SET lease_epoch = lease_epoch + 1, updated_at = @now WHERE id = @id RETURNING lease_epoch;

-- name: GetAgentEpoch :one
SELECT lease_epoch FROM agents WHERE id = @id;

-- name: SetAgentStatus :exec
UPDATE agents SET status = @status, updated_at = @now WHERE id = @id;

-- name: SetAgentStarted :exec
UPDATE agents SET status = @status, started_at = @now, last_error = '', updated_at = @now WHERE id = @id;

-- name: SetAgentSession :exec
UPDATE agents SET session_file = @session_file, updated_at = @now WHERE id = @id;

-- name: SetAgentRoute :exec
UPDATE agents SET model = @model, thinking = @thinking, cwd = @cwd, updated_at = @now WHERE id = @id;

-- name: SetAgentTool :exec
UPDATE agents SET current_tool = @current_tool, tool_calls = tool_calls + @increment, updated_at = @now WHERE id = @id;

-- name: SetAgentTurnEnded :exec
UPDATE agents
SET turns = turns + 1, last_stop_reason = @stop_reason, last_error = @last_error, current_tool = '', updated_at = @now
WHERE id = @id;

-- name: SetAgentError :exec
UPDATE agents SET last_error = @last_error, updated_at = @now WHERE id = @id;

-- name: AddAgentUsage :exec
UPDATE agents
SET input_tokens = input_tokens + @input,
    output_tokens = output_tokens + @output,
    cache_read = cache_read + @cache_read,
    cache_write = cache_write + @cache_write,
    context_tokens = @context_tokens,
    updated_at = @now
WHERE id = @id;

-- name: SetResumePending :exec
UPDATE agents SET resume_pending = @resume_pending, updated_at = @now WHERE id = @id;

-- name: StopLiveChildren :exec
UPDATE agents
SET resume_pending = CASE WHEN status IN ('queued', 'starting', 'running') THEN 1 ELSE resume_pending END,
    status = 'stopped',
    current_tool = '',
    updated_at = @now
WHERE team_id = @team_id AND path <> '' AND status <> 'stopped';

-- name: ListResumePending :many
SELECT * FROM agents WHERE team_id = @team_id AND resume_pending = 1 ORDER BY depth, created_at;

-- name: ListAgentsByIDs :many
SELECT * FROM agents WHERE id IN (sqlc.slice('ids'));

-- ApplyAgentStatus writes a coalesced status/tool-call update. The kernel
-- batches these so one SQLite transaction covers every dirty agent.
-- name: ApplyAgentStatus :exec
UPDATE agents
SET status = @status,
    tool_calls = tool_calls + @increment,
    updated_at = @now
WHERE id = @id;

-- name: ApplyAgentToolStatus :exec
UPDATE agents
SET status = @status,
    current_tool = @current_tool,
    tool_calls = tool_calls + @increment,
    updated_at = @now
WHERE id = @id;

-- name: SetAgentStopped :exec
UPDATE agents SET status = @status, current_tool = '', updated_at = @now WHERE id = @id;
