-- name: ListUsers :many
SELECT * FROM users ORDER BY id;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE username = ?;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = ?;

-- name: GetAdminUser :one
SELECT * FROM users WHERE role = 'admin' ORDER BY id LIMIT 1;

-- name: CreateUser :one
INSERT INTO users (username, email, password_hash, role)
VALUES (?, ?, ?, ?)
RETURNING *;

-- name: SetUserStatus :exec
UPDATE users SET status = ?, updated_at = datetime('now') WHERE id = ?;

-- name: UpdateUserPassword :exec
UPDATE users SET password_hash = ?, updated_at = datetime('now') WHERE id = ?;
