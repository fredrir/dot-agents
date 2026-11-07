INSERT INTO teams (id, cwd, created_at, updated_at)
VALUES (@id, @cwd, @now, @now)
ON CONFLICT (id) DO UPDATE SET updated_at = excluded.updated_at;

UPDATE teams SET cwd = @cwd, updated_at = @now WHERE id = @id;

UPDATE teams SET kernel_epoch = kernel_epoch + 1, updated_at = @now WHERE id = @id RETURNING kernel_epoch;

SELECT kernel_epoch FROM teams WHERE id = @id;

UPDATE teams SET next_task = next_task + 1 WHERE id = @id RETURNING next_task - 1 AS number;

SELECT * FROM teams WHERE id = @id;

SELECT * FROM teams ORDER BY updated_at DESC;

UPDATE teams SET updated_at = @now WHERE id = @id;

UPDATE teams SET name = @name WHERE id = @id;

UPDATE teams SET summary = @summary WHERE id = @id;

UPDATE teams SET name = @name WHERE id = @id AND name = '';

UPDATE teams SET summary = @summary WHERE id = @id AND summary = '';

UPDATE teams SET summary = @summary WHERE id = @id AND summary = @previous;

SELECT body FROM transcripts
WHERE session_id = @session_id AND team_id = @team_id
  AND role = 'user' AND origin IN ('', 'user')
ORDER BY seq
LIMIT 1;
