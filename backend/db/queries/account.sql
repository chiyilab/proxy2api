-- name: InsertProviderAccount :exec
INSERT OR IGNORE INTO provider_accounts
    (provider, name, credential, credential_hash, weight, concurrency, status)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListProviderAccounts :many
SELECT * FROM provider_accounts ORDER BY id DESC;

-- name: CountProviderAccounts :one
SELECT count(*) FROM provider_accounts;

-- name: GetProviderAccount :one
SELECT * FROM provider_accounts WHERE id = ?;

-- name: UpdateProviderAccount :exec
UPDATE provider_accounts SET name = ?, weight = ?, concurrency = ? WHERE id = ?;

-- name: SetAccountActive :exec
UPDATE provider_accounts SET active = ? WHERE id = ?;

-- name: SetAccountStatus :exec
UPDATE provider_accounts SET status = ?, note = ? WHERE id = ?;

-- name: DeleteProviderAccount :exec
DELETE FROM provider_accounts WHERE id = ?;

-- name: ListDispatchableAccounts :many
-- dispatch order matches legacy vividai: round-robin by last_used_at (least
-- recently picked first); weight is display-only, not part of ordering.
SELECT * FROM provider_accounts
WHERE provider = ? AND status = 'normal' AND active = 1
ORDER BY last_used_at ASC, id ASC;

-- name: IncrAccountRunning :exec
UPDATE provider_accounts SET running_count = running_count + 1, last_used_at = datetime('now') WHERE id = ?;

-- name: ResetAllRunningCounts :exec
UPDATE provider_accounts SET running_count = 0;

-- name: AccountOutcome :exec
UPDATE provider_accounts
SET running_count = max(0, running_count - 1),
    success_count = success_count + ?,
    failed_count  = failed_count + ?,
    last_used_at  = datetime('now')
WHERE id = ?;

-- name: SetAccountQuota :exec
UPDATE provider_accounts
SET status = ?, note = ?, quota_remaining = ?, quota_reset_at = ?, points_remaining = ?
WHERE id = ?;

-- name: SumAccountQuota :one
SELECT coalesce(sum(quota_remaining), 0) FROM provider_accounts
WHERE status = 'normal' AND active = 1;

-- name: ConsumeAccountQuota :execrows
-- success-only consumption (floor 0): failures cost nothing.
UPDATE provider_accounts
SET quota_remaining = max(quota_remaining - 1, 0)
WHERE id = ? AND quota_remaining IS NOT NULL;

-- name: MarkAccountLimited :execrows
UPDATE provider_accounts
SET status = 'limited', active = 0, quota_remaining = 0,
    quota_reset_at = ?, note = ?
WHERE id = ? AND provider = ?;

-- name: ListLimitedAccounts :many
SELECT * FROM provider_accounts
WHERE status = 'limited' AND provider = ?
ORDER BY id ASC;

-- name: SyncAccountQuota :execrows
UPDATE provider_accounts
SET quota_remaining = ?, quota_reset_at = ?
WHERE id = ? AND provider = ?;

-- name: SetAccountCredential :execrows
UPDATE provider_accounts
SET credential = ?
WHERE id = ? AND provider = ?;

-- name: SetAccountName :execrows
UPDATE provider_accounts
SET name = ?
WHERE id = ?;

-- name: RecoverAccount :execrows
UPDATE provider_accounts
SET status = 'normal', active = 1, note = ''
WHERE id = ?;
