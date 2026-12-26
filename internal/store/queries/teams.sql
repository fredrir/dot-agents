-- UpsertTeam creates a conversation on first use and only refreshes its
-- activity timestamp afterwards. A conversation keeps the project it was
-- created in, so resuming it from another directory never moves it; use
-- SetTeamCwd for an intentional move.
-- name: UpsertTeam :exec
INSERT INTO teams (id, cwd, created_at, updated_at)
VALUES (@id, @cwd, @now, @now)
ON CONFLICT (id) DO UPDATE SET updated_at = excluded.updated_at;

-- SetTeamCwd moves an existing conversation to another project. Normal kernel
-- startup uses UpsertTeam, which leaves cwd alone.
-- name: SetTeamCwd :exec
UPDATE teams SET cwd = @cwd, updated_at = @now WHERE id = @id;

-- name: BumpKernelEpoch :one
UPDATE teams SET kernel_epoch = kernel_epoch + 1, updated_at = @now WHERE id = @id RETURNING kernel_epoch;

-- name: GetKernelEpoch :one
SELECT kernel_epoch FROM teams WHERE id = @id;

-- name: TakeTaskNumber :one
UPDATE teams SET next_task = next_task + 1 WHERE id = @id RETURNING next_task - 1 AS number;

-- name: GetTeam :one
SELECT * FROM teams WHERE id = @id;

-- name: ListTeams :many
SELECT * FROM teams ORDER BY updated_at DESC;

-- name: TouchTeam :exec
UPDATE teams SET updated_at = @now WHERE id = @id;

-- RenameTeam sets the user-visible conversation name. It deliberately leaves
-- updated_at alone so renaming does not reorder the history.
-- name: RenameTeam :exec
UPDATE teams SET name = @name WHERE id = @id;

-- SetTeamSummary stores a short preview of the first assistant reply.
-- name: SetTeamSummary :exec
UPDATE teams SET summary = @summary WHERE id = @id;

-- SetTeamNameIfEmpty names a conversation only while nobody has named it, so
-- an automatic name never replaces a user's rename.
-- name: SetTeamNameIfEmpty :exec
UPDATE teams SET name = @name WHERE id = @id AND name = '';

-- SetTeamSummaryIfEmpty stores a preview only while none exists.
-- name: SetTeamSummaryIfEmpty :exec
UPDATE teams SET summary = @summary WHERE id = @id AND summary = '';

-- PromoteTeamSummary replaces an automatically derived opener preview with the
-- first assistant reply. A summary changed by a user no longer matches
-- @previous, so promotion leaves it alone.
-- name: PromoteTeamSummary :exec
UPDATE teams SET summary = @summary WHERE id = @id AND summary = @previous;

-- FirstHumanMessage returns the raw body of the first user message the human
-- wrote in a session. Automatic naming ignores identity, task, notice and
-- other machine-generated user messages.
-- name: FirstHumanMessage :one
SELECT body FROM transcripts
WHERE session_id = @session_id AND team_id = @team_id
  AND role = 'user' AND origin IN ('', 'user')
ORDER BY seq
LIMIT 1;
