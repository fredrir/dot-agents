-- name: AppendJournal :exec
INSERT INTO journal (team_id, agent_id, at, kind, data) VALUES (@team_id, @agent_id, @now, @kind, @data);

-- name: ListJournal :many
SELECT * FROM journal WHERE agent_id = @agent_id ORDER BY seq;
