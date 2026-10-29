-- name: InsertOutlook :execrows
INSERT INTO outlooks (email, password, client_id, refresh_token, status)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(email) DO NOTHING;

-- name: ListOutlooks :many
SELECT * FROM outlooks ORDER BY id DESC;

-- name: ListOutlooksByStatus :many
SELECT * FROM outlooks WHERE status = ? ORDER BY id ASC;

-- name: GetOutlook :one
SELECT * FROM outlooks WHERE id = ?;

-- name: GetOutlookByEmail :one
SELECT * FROM outlooks WHERE email = ?;

-- name: ClaimOutlook :execrows
UPDATE outlooks
SET status = 'registering', last_error = '', updated_at = datetime('now')
WHERE id = ? AND status = 'active';

-- name: SetOutlookStatus :exec
UPDATE outlooks
SET status = ?, last_error = ?, updated_at = datetime('now')
WHERE id = ?;

-- name: SetOutlookUsed :exec
UPDATE outlooks
SET status = 'used', last_error = '', updated_at = datetime('now')
WHERE id = ?;

-- name: DeleteOutlook :exec
DELETE FROM outlooks WHERE id = ?;

-- name: CountOutlooks :one
SELECT count(*) FROM outlooks;

-- name: CountOutlooksByStatus :one
SELECT count(*) FROM outlooks WHERE status = ?;
