package application

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type Service struct {
	db            *sql.DB
	engine        *engine.Service
	keys          secret.Fingerprints
	cipher        secret.PayloadCipher
	operations    *operation.Store
	allowLoopback bool
}

func New(db *sql.DB, e *engine.Service, keys secret.Fingerprints, cipher secret.PayloadCipher, operations *operation.Store, allowLoopback bool) *Service {
	return &Service{db: db, engine: e, keys: keys, cipher: cipher, operations: operations, allowLoopback: allowLoopback}
}

type NewApplication struct {
	Base      uuid.UUID `json:"base_id"`
	Key       string    `json:"app_key"`
	Name      string    `json:"name"`
	Client    string    `json:"client_id"`
	Audience  string    `json:"audience"`
	Redirect  string    `json:"redirect_uri"`
	LaunchURI *string   `json:"launch_uri,omitempty"`
	TTL       uint32    `json:"ttl_seconds"`
	Preset    string    `json:"directory_preset"`
	Reason    string    `json:"reason"`
}

func (p *Service) RegisterApplication(ctx context.Context, a session.Actor, key string, in NewApplication) (operation.Result, error) {
	dbx.RequestAudit(ctx).ScopeOrg = in.Base
	if !a.System {
		return operation.Result{}, authenticator.ErrForbidden
	}
	if in.Key == "" || len([]rune(in.Key)) > 128 || in.Name == "" || len([]rune(in.Name)) > 160 || in.TTL == 0 || !operation.ValidReason(in.Reason) {
		return operation.Result{}, engine.ErrInput
	}
	if in.LaunchURI != nil && config.LaunchURL(*in.LaunchURI, p.allowLoopback) == nil {
		return operation.Result{}, engine.ErrInput
	}
	if in.Preset != "administrative" && in.Preset != "production" {
		return operation.Result{}, engine.ErrInput
	}
	return p.operations.Run(ctx, a.ID.String(), "register_application", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		base, _, err := organization.LockCandidate(ctx, tx, in.Base)
		if err != nil {
			return operation.Result{}, err
		}
		if base.Kind != "base" {
			return operation.Result{}, authenticator.ErrConflict
		}
		if err := session.LockActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		id, stream, root := uuid.New(), uuid.New(), uuid.New()
		appSecret, oidcSecret := secret.Opaque(), secret.Opaque()
		fp := p.keys.Make("application-credential", appSecret)
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_registration (id,app_key,name,base_id,state,ttl_seconds,credential_version,credential_digest,
			fingerprint_version,credential_expires_at,launch_uri) VALUES (?,?,?,?,'active',?,1,?,?,TIMESTAMPADD(SECOND,?,UTC_TIMESTAMP(6)),?)`,
			id[:], in.Key, in.Name, in.Base[:], in.TTL, fp.Digest[:], fp.Version, in.TTL, in.LaunchURI); err != nil {
			return operation.Result{}, err
		}
		if err := p.engine.ProvisionClient(ctx, tx, in.Client, in.Audience, in.Redirect, oidcSecret, id); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO delivery_progress (registration_id,stream_epoch) VALUES (?,?)", id[:], stream[:]); err != nil {
			return operation.Result{}, err
		}
		if err := initializeDirectory(ctx, tx, id, in.Preset); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO grant_source (id,registration_id,holder_org_id,kind,granted_by,created_at)
			VALUES (?,?,?,'root_distribution',?,UTC_TIMESTAMP(6))`, root[:], id[:], base.ID[:], a.ID[:]); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: id, State: "active", OIDCSecret: oidcSecret, AppCredential: appSecret}, operation.Audit(ctx, tx, a.ID, base.ID, uuid.Nil, id, op, "register_application", in.Reason)
	})
}

type GrantRequest struct {
	Org          uuid.UUID `json:"acting_org_id"`
	Registration uuid.UUID `json:"registration_id"`
	Upstream     uuid.UUID `json:"upstream_id"`
	Target       uuid.UUID `json:"target_org_id"`
	Member       uuid.UUID `json:"membership_id"`
	Kind         string    `json:"kind"`
	Reason       string    `json:"reason"`
}

func (p *Service) Grant(ctx context.Context, a session.Actor, key string, in GrantRequest) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg, audit.Registration = in.Org, in.Org, in.Registration
	if a.System {
		return operation.Result{}, authenticator.ErrForbidden
	}
	if !operation.ValidReason(in.Reason) || (in.Kind != "distribution" && in.Kind != "org_use" && in.Kind != "member_use") {
		return operation.Result{}, engine.ErrInput
	}
	return p.operations.Run(ctx, a.ID.String(), "grant", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		target, base, err := organization.LockCandidate(ctx, tx, in.Target)
		if err != nil {
			return operation.Result{}, err
		}
		chain, err := organization.Hierarchy(ctx, tx, target.ID)
		if err != nil {
			return operation.Result{}, err
		}
		descendant := false
		for _, o := range chain[:len(chain)-1] {
			descendant = descendant || o.ID == in.Org
		}
		if in.Kind == "member_use" {
			if target.ID != in.Org || in.Member == uuid.Nil {
				return operation.Result{}, authenticator.ErrForbidden
			}
		} else if !descendant || in.Member != uuid.Nil {
			return operation.Result{}, authenticator.ErrForbidden
		}
		if err := session.LockActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		duty, err := organization.ActiveDuty(ctx, tx, a.ID, in.Org)
		if err != nil {
			return operation.Result{}, err
		}
		if err := entitlement.LockRegistration(ctx, tx, in.Registration, base); err != nil {
			return operation.Result{}, err
		}
		var valid bool
		if err := tx.QueryRowContext(ctx, entitlement.EffectiveSources+` SELECT EXISTS(SELECT 1 FROM live WHERE id=? AND holder_org_id=?
			AND kind IN ('root_distribution','distribution'))`, in.Registration[:], in.Upstream[:], in.Org[:]).Scan(&valid); err != nil {
			return operation.Result{}, err
		}
		if !valid {
			return operation.Result{}, authenticator.ErrForbidden
		}
		if in.Member != uuid.Nil {
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM membership WHERE org_id=? AND id=? AND live_slot=1)", in.Org[:], in.Member[:]).Scan(&valid); err != nil {
				return operation.Result{}, err
			}
			if !valid {
				return operation.Result{}, authenticator.ErrConflict
			}
		}
		before, err := entitlement.Snapshot(ctx, tx, in.Registration, base)
		if err != nil {
			return operation.Result{}, err
		}
		id := uuid.New()
		if _, err := tx.ExecContext(ctx, `INSERT INTO grant_source (id,registration_id,holder_org_id,membership_id,kind,granted_by,issuer_duty_id,issuer_org_id,created_at)
			VALUES (?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6))`, id[:], in.Registration[:], target.ID[:], dbx.NullableID(in.Member), in.Kind, a.ID[:], duty[:], in.Org[:]); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO grant_edge (child_id,registration_id,upstream_id) VALUES (?,?,?)", id[:], in.Registration[:], in.Upstream[:]); err != nil {
			return operation.Result{}, err
		}
		if err := entitlement.PublishChanges(ctx, tx, before, op, in.Registration, base, false); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: id, State: "active"}, operation.Audit(ctx, tx, a.ID, in.Org, uuid.Nil, in.Registration, op, "grant", in.Reason)
	})
}

type Revocation struct {
	Org       uuid.UUID `json:"acting_org_id"`
	Immediate bool      `json:"immediate"`
	Reason    string    `json:"reason"`
}

func (p *Service) RevokeGrant(ctx context.Context, a session.Actor, id uuid.UUID, key string, in Revocation) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg = in.Org, in.Org
	if !operation.ValidReason(in.Reason) {
		return operation.Result{}, engine.ErrInput
	}
	return p.operations.Run(ctx, a.ID.String(), "revoke_grant", key, struct {
		ID    uuid.UUID
		Input Revocation
	}{id, in}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		var registration, owner, base uuid.UUID
		var kind string
		err := tx.QueryRowContext(ctx, `SELECT s.registration_id,s.issuer_org_id,r.base_id,s.kind FROM grant_source s
			JOIN app_registration r ON r.id=s.registration_id WHERE s.id=?`, id[:]).Scan(&registration, &owner, &base, &kind)
		if err != nil {
			return operation.Result{}, operation.DomainError(err)
		}
		if kind == "root_distribution" {
			return operation.Result{}, authenticator.ErrForbidden
		}
		org := in.Org
		if a.System && org == uuid.Nil {
			org = base
		}
		_, actingBase, err := organization.Lock(ctx, tx, org, true)
		if err != nil {
			return operation.Result{}, err
		}
		if actingBase != base {
			return operation.Result{}, authenticator.ErrForbidden
		}
		if err := session.LockActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if _, err := organization.RequireDuty(ctx, tx, a, org); err != nil {
			return operation.Result{}, err
		}
		if err := entitlement.LockRegistration(ctx, tx, registration, base); err != nil {
			return operation.Result{}, err
		}
		if !a.System && owner != org {
			var parent bool
			err := tx.QueryRowContext(ctx, `WITH RECURSIVE chain AS (
				SELECT s.id,s.issuer_org_id FROM grant_source s WHERE s.id=? UNION ALL
				SELECT g.id,g.issuer_org_id FROM chain c JOIN grant_edge e ON e.child_id=c.id JOIN grant_source g ON g.id=e.upstream_id
			) SELECT EXISTS(SELECT 1 FROM chain WHERE issuer_org_id=?)`, id[:], org[:]).Scan(&parent)
			if err != nil {
				return operation.Result{}, err
			}
			if !parent {
				return operation.Result{}, authenticator.ErrForbidden
			}
		}
		before, err := entitlement.Snapshot(ctx, tx, registration, base)
		if err != nil {
			return operation.Result{}, err
		}
		_, err = tx.ExecContext(ctx, `WITH RECURSIVE branch AS (
			SELECT id FROM grant_source WHERE id=? UNION ALL
			SELECT e.child_id FROM branch b JOIN grant_edge e ON e.upstream_id=b.id
		) UPDATE grant_source s JOIN branch b ON b.id=s.id SET s.ended_at=UTC_TIMESTAMP(6) WHERE s.ended_at IS NULL`, id[:])
		if err != nil {
			return operation.Result{}, err
		}
		if err := entitlement.PublishChanges(ctx, tx, before, op, registration, base, in.Immediate); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: id, State: "revoked"}, operation.Audit(ctx, tx, a.ID, org, uuid.Nil, registration, op, "revoke_grant", in.Reason)
	})
}
