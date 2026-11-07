INSERT INTO session_compactions (
    session_id, team_id, summary, marker, first_kept_seq, first_kept_time,
    tokens_before, messages, created_at
) VALUES (
    @session_id, @team_id, @summary, @marker, @first_kept_seq, @first_kept_time,
    @tokens_before, @messages, @created_at
)
RETURNING id;

SELECT * FROM session_compactions
WHERE session_id = @session_id
ORDER BY id DESC
LIMIT 1;

DELETE FROM session_compactions
WHERE id = (
    SELECT latest.id FROM session_compactions AS latest
    WHERE latest.session_id = @session_id
    ORDER BY latest.id DESC
    LIMIT 1
);

DELETE FROM session_compactions WHERE session_id = @session_id;
