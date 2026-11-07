INSERT INTO agents (
    id, team_id, parent_id, name, path, description, depth, mode, status,
    cwd, model, thinking, session_file, created_at, updated_at
) VALUES (
    @id, @team_id, sqlc.narg(parent_id), @name, @path, @description, @depth, @mode, @status,
    @cwd, @model, @thinking, @session_file, @now, @now
);

SELECT * FROM agents WHERE id = @id;

SELECT * FROM agents WHERE team_id = @team_id AND path = @path;

SELECT * FROM agents WHERE team_id = @team_id ORDER BY depth, created_at, path;

SELECT name FROM agents WHERE parent_id = @parent_id;

UPDATE agents SET lease_epoch = lease_epoch + 1, updated_at = @now WHERE id = @id RETURNING lease_epoch;

SELECT lease_epoch FROM agents WHERE id = @id;

UPDATE agents SET status = @status, updated_at = @now WHERE id = @id;

UPDATE agents SET status = @status, started_at = @now, last_error = '', updated_at = @now WHERE id = @id;

UPDATE agents SET session_file = @session_file, updated_at = @now WHERE id = @id;

UPDATE agents SET model = @model, thinking = @thinking, cwd = @cwd, updated_at = @now WHERE id = @id;

UPDATE agents SET current_tool = @current_tool, tool_calls = tool_calls + @increment, updated_at = @now WHERE id = @id;

UPDATE agents
SET turns = turns + 1, last_stop_reason = @stop_reason, last_error = @last_error, current_tool = '', updated_at = @now
WHERE id = @id;

UPDATE agents SET last_error = @last_error, updated_at = @now WHERE id = @id;

UPDATE agents
SET input_tokens = input_tokens + @input,
    output_tokens = output_tokens + @output,
    cache_read = cache_read + @cache_read,
    cache_write = cache_write + @cache_write,
    context_tokens = @context_tokens,
    updated_at = @now
WHERE id = @id;

UPDATE agents SET resume_pending = @resume_pending, updated_at = @now WHERE id = @id;

UPDATE agents
SET resume_pending = CASE WHEN status IN ('queued', 'starting', 'running') THEN 1 ELSE resume_pending END,
    status = 'stopped',
    current_tool = '',
    updated_at = @now
WHERE team_id = @team_id AND path <> '' AND status <> 'stopped';

SELECT * FROM agents WHERE team_id = @team_id AND resume_pending = 1 ORDER BY depth, created_at;

SELECT * FROM agents WHERE id IN (sqlc.slice('ids'));

UPDATE agents
SET status = @status,
    tool_calls = tool_calls + @increment,
    updated_at = @now
WHERE id = @id;

UPDATE agents
SET status = @status,
    current_tool = @current_tool,
    tool_calls = tool_calls + @increment,
    updated_at = @now
WHERE id = @id;

UPDATE agents SET status = @status, current_tool = '', updated_at = @now WHERE id = @id;
