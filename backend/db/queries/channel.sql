-- name: ListChannels :many
SELECT * FROM channels ORDER BY priority, id;

-- name: ChannelModelNames :many
SELECT upstream_model FROM model_mappings WHERE channel_id = ? ORDER BY upstream_model;

-- name: CountChannelSuccess :one
SELECT count(*) FROM request_logs WHERE channel_id = ? AND status = 'succeeded';

-- name: SumChannelCost :one
SELECT COALESCE(sum(cost), 0) FROM request_logs WHERE channel_id = ?;

-- name: DeleteChannelMappings :exec
DELETE FROM model_mappings WHERE channel_id = ?;

-- name: CountChannelFailed :one
SELECT count(*) FROM request_logs WHERE channel_id = ? AND status = 'failed';

-- name: LastChannelCallAt :one
SELECT max(created_at) FROM request_logs WHERE channel_id = ?;

-- name: GetChannelByID :one
SELECT * FROM channels WHERE id = ?;

-- name: CreateChannel :one
INSERT INTO channels (name, type, base_url, api_key, priority)
VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: UpdateChannel :exec
UPDATE channels
SET name = ?, type = ?, base_url = ?, api_key = ?, priority = ?, updated_at = datetime('now')
WHERE id = ?;

-- name: SetChannelEnabled :exec
UPDATE channels SET enabled = ?, updated_at = datetime('now') WHERE id = ?;

-- name: DeleteChannel :exec
DELETE FROM channels WHERE id = ?;
