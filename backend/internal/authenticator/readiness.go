package authenticator

import (
	"context"
	"database/sql"
	"errors"
)

// CheckInitialization requires an active system administrator in production.
func CheckInitialization(ctx context.Context, db *sql.DB) error {
	const query = `SELECT a.id FROM system_admin AS s JOIN account AS a ON a.id = s.account_id
		WHERE s.singleton = 1 AND a.state = 'active' AND a.frozen = 0`
	var accountID []byte
	if err := db.QueryRowContext(ctx, query).Scan(&accountID); err != nil {
		return errors.New("system administrator is unavailable")
	}
	return nil
}
