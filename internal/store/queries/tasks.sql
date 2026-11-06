-- name: InsertTask :exec
INSERT INTO tasks (
    team_id, id, number, revision, subject, description, status,
    owner_id, owner_name, blocked_by, write_scopes, created_at, updated_at
) VALUES (
    @team_id, @id, @number, @revision, @subject, @description, @status,
    @owner_id, @owner_name, @blocked_by, @write_scopes, @now, @now
);

-- name: ListTasks :many
SELECT * FROM tasks WHERE team_id = @team_id ORDER BY number;

-- name: UpdateTask :execrows
UPDATE tasks
SET revision = @revision,
    subject = @subject,
    description = @description,
    status = @status,
    owner_id = @owner_id,
    owner_name = @owner_name,
    blocked_by = @blocked_by,
    write_scopes = @write_scopes,
    updated_at = @now
WHERE team_id = @team_id AND id = @id AND revision = @expected_revision;
