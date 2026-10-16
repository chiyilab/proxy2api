-- name: PutBlob :exec
INSERT OR REPLACE INTO blobs (key, mime, data) VALUES (?, ?, ?);

-- name: GetBlob :one
SELECT key, mime, data, created_at FROM blobs WHERE key = ?;

-- name: DeleteBlobsBefore :exec
DELETE FROM blobs WHERE created_at < ?;
