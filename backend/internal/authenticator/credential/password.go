package credential

import (
	"context"
	"database/sql"
	"encoding/hex"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
)

type PasswordChange struct {
	Current string `json:"current_password"`
	New     string `json:"new_password"`
}

func (p *Service) ChangePassword(ctx context.Context, a session.Actor, key string, in PasswordChange) (operation.Result, error) {
	proof, err := p.engine.CheckCurrentPassword(ctx, a.ID, in.Current, "change-password")
	if err != nil {
		return operation.Result{}, err
	}
	prepared, err := p.engine.PreparePassword(ctx, in.New)
	if err != nil {
		return operation.Result{}, err
	}
	hash := p.keys.Make("password-request", in.New)
	return p.operations.Run(ctx, a.ID.String(), "change_password", key, hex.EncodeToString(hash.Digest[:]), func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		if err := session.LockActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if a.System {
			return operation.Result{}, authenticator.ErrForbidden
		}
		if err := p.engine.CheckPasswordProof(ctx, tx, a.ID, proof); err != nil {
			return operation.Result{}, err
		}
		if err := p.engine.SetPassword(ctx, tx, a.ID, prepared); err != nil {
			return operation.Result{}, err
		}
		if err := account.InvalidateCredentials(ctx, tx, a.ID); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: a.ID, State: "completed"}, operation.Audit(ctx, tx, a.ID, uuid.Nil, a.ID, uuid.Nil, op, "change_password")
	})
}
