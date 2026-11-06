-- name: AppendTranscript :exec
INSERT INTO transcripts (session_id, seq, team_id, agent_id, role, origin, body, created_at)
VALUES (@session_id, @seq, @team_id, @agent_id, @role, @origin, @body, @now);

-- name: LastTranscriptSeq :one
SELECT CAST(COALESCE(MAX(seq), 0) AS INTEGER) AS seq FROM transcripts WHERE session_id = @session_id;

-- name: TranscriptTeam :one
SELECT team_id FROM transcripts WHERE session_id = @session_id LIMIT 1;

-- name: ReadTranscript :many
SELECT seq, body FROM transcripts
WHERE session_id = @session_id AND team_id = @team_id AND seq > @after_seq
ORDER BY seq;

-- name: ListConversations :many
SELECT teams.id, teams.cwd, teams.updated_at,
       CAST(COALESCE((SELECT body FROM transcripts AS first
                      WHERE first.session_id = teams.id AND first.role = 'user' AND first.origin = ''
                      ORDER BY first.seq LIMIT 1), '') AS TEXT) AS opener
FROM teams
WHERE EXISTS (SELECT 1 FROM transcripts WHERE transcripts.session_id = teams.id)
ORDER BY teams.updated_at DESC
LIMIT @max_rows;
