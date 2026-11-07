CREATE INDEX agents_team_order ON agents (team_id, depth, created_at, path);

CREATE INDEX agents_resume_pending ON agents (team_id, depth, created_at) WHERE resume_pending = 1;

CREATE INDEX inbox_agent_seq ON inbox (agent_id, seq);

CREATE INDEX waits_agent ON waits (agent_id, id);


DROP INDEX waits_agent;
DROP INDEX inbox_agent_seq;
DROP INDEX agents_resume_pending;
DROP INDEX agents_team_order;
