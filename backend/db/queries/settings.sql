-- name: GetSetting :one
SELECT * FROM settings WHERE key = ?;

-- name: UpsertSetting :exec
INSERT INTO settings (key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = datetime('now');

-- name: ListSettings :many
SELECT * FROM settings ORDER BY key;

-- name: EnsureSetting :exec
INSERT OR IGNORE INTO settings (key, value) VALUES (?, ?);

-- Atomic integer add/sub on a TEXT setting value.
-- AddSettingInt: no balance check, used for top-up / refund.
-- name: AddSettingInt :exec
UPDATE settings
SET value = CAST(CAST(value AS INTEGER) + ? AS TEXT),
    updated_at = datetime('now')
WHERE key = ?;

-- SpendSettingInt: deduct only when balance is enough.
-- RowsAffected = 0 means insufficient balance.
-- name: SpendSettingInt :execrows
UPDATE settings
SET value = CAST(CAST(value AS INTEGER) - ? AS TEXT),
    updated_at = datetime('now')
WHERE key = ?
  AND CAST(value AS INTEGER) >= ?;
