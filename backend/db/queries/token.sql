-- name: ListTokens :many
SELECT * FROM tokens ORDER BY id DESC;

-- name: GetTokenByKeyHash :one
SELECT * FROM tokens WHERE key_hash = ?;

-- name: CreateToken :one
INSERT INTO tokens (user_id, name, key_hash, key_prefix, quota_total, expire_at)
VALUES (?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: AddTokenUsage :exec
UPDATE tokens SET quota_used = quota_used + ? WHERE id = ?;

-- name: SetTokenEnabled :exec
UPDATE tokens SET enabled = ? WHERE id = ?;

-- name: DeleteToken :exec
DELETE FROM tokens WHERE id = ?;

-- name: GetLatestToken :one
SELECT * FROM tokens ORDER BY id DESC LIMIT 1;

-- name: DeleteAllTokens :exec
DELETE FROM tokens;

-- name: SumTokenQuota :one
SELECT COALESCE(sum(quota_total), 0) AS total,
       COALESCE(sum(quota_used), 0) AS used
FROM tokens;
