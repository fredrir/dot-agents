INSERT INTO pins (agent_id, author, body, created_at) VALUES (@agent_id, @author, @body, @now) RETURNING id;

UPDATE pins SET removed_at = CAST(@now AS INTEGER) WHERE agent_id = @agent_id AND id = @id AND removed_at IS NULL;

SELECT * FROM pins WHERE agent_id = @agent_id AND removed_at IS NULL ORDER BY id;
