-- +goose Up
-- ListAgents orders a team's tree by depth, creation time and path.
CREATE INDEX agents_team_order ON agents (team_id, depth, created_at, path);

-- ListResumePending filters on the flag and orders the same way.
CREATE INDEX agents_resume_pending ON agents (team_id, depth, created_at) WHERE resume_pending = 1;

-- MaxInboxSeq and HasInputSince scan one agent's sequence range, including
-- delivered rows that the partial pending index does not cover.
CREATE INDEX inbox_agent_seq ON inbox (agent_id, seq);

-- LatestInterruptedWait and ListOpenWaits look up one agent's waits.
CREATE INDEX waits_agent ON waits (agent_id, id);


-- +goose Down
DROP INDEX waits_agent;
DROP INDEX inbox_agent_seq;
DROP INDEX agents_resume_pending;
DROP INDEX agents_team_order;
