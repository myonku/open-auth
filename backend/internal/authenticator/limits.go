package authenticator

import (
	"context"
	"time"

	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

// LimitPublic bounds anonymous work without looking up account existence.
func (p *Platform) LimitPublic(ctx context.Context, host, path string) error {
	const maxAttempts = 30
	bucket := p.keys.Make("anonymous-http", host+"\x00"+path)
	start := time.Now().UTC().Truncate(time.Minute)
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO rate_limit_bucket (purpose,fingerprint_version,bucket_digest,window_start,expires_at,attempts)
		VALUES ('anonymous-http',?,?,?,?,1) ON DUPLICATE KEY UPDATE attempts=IF(window_start=?,LEAST(attempts+1,?),1),window_start=?,expires_at=?`,
		bucket.Version, bucket.Digest[:], start, start.Add(time.Minute), start, maxAttempts+1, start, start.Add(time.Minute)); err != nil {
		return err
	}
	var attempts int
	if err := tx.QueryRowContext(ctx, `SELECT attempts FROM rate_limit_bucket WHERE purpose='anonymous-http' AND fingerprint_version=? AND bucket_digest=?`,
		bucket.Version, bucket.Digest[:]).Scan(&attempts); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if attempts > maxAttempts {
		return engine.ErrRateLimit
	}
	return nil
}
