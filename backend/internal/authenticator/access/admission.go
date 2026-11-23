package access

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

var ErrAppCredential = errors.New("APP_CREDENTIAL_INVALID")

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
