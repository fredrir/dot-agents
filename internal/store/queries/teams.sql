-- name: UpsertTeam :exec
INSERT INTO teams (id, cwd, created_at, updated_at)
VALUES (@id, @cwd, @now, @now)
ON CONFLICT (id) DO UPDATE SET cwd = excluded.cwd, updated_at = excluded.updated_at;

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
