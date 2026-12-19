-- +goose Up
DROP TABLE IF EXISTS session_compactions;

-- +goose Down
-- irreversible: compaction was removed, so there is no prior schema to restore.
SELECT 1;
