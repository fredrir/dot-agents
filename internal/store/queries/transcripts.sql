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

-- ListConversationsPage returns one page of conversations ordered by most
-- recent activity. search matches the conversation name, the stored summary
-- and any user message body; an empty search disables it. cwd restricts the
-- page to one project; an empty cwd means every project. The opener and
-- first_reply columns hold the raw JSON bodies of the first user and assistant
-- messages; callers render their text. messages counts every transcript row.
-- name: ListConversationsPage :many
SELECT teams.id, teams.cwd, teams.updated_at, teams.name, teams.summary,
       CAST(COALESCE((SELECT body FROM transcripts AS first
                      WHERE first.session_id = teams.id AND first.role = 'user' AND first.origin = ''
                      ORDER BY first.seq LIMIT 1), '') AS TEXT) AS opener,
       CAST(COALESCE((SELECT body FROM transcripts AS reply
                      WHERE reply.session_id = teams.id AND reply.role = 'assistant' AND reply.origin = ''
                      ORDER BY reply.seq LIMIT 1), '') AS TEXT) AS first_reply,
       CAST((SELECT COUNT(*) FROM transcripts WHERE session_id = teams.id) AS INTEGER) AS messages
FROM teams
WHERE EXISTS (SELECT 1 FROM transcripts WHERE transcripts.session_id = teams.id)
  AND (teams.cwd = @cwd OR CAST(@cwd AS TEXT) = '')
  AND (teams.name = @search OR teams.name LIKE '%' || @search || '%'
       OR teams.summary LIKE '%' || @search || '%'
       OR EXISTS (SELECT 1 FROM transcripts AS match
                  WHERE match.session_id = teams.id AND match.role = 'user' AND match.origin = ''
                    AND match.body LIKE '%' || @search || '%')
       OR @search = '')
ORDER BY teams.updated_at DESC, teams.id
LIMIT @limit OFFSET @offset;

-- CountConversations counts the conversations ListConversationsPage would
-- return for the same search and cwd filters, ignoring limit and offset.
-- name: CountConversations :one
SELECT CAST(COUNT(*) AS INTEGER) AS total
FROM teams
WHERE EXISTS (SELECT 1 FROM transcripts WHERE transcripts.session_id = teams.id)
  AND (teams.cwd = @cwd OR CAST(@cwd AS TEXT) = '')
  AND (teams.name = @search OR teams.name LIKE '%' || @search || '%'
       OR teams.summary LIKE '%' || @search || '%'
       OR EXISTS (SELECT 1 FROM transcripts AS match
                  WHERE match.session_id = teams.id AND match.role = 'user' AND match.origin = ''
                    AND match.body LIKE '%' || @search || '%')
       OR @search = '');

-- ListConversationProjects lists the distinct project directories that have
-- conversations, with their conversation counts, ordered by path.
-- name: ListConversationProjects :many
SELECT teams.cwd AS cwd, CAST(COUNT(*) AS INTEGER) AS conversations
FROM teams
WHERE EXISTS (SELECT 1 FROM transcripts WHERE transcripts.session_id = teams.id)
GROUP BY teams.cwd
ORDER BY teams.cwd;
