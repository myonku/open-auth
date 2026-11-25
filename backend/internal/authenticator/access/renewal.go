package access

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type admissionRow struct {
	id, account, registration, stream uuid.UUID
	generation, sequence              uint64
}

func (g *Gate) lookupAdmission(ctx context.Context, tx *sql.Tx, reference string) (admissionRow, error) {
	var r admissionRow
	if len(reference) != 43 {
		return r, engine.ErrGrant
	}
	for _, fp := range g.keys.Candidates("admission-reference", reference) {
		err := tx.QueryRowContext(ctx, `SELECT id,account_id,registration_id,stream_epoch,recovery_generation,admitted_seq FROM admission
			WHERE fingerprint_version=? AND ref_digest=? AND expires_at>UTC_TIMESTAMP(6)`, fp.Version, fp.Digest[:]).
			Scan(&r.id, &r.account, &r.registration, &r.stream, &r.generation, &r.sequence)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		return r, err
	}
	return r, engine.ErrGrant
}

func (g *Gate) Renew(ctx context.Context, credential, reference string) (Admission, error) {
	var out Admission
	tx, err := dbx.Begin(ctx, g.authority.DB)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	reg, err := g.appCredential(ctx, tx, credential)
	if err != nil {
		return out, err
	}
	old, err := g.lookupAdmission(ctx, tx, reference)
	if err != nil {
		return out, err
	}
	if old.registration != reg {
		return out, engine.ErrGrant
	}
	dbx.RequestAudit(ctx).Subject = old.account
	p, err := g.lockPolicy(ctx, tx, engine.BindingEvidence{AccountID: old.account, RegistrationID: reg})
	if err != nil {
		return out, err
	}
	curr, err := g.appCredential(ctx, tx, credential)
	if err != nil {
		return out, err
	}
	if curr != reg {
		return out, ErrAppCredential
	}
	var generation uint64
	var issuer, subject string
	if err := tx.QueryRowContext(ctx, `SELECT r.generation,e.issuer,s.external_subject FROM recovery_state r JOIN app_subject s
		ON s.account_id=? AND s.registration_id=? JOIN engine_subject e ON e.account_id=s.account_id WHERE r.singleton=1`,
		old.account[:], reg[:]).Scan(&generation, &issuer, &subject); err != nil {
		return out, operation.DomainError(err)
	}
	current, err := g.lookupAdmission(ctx, tx, reference)
	if err != nil {
		return out, err
	}
	if current != old || generation != old.generation || old.stream != p.stream || old.sequence < p.cutoff || !p.accountActive || !p.eligible {
		return out, engine.ErrGrant
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	out = Admission{Issuer: issuer, Subject: subject, RegistrationID: reg.String(), StreamEpoch: p.stream.String(), Sequence: p.sequence, ConfirmedAt: now, ExpiresAt: now.Add(12 * time.Hour)}
	var id, epoch uuid.UUID
	var fingerprintVersion uint16
	var derived bool
	err = tx.QueryRowContext(ctx, `SELECT id,fingerprint_version,stream_epoch,admitted_seq,confirmed_at,expires_at,derived_reference
		FROM admission WHERE previous_id=?`, old.id[:]).Scan(&id, &fingerprintVersion, &epoch, &out.Sequence, &out.ConfirmedAt, &out.ExpiresAt, &derived)
	if errors.Is(err, sql.ErrNoRows) {
		id = uuid.New()
		out.Reference = g.newDerivedRef(id)
		fp := g.keys.Make("admission-reference", out.Reference)
		if _, err := tx.ExecContext(ctx, `INSERT INTO admission (id,fingerprint_version,ref_digest,registration_id,account_id,previous_id,recovery_generation,
			stream_epoch,admitted_seq,confirmed_at,expires_at,derived_reference) VALUES (?,?,?,?,?,?,?,?,?,?,?,TRUE)`, id[:], fp.Version, fp.Digest[:], reg[:],
			old.account[:], old.id[:], generation, p.stream[:], p.sequence, now, out.ExpiresAt); err != nil {
			return Admission{}, err
		}
	} else {
		if err != nil {
			return Admission{}, err
		}
		if !derived || epoch != p.stream || out.Sequence < p.cutoff || !out.ExpiresAt.After(now) {
			return Admission{}, engine.ErrGrant
		}
		var available bool
		out.Reference, available = g.keys.Derive(fingerprintVersion, "admission-reference-material", id.String())
		if !available {
			return Admission{}, engine.ErrGrant
		}
	}
	if err := admissionName(ctx, tx, reg, old.account, &out); err != nil {
		return Admission{}, err
	}
	if err := dbx.Audit(ctx, tx, old.account, reg, "renew", "success", "OK"); err != nil {
		return Admission{}, err
	}
	return out, tx.Commit()
}
