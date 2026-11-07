INSERT INTO dialogs (team_id, agent_id, agent_epoch, request_id, method, request, stage, status, deadline, created_at)
VALUES (@team_id, @agent_id, @agent_epoch, @request_id, @method, @request, @stage, 'pending', @deadline, @now)
RETURNING id;

SELECT * FROM dialogs WHERE id = @id;

UPDATE dialogs SET stage = 'responder', responder_epoch = responder_epoch + 1
WHERE id = @id AND status = 'pending'
RETURNING responder_epoch;

UPDATE dialogs SET stage = 'parent' WHERE id = @id AND status = 'pending' AND stage <> 'parent';

UPDATE dialogs
SET status = @status, answered_by = @answered_by, answer = @answer, resolved_at = CAST(@now AS INTEGER)
WHERE id = @id AND status = 'pending';

SELECT * FROM dialogs WHERE agent_id = @agent_id AND status = 'pending' ORDER BY id;

UPDATE dialogs SET status = 'cancelled', resolved_at = CAST(@now AS INTEGER)
WHERE team_id = @team_id AND status = 'pending';
