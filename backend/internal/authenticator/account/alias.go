package account

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/engine"
)

var aliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{2,31}$`)

func NormalizeAlias(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name != "" && !aliasPattern.MatchString(name) {
		return "", engine.ErrInput
	}
	return strings.ToLower(name), nil
}

// SetAlias changes a binding while the caller holds the account lock.
func SetAlias(ctx context.Context, tx *sql.Tx, id uuid.UUID, name string) error {
	var owner uuid.UUID
	var binding string
	if name != "" {
		err := tx.QueryRowContext(ctx, `SELECT account_id,binding FROM login_identifier WHERE name=?`, name).Scan(&owner, &binding)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if owner != uuid.Nil && (owner != id || binding == "login") {
			return authenticator.ErrConflict
		}
		if binding == "alias" {
			return nil
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE login_identifier SET binding='reserved' WHERE account_id=? AND active_slot=2`, id[:]); err != nil {
		return err
	}
	if name == "" {
		return nil
	}
	if owner == id {
		_, err := tx.ExecContext(ctx, `UPDATE login_identifier SET binding='alias' WHERE name=? AND account_id=?`, name, id[:])
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO login_identifier (name,account_id,binding) VALUES (?,?,'alias')`, name, id[:])
	return err
}
