package platform

import (
	"context"
	"database/sql"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/credential"
	"open-auth/internal/authenticator/directory"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type NewAccount struct {
	Org         uuid.UUID `json:"acting_org_id"`
	DisplayName string    `json:"display_name"`
	Email       string    `json:"email"`
	Reason      string    `json:"reason"`
	Kind        string    `json:"kind,omitempty"`
}

func (p *Service) CreateAccount(ctx context.Context, a session.Actor, key string, in NewAccount) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg = in.Org, in.Org
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	switch in.Kind {
	case "", account.Standard:
		in.Kind = ""
	case account.CrossBase:
		if !a.System {
			return operation.Result{}, authenticator.ErrForbidden
		}
		if in.Org != uuid.Nil || strings.TrimSpace(in.Email) != "" {
			return operation.Result{}, engine.ErrInput
		}
		in.Email = ""
	default:
		return operation.Result{}, engine.ErrInput
	}
	if !operation.ValidReason(in.Reason) || (in.Org == uuid.Nil && !a.System) || in.DisplayName == "" || len([]rune(in.DisplayName)) > 160 {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "create_account", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		var base uuid.UUID
		if in.Org != uuid.Nil {
			_, b, err := organization.LockCandidate(ctx, tx, in.Org)
			if err != nil {
				return operation.Result{}, err
			}
			base = b
		}
		if err := session.LockActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if _, err := organization.RequireDuty(ctx, tx, a, in.Org); err != nil {
			return operation.Result{}, err
		}
		result, err := p.createAccount(ctx, tx, base, in)
		if err != nil {
			return operation.Result{}, err
		}
		if strings.TrimSpace(in.Email) != "" {
			if _, err := p.Credentials.CreateAction(ctx, tx, session.Actor{}, result.ID, uuid.Nil, uuid.Nil, op, "activate", "email", "", ""); err != nil {
				return operation.Result{}, err
			}
		}
		if err := operation.Audit(ctx, tx, a.ID, in.Org, result.ID, uuid.Nil, op, "create_account", in.Reason); err != nil {
			return operation.Result{}, err
		}
		return result, directory.Publish(ctx, tx, op, uuid.Nil, directory.AffectedPerson{ID: result.ID})
	})
}

func (p *Service) createAccount(ctx context.Context, tx *sql.Tx, base uuid.UUID, in NewAccount) (operation.Result, error) {
	id := uuid.New()
	login := "u-" + strings.ReplaceAll(id.String(), "-", "")
	if in.Kind == "" {
		in.Kind = account.Standard
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO account (id,home_base_id,login_name,display_name,kind,state,created_at)
		VALUES (?,?,?,?,?,'pending',UTC_TIMESTAMP(6))`, id[:], dbx.NullableID(base), login, in.DisplayName, in.Kind); err != nil {
		return operation.Result{}, err
	}
	if err := p.engine.ProvisionSubject(ctx, tx, id); err != nil {
		return operation.Result{}, err
	}
	if in.Org != uuid.Nil {
		if _, err := organization.AddMember(ctx, tx, id, in.Org); err != nil {
			return operation.Result{}, err
		}
	}
	if strings.TrimSpace(in.Email) != "" {
		display, normalized, err := credential.NormalizeAddress(in.Email)
		if err != nil {
			return operation.Result{}, err
		}
		if err := reserveEmail(ctx, tx, id, display, normalized); err != nil {
			return operation.Result{}, err
		}
	}
	return operation.Result{ID: id, Login: login, State: "pending"}, nil
}

func reserveEmail(ctx context.Context, tx *sql.Tx, id uuid.UUID, display, normalized string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE normalized=? AND expires_at<=UTC_TIMESTAMP(6)", normalized); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,expires_at)
		VALUES (?,?,'reservation',?,UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`, normalized, display, id[:])
	return err
}

type AccountStatus struct {
	Org       uuid.UUID `json:"acting_org_id"`
	State     string    `json:"state"`
	Frozen    bool      `json:"frozen"`
	Immediate bool      `json:"immediate"`
	Version   uint64    `json:"expected_version,string"`
	Reason    string    `json:"reason"`
}

func (p *Service) ChangeStatus(ctx context.Context, a session.Actor, id uuid.UUID, key string, in AccountStatus) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg, audit.Subject = in.Org, in.Org, id
	if !operation.ValidReason(in.Reason) || in.Version == 0 || (in.State != "active" && in.State != "disabled") {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "change_status", key, struct {
		ID    uuid.UUID
		Input AccountStatus
	}{id, in}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		if err := organization.LockTargetAccounts(ctx, tx, id, a.ID, in.Org); err != nil {
			return operation.Result{}, err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if _, err := organization.CanManageAccount(ctx, tx, a, id, in.Org); err != nil {
			return operation.Result{}, err
		}
		var base uuid.UUID
		var state, kind string
		var frozen bool
		var version uint64
		if err := tx.QueryRowContext(ctx, "SELECT home_base_id,state,kind,frozen,version FROM account WHERE id=?", id[:]).Scan(&base, &state, &kind, &frozen, &version); err != nil {
			return operation.Result{}, err
		}
		if version != in.Version || state == "pending" {
			return operation.Result{}, authenticator.ErrConflict
		}
		nowActive, wasActive := in.State == "active" && !in.Frozen, state == "active" && !frozen
		if !nowActive && wasActive {
			rows, err := tx.QueryContext(ctx, "SELECT org_id FROM admin_duty WHERE account_id=? AND live_slot=1 ORDER BY org_id", id[:])
			if err != nil {
				return operation.Result{}, err
			}
			var duties []uuid.UUID
			for rows.Next() {
				var org uuid.UUID
				if err := rows.Scan(&org); err != nil {
					rows.Close()
					return operation.Result{}, err
				}
				duties = append(duties, org)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return operation.Result{}, err
			}
			for _, org := range duties {
				n, err := organization.EffectiveAdmins(ctx, tx, org, id)
				if err != nil {
					return operation.Result{}, err
				}
				if n > 0 {
					continue
				}
				if !a.System {
					return operation.Result{}, authenticator.ErrLastDuty
				}
				custody := uuid.New()
				if _, err := tx.ExecContext(ctx, `INSERT INTO organization_custody (id,org_id,caretaker_id,reason,operation_id,started_at)
					VALUES (?,?,?,?,?,UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE reason=reason`, custody[:], org[:], a.ID[:], in.Reason, op[:]); err != nil {
					return operation.Result{}, err
				}
			}
		}
		apps, err := entitlement.LockStatusRegistrations(ctx, tx, base, id, kind == account.CrossBase)
		if err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account SET state=?,frozen=?,version=version+1 WHERE id=?", in.State, in.Frozen, id[:]); err != nil {
			return operation.Result{}, err
		}
		if !nowActive {
			if err := account.InvalidateCredentials(ctx, tx, id); err != nil {
				return operation.Result{}, err
			}
		} else if !wasActive {
			if _, err := tx.ExecContext(ctx, `UPDATE organization_custody c JOIN admin_duty d ON d.org_id=c.org_id AND d.account_id=? AND d.live_slot=1
				SET c.ended_at=UTC_TIMESTAMP(6),c.successor_duty_id=d.id WHERE c.live_slot=1`, id[:]); err != nil {
				return operation.Result{}, err
			}
		}
		for _, app := range apps {
			if nowActive == wasActive && !(in.Frozen && !frozen) {
				continue
			}
			ok, err := entitlement.Eligible(ctx, tx, id, app.ID, app.Base)
			if err != nil {
				return operation.Result{}, err
			}
			if err := entitlement.Publish(ctx, tx, op, app.ID, id, nowActive && ok, !nowActive && (in.Immediate || in.Frozen)); err != nil {
				return operation.Result{}, err
			}
		}
		result := operation.Result{ID: id, State: in.State}
		if err := operation.Audit(ctx, tx, a.ID, in.Org, id, uuid.Nil, op, "change_account_status", in.Reason); err != nil {
			return result, err
		}
		if state == in.State && frozen == in.Frozen {
			return result, nil
		}
		return result, directory.Publish(ctx, tx, op, uuid.Nil, directory.AffectedPerson{ID: id})
	})
}
