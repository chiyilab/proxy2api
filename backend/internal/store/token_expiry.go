package store

import "context"

// SetAccountTokenExpiry 更新账号的 accessToken 到期时间与（可能换新的）凭据。
func (q *Queries) SetAccountTokenExpiry(ctx context.Context, id, exp int64, credential string) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE provider_accounts SET token_expires_at = ?, credential = ? WHERE id = ?`,
		exp, credential, id)
	return err
}
