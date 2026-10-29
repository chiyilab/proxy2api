package store

import "context"

// ImageResult 生成结果：base64 直接落库，接口按 b64_json 返回。
// 行结构见 models.go（sqlc 由 0023_image_results.sql 生成）。

const putImageResult = `-- name: PutImageResult :exec
INSERT OR REPLACE INTO image_results (id, b64, mime) VALUES (?, ?, ?)
`

type PutImageResultParams struct {
	ID   string `db:"id" json:"id"`
	B64  string `db:"b64" json:"b64"`
	Mime string `db:"mime" json:"mime"`
}

func (q *Queries) PutImageResult(ctx context.Context, arg PutImageResultParams) error {
	_, err := q.db.ExecContext(ctx, putImageResult, arg.ID, arg.B64, arg.Mime)
	return err
}

const deleteImageResultsBefore = `-- name: DeleteImageResultsBefore :exec
DELETE FROM image_results WHERE created_at < ?
`

func (q *Queries) DeleteImageResultsBefore(ctx context.Context, createdAt string) error {
	_, err := q.db.ExecContext(ctx, deleteImageResultsBefore, createdAt)
	return err
}
