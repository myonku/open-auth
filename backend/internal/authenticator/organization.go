package authenticator

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type Organization struct {
	ID      uuid.UUID `json:"id"`
	Parent  uuid.UUID `json:"parent_id"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	State   string    `json:"state"`
	Version uint64    `json:"version,string"`
}

const orgColumns = "id,parent_id,kind,name,state,version"

func readOrg(ctx context.Context, tx *sql.Tx, id uuid.UUID, lock bool) (Organization, error) {
	var o Organization
	query := "SELECT " + orgColumns + " FROM organization WHERE id=?"
	if lock {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, query, id[:]).Scan(&o.ID, &o.Parent, &o.Kind, &o.Name, &o.State, &o.Version)
	return o, domainError(err)
}

func hierarchy(ctx context.Context, tx *sql.Tx, id uuid.UUID) ([]Organization, error) {
	var chain []Organization
	for id != uuid.Nil && len(chain) < 4 {
		o, err := readOrg(ctx, tx, id, false)
		if err != nil {
			return nil, err
		}
		chain = append(chain, o)
		id = o.Parent
	}
	if id != uuid.Nil || len(chain) == 0 || chain[len(chain)-1].Kind != "base" {
		return nil, ErrMissing
	}
	slices.Reverse(chain)
	return chain, nil
}

func lockOrganization(ctx context.Context, tx *sql.Tx, id uuid.UUID, active bool) (Organization, uuid.UUID, error) {
	chain, err := hierarchy(ctx, tx, id)
	if err != nil {
		return Organization{}, uuid.Nil, err
	}
	var org Organization
	for _, item := range chain {
		org, err = readOrg(ctx, tx, item.ID, true)
		if err != nil {
			return org, uuid.Nil, err
		}
		if active && org.State != "active" {
			return org, chain[0].ID, ErrConflict
		}
	}
	return org, chain[0].ID, nil
}

func lockAccounts(ctx context.Context, tx *sql.Tx, ids ...uuid.UUID) error {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for _, id := range slices.Compact(ids) {
		if id == uuid.Nil {
			continue
		}
		if err := lockAccountRow(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

func activeDuty(ctx context.Context, tx *sql.Tx, account, org uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, `SELECT d.id FROM admin_duty d JOIN account a ON a.id=d.account_id JOIN organization o ON o.id=d.org_id
		WHERE d.account_id=? AND d.org_id=? AND d.live_slot=1 AND a.state='active' AND NOT a.frozen AND o.state='active'`, account[:], org[:]).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return id, ErrForbidden
	}
	return id, err
}

func requireDuty(ctx context.Context, tx *sql.Tx, a Actor, org uuid.UUID) (uuid.UUID, error) {
	if a.System {
		return uuid.Nil, nil
	}
	return activeDuty(ctx, tx, a.ID, org)
}

func activeCandidate(ctx context.Context, tx *sql.Tx, id, base uuid.UUID, allowUnset bool) error {
	var owner uuid.UUID
	var eligible bool
	err := tx.QueryRowContext(ctx, `SELECT home_base_id,state='active' AND NOT frozen AND
		NOT EXISTS(SELECT 1 FROM system_admin WHERE account_id=a.id) FROM account a WHERE id=?`, id[:]).Scan(&owner, &eligible)
	if err != nil {
		return domainError(err)
	}
	if !eligible || (owner != base && !(allowUnset && owner == uuid.Nil)) {
		return ErrConflict
	}
	return nil
}

func bootstrapCandidate(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT home_base_id IS NULL AND state IN ('pending','active') AND NOT frozen
		AND NOT EXISTS (SELECT 1 FROM system_admin WHERE account_id=a.id) FROM account a WHERE id=?`, id[:]).Scan(&ok)
	if err != nil {
		return domainError(err)
	}
	if !ok {
		return ErrConflict
	}
	return nil
}

type NewOrganization struct {
	Parent            uuid.UUID `json:"parent_id"`
	Candidate         uuid.UUID `json:"candidate_id"`
	Name              string    `json:"name"`
	Kind              string    `json:"kind"`
	InitialMembership bool      `json:"initial_membership"`
	Reason            string    `json:"reason"`
}

func (p *Platform) CreateOrganization(ctx context.Context, a Actor, key string, in NewOrganization) (Result, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 160 || in.Candidate == uuid.Nil || in.Candidate == a.ID || (a.System && !reasonOK(in.Reason)) {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "create_organization", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		var base uuid.UUID
		id := uuid.New()
		if in.Kind == "base" {
			if !a.System || in.Parent != uuid.Nil {
				return Result{}, ErrForbidden
			}
			base = id
		} else {
			if in.InitialMembership {
				return Result{}, engine.ErrInput
			}
			parent, b, err := lockOrganization(ctx, tx, in.Parent, true)
			if err != nil {
				return Result{}, err
			}
			base = b
			legal := parent.Kind == "base" && in.Kind == "department" ||
				parent.Kind == "department" && (in.Kind == "subdepartment" || in.Kind == "group") ||
				parent.Kind == "subdepartment" && in.Kind == "group"
			if !legal {
				return Result{}, ErrConflict
			}
		}
		if err := lockAccounts(ctx, tx, a.ID, in.Candidate); err != nil {
			return Result{}, err
		}
		if err := recheckActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if _, err := requireDuty(ctx, tx, a, in.Parent); err != nil {
			return Result{}, err
		}
		if in.Kind == "base" {
			if err := bootstrapCandidate(ctx, tx, in.Candidate); err != nil {
				return Result{}, err
			}
		} else if err := activeCandidate(ctx, tx, in.Candidate, base, false); err != nil {
			return Result{}, err
		}
		state := "active"
		if in.Kind == "base" {
			state = "draft"
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO organization (id,parent_id,kind,name,state) VALUES (?,?,?,?,?)",
			id[:], dbx.NullableID(in.Parent), in.Kind, in.Name, state); err != nil {
			return Result{}, err
		}
		if state == "draft" {
			req := uuid.New()
			if _, err := tx.ExecContext(ctx, `INSERT INTO approval_request (id,kind,initiator_id,subject_id,declared_base_id,target_org_id,bootstrap_membership,reason,state,created_at,expires_at)
				VALUES (?,'bootstrap',?,?,?,?,?,?,'pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`,
				req[:], a.ID[:], in.Candidate[:], id[:], id[:], in.InitialMembership, in.Reason); err != nil {
				return Result{}, err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,'system',?)", req[:], id[:]); err != nil {
				return Result{}, err
			}
			if err := writeAudit(ctx, tx, a, id, in.Candidate, uuid.Nil, op, "invite_base", in.Reason); err != nil {
				return Result{}, err
			}
			return Result{ID: req, State: "pending"}, nil
		}
		if err := addDuty(ctx, tx, in.Candidate, id); err != nil {
			return Result{}, err
		}
		if err := writeAudit(ctx, tx, a, id, in.Candidate, uuid.Nil, op, "create_organization", in.Reason); err != nil {
			return Result{}, err
		}
		return Result{ID: id, State: state}, nil
	})
}

func addDuty(ctx context.Context, tx *sql.Tx, account, org uuid.UUID) error {
	id := uuid.New()
	_, err := tx.ExecContext(ctx, "INSERT INTO admin_duty (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", id[:], account[:], org[:])
	return err
}

func addMember(ctx context.Context, tx *sql.Tx, account, org uuid.UUID) (uuid.UUID, error) {
	id := uuid.New()
	_, err := tx.ExecContext(ctx, "INSERT INTO membership (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", id[:], account[:], org[:])
	return id, err
}

type NewAccount struct {
	Org         uuid.UUID `json:"acting_org_id"`
	DisplayName string    `json:"display_name"`
	Email       string    `json:"email"`
	Reason      string    `json:"reason"`
}

func (p *Platform) CreateAccount(ctx context.Context, a Actor, key string, in NewAccount) (Result, error) {
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if !reasonOK(in.Reason) || (in.Org == uuid.Nil && !a.System) || in.DisplayName == "" || len([]rune(in.DisplayName)) > 160 {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "create_account", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		var base uuid.UUID
		if in.Org != uuid.Nil {
			_, b, err := lockOrganization(ctx, tx, in.Org, true)
			if err != nil {
				return Result{}, err
			}
			base = b
		}
		if err := lockActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if _, err := requireDuty(ctx, tx, a, in.Org); err != nil {
			return Result{}, err
		}
		result, err := p.createAccount(ctx, tx, base, in.Org, in.DisplayName, in.Email)
		if err != nil {
			return Result{}, err
		}
		if strings.TrimSpace(in.Email) != "" {
			if _, err := p.newAction(ctx, tx, Actor{}, result.ID, uuid.Nil, uuid.Nil, op, "activate", "email", "", ""); err != nil {
				return Result{}, err
			}
		}
		if err := writeAudit(ctx, tx, a, in.Org, result.ID, uuid.Nil, op, "create_account", in.Reason); err != nil {
			return Result{}, err
		}
		return result, nil
	})
}

func (p *Platform) createAccount(ctx context.Context, tx *sql.Tx, base, org uuid.UUID, name, email string) (Result, error) {
	id := uuid.New()
	login := "u-" + strings.ReplaceAll(id.String(), "-", "")
	if _, err := tx.ExecContext(ctx, `INSERT INTO account (id,home_base_id,login_name,display_name,state,created_at)
		VALUES (?,?,?,?,'pending',UTC_TIMESTAMP(6))`, id[:], dbx.NullableID(base), login, name); err != nil {
		return Result{}, err
	}
	if err := p.engine.ProvisionSubject(ctx, tx, id); err != nil {
		return Result{}, err
	}
	if org != uuid.Nil {
		if _, err := addMember(ctx, tx, id, org); err != nil {
			return Result{}, err
		}
	}
	if strings.TrimSpace(email) != "" {
		display, normalized, err := normalizeAddress(email)
		if err != nil {
			return Result{}, err
		}
		if err := reserveEmail(ctx, tx, id, display, normalized); err != nil {
			return Result{}, err
		}
	}
	return Result{ID: id, Login: login, State: "pending"}, nil
}

func reserveEmail(ctx context.Context, tx *sql.Tx, id uuid.UUID, display, normalized string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE normalized=? AND expires_at<=UTC_TIMESTAMP(6)", normalized); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,expires_at)
		VALUES (?,?,'reservation',?,UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`, normalized, display, id[:])
	return err
}
