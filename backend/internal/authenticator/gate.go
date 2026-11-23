package authenticator

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/config"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

var ErrAppCredential = errors.New("APP_CREDENTIAL_INVALID")

// Authority reads account and registration rows for both in-process modules.
type Authority struct{ DB *sql.DB }

func (a Authority) FindLogin(ctx context.Context, name string) (uuid.UUID, error) {
	var id uuid.UUID
	if strings.Contains(name, "@") {
		return a.FindLoginAddress(ctx, name)
	}
	err := a.DB.QueryRowContext(ctx, "SELECT id FROM account WHERE login_name=?", name).Scan(&id)
	return id, err
}

func (Authority) CheckLogin(ctx context.Context, tx *sql.Tx, name string, id uuid.UUID) error {
	var bound uuid.UUID
	var err error
	if strings.Contains(name, "@") {
		err = tx.QueryRowContext(ctx, "SELECT account_id FROM email_claim WHERE kind='bound' AND normalized=?", name).Scan(&bound)
	} else {
		err = tx.QueryRowContext(ctx, "SELECT id FROM account WHERE login_name=?", name).Scan(&bound)
	}
	if errors.Is(err, sql.ErrNoRows) || (err == nil && bound != id) {
		return engine.ErrGrant
	}
	return err
}

func (Authority) LockAccount(ctx context.Context, tx *sql.Tx, id uuid.UUID) (uint64, bool, error) {
	var epoch uint64
	var active bool
	err := tx.QueryRowContext(ctx, "SELECT auth_epoch,state='active' AND NOT frozen FROM account WHERE id=? FOR UPDATE", id[:]).Scan(&epoch, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, engine.ErrGrant
	}
	return epoch, active, err
}

func (Authority) LockRegistration(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	var marker int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM app_registration WHERE id=? FOR UPDATE", id[:]).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return engine.ErrGrant
	}
	return err
}

// Gate releases engine-issued material only after the current policy and binding commit.
type Gate struct {
	authority Authority
	engine    *engine.Service
	keys      config.Fingerprints
}

func NewGate(authority Authority, e *engine.Service, keys config.Fingerprints) *Gate {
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
	if err != nil || b.RegistrationID == uuid.Nil {
		p.eligible = b.RegistrationID == uuid.Nil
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
	if err != nil || !enabled.Bool || !enabled.Valid {
		return p, err
	}
	p.eligible, err = eligible(ctx, tx, b.AccountID, b.RegistrationID, base)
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

type Admission struct {
	Issuer         string    `json:"issuer"`
	Subject        string    `json:"sub"`
	RegistrationID string    `json:"registration_id"`
	StreamEpoch    string    `json:"stream_epoch"`
	Sequence       uint64    `json:"admitted_seq,string"`
	Reference      string    `json:"admission_ref"`
	ExpiresAt      time.Time `json:"expires_at"`
}

func (g *Gate) UserInfo(ctx context.Context, access string) (string, error) {
	result, err := g.access(ctx, "", access, false)
	return result.Subject, err
}

func (g *Gate) Admit(ctx context.Context, credential, access string) (Admission, error) {
	return g.access(ctx, credential, access, true)
}

func (g *Gate) access(ctx context.Context, credential, raw string, admit bool) (Admission, error) {
	var result Admission
	tx, err := dbx.Begin(ctx, g.authority.DB)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var registration uuid.UUID
	if admit {
		registration, err = g.appCredential(ctx, tx, credential)
		if err != nil {
			return result, err
		}
	}
	b, err := g.engine.AccessEvidence(ctx, tx, raw)
	if err != nil {
		return result, err
	}
	if admit && registration != b.RegistrationID {
		return result, deny(ctx, tx, b, "admit")
	}
	p, err := g.lockPolicy(ctx, tx, b)
	if err != nil {
		return result, err
	}
	if admit {
		current, err := g.appCredential(ctx, tx, credential)
		if err != nil || current != registration {
			if err == nil {
				err = ErrAppCredential
			}
			return result, err
		}
	}
	issuance, err := uuid.Parse(b.ID)
	if err != nil {
		return result, err
	}
	b, err = g.engine.Evidence(ctx, tx, issuance)
	if err != nil {
		return result, err
	}
	row, err := getBinding(ctx, tx, issuance)
	if err != nil {
		return result, err
	}
	if !p.acceptsBinding(row, b) || !g.keys.Matches(row.accessVersion, row.access, "platform-access", raw) ||
		!b.AccessExpiresAt.After(time.Now()) {
		return result, deny(ctx, tx, b, "access")
	}
	result.Issuer, result.Subject = b.Issuer, b.Subject
	if admit {
		result, err = g.createAdmission(ctx, tx, b, p, issuance)
		if err != nil {
			return Admission{}, err
		}
	}
	if err := dbx.Audit(ctx, tx, b.AccountID, b.RegistrationID, "access", "success", "OK"); err != nil {
		return Admission{}, err
	}
	if err := tx.Commit(); err != nil {
		return Admission{}, err
	}
	return result, nil
}

func (g *Gate) appCredential(ctx context.Context, tx *sql.Tx, raw string) (uuid.UUID, error) {
	if raw == "" {
		return uuid.Nil, ErrAppCredential
	}
	for _, credential := range g.keys.Candidates("application-credential", raw) {
		var id uuid.UUID
		err := tx.QueryRowContext(ctx, `SELECT id FROM app_registration WHERE fingerprint_version=? AND credential_digest=?
			AND state='active' AND credential_expires_at>UTC_TIMESTAMP(6) AND (close_at IS NULL OR close_at>UTC_TIMESTAMP(6))`,
			credential.Version, credential.Digest[:]).Scan(&id)
		if !errors.Is(err, sql.ErrNoRows) {
			return id, err
		}
	}
	return uuid.Nil, ErrAppCredential
}

func (g *Gate) createAdmission(ctx context.Context, tx *sql.Tx, b engine.BindingEvidence, p currentPolicy, issuance uuid.UUID) (Admission, error) {
	var secret [32]byte
	rand.Read(secret[:])
	reference := base64.RawURLEncoding.EncodeToString(secret[:])
	fingerprint := g.keys.Make("admission-reference", reference)
	now := time.Now().UTC().Truncate(time.Microsecond)
	result := Admission{Issuer: b.Issuer, Subject: b.Subject, RegistrationID: b.RegistrationID.String(),
		StreamEpoch: p.stream.String(), Sequence: p.sequence, Reference: reference, ExpiresAt: now.Add(12 * time.Hour)}
	id := uuid.New()
	_, err := tx.ExecContext(ctx, `INSERT INTO admission (id,fingerprint_version,ref_digest,registration_id,account_id,
		issuance_id,recovery_generation,stream_epoch,admitted_seq,confirmed_at,expires_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		id[:], fingerprint.Version, fingerprint.Digest[:], b.RegistrationID[:], b.AccountID[:], issuance[:],
		b.RecoveryGeneration, p.stream[:], p.sequence, now, result.ExpiresAt)
	if err != nil {
		return Admission{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE app_subject SET first_admitted_at=COALESCE(first_admitted_at,?)
		WHERE registration_id=? AND account_id=?`, now, b.RegistrationID[:], b.AccountID[:])
	return result, err
}
