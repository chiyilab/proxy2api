-- name: InsertOutlook :execrows
INSERT INTO outlooks (email, password, client_id, refresh_token, status, kind)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(email) DO NOTHING;

-- name: ListOutlooks :many
SELECT * FROM outlooks ORDER BY id DESC;

-- name: ListOutlooksByStatus :many
SELECT * FROM outlooks WHERE status = ? ORDER BY id ASC;

-- name: ListClaimableOutlooks :many
SELECT * FROM outlooks WHERE status = 'active' OR (status = 'used' AND reg_count < 2) ORDER BY reg_count DESC, id ASC;

-- name: GetOutlook :one
SELECT * FROM outlooks WHERE id = ?;

-- name: GetOutlookByEmail :one
SELECT * FROM outlooks WHERE email = ?;

-- name: ClaimOutlook :execrows
UPDATE outlooks
SET status = 'registering', last_error = '', updated_at = datetime('now')
WHERE id = ? AND status IN ('active', 'used');

-- name: IncrOutlookRegCount :exec
UPDATE outlooks
SET reg_count = reg_count + 1, updated_at = datetime('now')
WHERE id = ?;

-- name: SetOutlookStatus :exec
UPDATE outlooks
SET status = ?, last_error = ?, updated_at = datetime('now')
WHERE id = ?;

-- name: SetOutlookUsed :exec
UPDATE outlooks
SET status = 'used', reg_count = reg_count + 1, last_error = '', updated_at = datetime('now')
WHERE id = ?;

-- name: DeleteOutlook :exec
DELETE FROM outlooks WHERE id = ?;

-- name: CountOutlooks :one
SELECT count(*) FROM outlooks;

-- name: CountClaimableOutlooks :one
SELECT count(*) FROM outlooks WHERE status IN ('active', 'used');

-- name: CountOutlooksByStatus :one
SELECT count(*) FROM outlooks WHERE status = ?;
