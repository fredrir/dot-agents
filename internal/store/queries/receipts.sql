-- name: UpsertReceipt :exec
INSERT INTO receipts (
    agent_id, request_count, captured_at, payload_path, payload_bytes, breakdown, context_files, skills
) VALUES (
    @agent_id, 1, @now, @payload_path, @payload_bytes, @breakdown, @context_files, @skills
)
ON CONFLICT (agent_id) DO UPDATE SET
    request_count = receipts.request_count + 1,
    captured_at = excluded.captured_at,
    payload_path = excluded.payload_path,
    payload_bytes = excluded.payload_bytes,
    breakdown = excluded.breakdown,
    context_files = excluded.context_files,
    skills = excluded.skills,
    input_tokens = 0,
    cache_read = 0;

-- name: SetReceiptUsage :exec
UPDATE receipts SET input_tokens = @input_tokens, cache_read = @cache_read WHERE agent_id = @agent_id;

-- name: GetReceipt :one
SELECT * FROM receipts WHERE agent_id = @agent_id;
