-- name: ListModels :many
SELECT * FROM models WHERE deleted = 0 ORDER BY id;

-- name: GetEnabledModel :one
SELECT * FROM models WHERE public_name = ? AND enabled = 1 AND deleted = 0;

-- name: SetModelEnabled :exec
UPDATE models SET enabled = ? WHERE id = ?;

-- name: UpdateModelPrices :exec
UPDATE models SET prices = ?, price_in = ? WHERE id = ?;

-- name: DeleteModel :exec
UPDATE models SET deleted = 1 WHERE id = ?;

-- name: UpsertModel :one
INSERT INTO models (public_name, upstream_model, spec, enabled)
VALUES (?, ?, ?, 0)
ON CONFLICT (public_name)
DO UPDATE SET spec = excluded.spec, upstream_model = excluded.upstream_model, deleted = 0
RETURNING *;

-- name: CountModelSuccess :one
SELECT count(*) FROM request_logs WHERE model = ? AND status = 'succeeded';

-- name: IncrModelSuccess :exec
UPDATE models SET success_count = success_count + 1 WHERE public_name = ?;
