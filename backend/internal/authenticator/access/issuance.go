package access

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

// IssuanceGate checks platform authorization separately from protocol validation.
type IssuanceGate interface {
	// CheckRefresh verifies the current platform binding of the original refresh
	// material after the engine has verified the client and checked for replay.
	CheckRefresh(ctx context.Context, originalRefreshToken string, prepared engine.PreparedExchange) error
	// FinalizeIssuance verifies the actual token response against the committed
	// engine record and current platform authority. Success means the platform
	// binding committed and the gateway may release the response.
	FinalizeIssuance(context.Context, engine.ExchangeResult) error
}

// Gate releases engine-issued material only after the current policy and binding commit.
type Gate struct {
	authority account.Authority
	engine    *engine.Service
	keys      secret.Fingerprints
}

func NewGate(authority account.Authority, e *engine.Service, keys secret.Fingerprints) *Gate {
	return &Gate{authority: authority, engine: e, keys: keys}
}

var _ IssuanceGate = (*Gate)(nil)

type currentPolicy struct {
	epoch                   uint64
	accountActive, eligible bool
	stream                  uuid.UUID
	sequence, cutoff        uint64
}

func (g *Gate) lockPolicy(ctx context.Context, tx *sql.Tx, b engine.BindingEvidence) (currentPolicy, error) {
	var p currentPolicy
	var err error
	p.epoch, p.accountActive, err = g.authority.LockAccount(ctx, tx, b.AccountID)
	if err != nil {
		return p, err
	}
	if b.RegistrationID == uuid.Nil {
		err = tx.QueryRowContext(ctx, "SELECT kind='standard' FROM account WHERE id=?", b.AccountID[:]).Scan(&p.eligible)
		return p, err
	}
	if err := g.authority.LockRegistration(ctx, tx, b.RegistrationID); err != nil {
		return p, err
	}
	const query = `SELECT d.stream_epoch,d.committed_seq,GREATEST(d.instant_cutoff,COALESCE(s.instant_cutoff,0)),
		r.state='active' AND r.credential_expires_at>UTC_TIMESTAMP(6) AND (r.close_at IS NULL OR r.close_at>UTC_TIMESTAMP(6))
		AND o.state='active',r.base_id
		FROM app_registration r JOIN delivery_progress d ON d.registration_id=r.id JOIN organization o ON o.id=r.base_id
		LEFT JOIN app_subject s ON s.registration_id=r.id AND s.account_id=? WHERE r.id=?`
	var enabled sql.NullBool
	var base uuid.UUID
	err = tx.QueryRowContext(ctx, query, b.AccountID[:], b.RegistrationID[:]).Scan(&p.stream, &p.sequence, &p.cutoff, &enabled, &base)
	if errors.Is(err, sql.ErrNoRows) {
		return p, engine.ErrGrant
	}
	if err == nil {
		dbx.RequestAudit(ctx).ScopeOrg = base
	}
	if err != nil || !enabled.Bool || !enabled.Valid {
		return p, err
	}
	p.eligible, err = entitlement.Eligible(ctx, tx, b.AccountID, b.RegistrationID, base)
	return p, err
}

func (p currentPolicy) accepts(b engine.BindingEvidence) bool {
	return p.accountActive && p.eligible && p.epoch == b.AuthEpoch && b.ClientEnabled &&
		b.ClientConfigVersion == b.CurrentClientVersion && b.CredentialEpoch == b.CurrentCredentialEpoch &&
		b.RecoveryGeneration == b.CurrentGeneration && !b.FamilyEnded && !b.SessionEnded && b.SessionExpiresAt.After(time.Now())
}

type binding struct {
	account, registration, stream uuid.UUID
	client                        string
	sequence                      sql.Null[uint64]
	refreshVersion                sql.Null[uint16]
	refresh                       []byte
	accessVersion                 uint16
	access                        []byte
}

func getBinding(ctx context.Context, tx *sql.Tx, id uuid.UUID) (binding, error) {
	var b binding
	err := tx.QueryRowContext(ctx, `SELECT account_id,registration_id,stream_epoch,client_id,issued_seq,
		refresh_fingerprint_version,refresh_fingerprint,access_fingerprint_version,access_fingerprint
		FROM issued_binding WHERE issuance_id=?`, id[:]).Scan(&b.account, &b.registration, &b.stream, &b.client,
		&b.sequence, &b.refreshVersion, &b.refresh, &b.accessVersion, &b.access)
	if errors.Is(err, sql.ErrNoRows) {
		err = engine.ErrGrant
	}
	return b, err
}

func (p currentPolicy) acceptsBinding(row binding, b engine.BindingEvidence) bool {
	return p.accepts(b) && row.account == b.AccountID && row.client == b.ClientID && row.registration == b.RegistrationID &&
		(row.registration == uuid.Nil || (row.stream == p.stream && row.sequence.Valid && row.sequence.V >= p.cutoff))
}

func (g *Gate) CheckRefresh(ctx context.Context, original string, prepared engine.PreparedExchange) error {
	refreshID, err := uuid.Parse(prepared.RefreshID)
	if err != nil {
		return engine.ErrGrant
	}
	tx, err := dbx.Begin(ctx, g.authority.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b, err := g.engine.RefreshEvidence(ctx, tx, refreshID)
	if err != nil {
		return err
	}
	p, err := g.lockPolicy(ctx, tx, b)
	if err != nil {
		return err
	}
	b, err = g.engine.RefreshEvidence(ctx, tx, refreshID)
	if err != nil {
		return err
	}
	if b.RefreshFamilyID != prepared.RefreshFamilyID || b.SessionID != prepared.SessionID ||
		b.ClientID != prepared.ClientID || b.ClientConfigVersion != prepared.ClientConfigVersion {
		return engine.ErrGrant
	}
	id, err := uuid.Parse(b.ID)
	if err != nil {
		return err
	}
	row, err := getBinding(ctx, tx, id)
	if err != nil {
		return err
	}
	if !p.acceptsBinding(row, b) || !row.refreshVersion.Valid || !g.keys.Matches(row.refreshVersion.V, row.refresh, "platform-refresh", original) {
		return engine.ErrGrant
	}
	return tx.Commit()
}

func (g *Gate) FinalizeIssuance(ctx context.Context, result engine.ExchangeResult) error {
	id, err := uuid.Parse(result.Issuance.ID)
	if err != nil {
		return engine.ErrGrant
	}
	tx, err := dbx.Begin(ctx, g.authority.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b, err := g.engine.Evidence(ctx, tx, id)
	if err != nil {
		return err
	}
	p, err := g.lockPolicy(ctx, tx, b)
	if err != nil {
		return err
	}
	b, err = g.engine.Evidence(ctx, tx, id)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if !p.accepts(b) || !b.AccessExpiresAt.After(now) {
		return deny(ctx, tx, b, "finalize")
	}
	if err := g.engine.VerifyResult(ctx, tx, b, result); err != nil {
		return err
	}
	if b.PreviousIssuanceID != uuid.Nil {
		prior, err := getBinding(ctx, tx, b.PreviousIssuanceID)
		if err != nil {
			return err
		}
		if !p.acceptsBinding(prior, b) {
			return deny(ctx, tx, b, "finalize")
		}
	}
	var seq any
	if b.RegistrationID != uuid.Nil {
		seq = p.sequence
		_, err = tx.ExecContext(ctx, `INSERT INTO app_subject (registration_id,account_id,external_subject,first_bound_at)
			VALUES (?,?,?,?) ON DUPLICATE KEY UPDATE account_id=account_id`, b.RegistrationID[:], b.AccountID[:], b.Subject, now)
		if err != nil {
			return err
		}
		var stored string
		if err := tx.QueryRowContext(ctx, `SELECT external_subject FROM app_subject WHERE registration_id=? AND account_id=?`,
			b.RegistrationID[:], b.AccountID[:]).Scan(&stored); err != nil || stored != b.Subject {
			return engine.ErrGrant
		}
	}
	access := g.keys.Make("platform-access", result.Tokens.AccessToken)
	refresh := g.keys.Make("platform-refresh", result.Tokens.RefreshToken)
	_, err = tx.ExecContext(ctx, `INSERT INTO issued_binding
		(issuance_id,account_id,client_id,registration_id,stream_epoch,issued_seq,access_fingerprint_version,access_fingerprint,
		 refresh_fingerprint_version,refresh_fingerprint,previous_issuance_id,committed_at,expires_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, id[:], b.AccountID[:], b.ClientID, dbx.NullableID(b.RegistrationID),
		dbx.NullableID(p.stream), seq, access.Version, access.Digest[:], refresh.Version, refresh.Digest[:],
		dbx.NullableID(b.PreviousIssuanceID), now, b.AccessExpiresAt)
	if err != nil {
		return err
	}
	if err := dbx.Audit(ctx, tx, b.AccountID, b.RegistrationID, "finalize", "success", "OK"); err != nil {
		return err
	}
	return tx.Commit()
}

func deny(ctx context.Context, tx *sql.Tx, b engine.BindingEvidence, action string) error {
	if err := dbx.Audit(ctx, tx, b.AccountID, b.RegistrationID, action, "denied", "INVALID_GRANT"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return engine.ErrGrant
}
