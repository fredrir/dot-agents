-- +goose Up
ALTER TABLE teams ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE teams ADD COLUMN summary TEXT NOT NULL DEFAULT '';

CREATE INDEX teams_updated ON teams (updated_at DESC);

-- +goose Down
DROP INDEX teams_updated;
ALTER TABLE teams DROP COLUMN summary;
ALTER TABLE teams DROP COLUMN name;
