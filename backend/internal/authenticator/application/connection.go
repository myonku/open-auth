package application

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type registration struct {
	id, base                                    uuid.UUID
	state, name                                 string
	version, credentialVersion, brandingVersion uint64
	ttl                                         uint32
	fingerprint                                 uint16
	digest                                      []byte
	expires, closeAt                            sql.NullTime
	syncDisplay                                 bool
	now                                         time.Time
}

func (p *Service) AuditResponse(ctx context.Context, action string, status int, code string) error {
	return dbx.AuditResponse(ctx, p.db, action, status, code)
}

func lockRegistration(ctx context.Context, tx *sql.Tx, id uuid.UUID) (registration, error) {
	return readRegistration(ctx, tx, id, " FOR UPDATE")
}

func readRegistration(ctx context.Context, tx *sql.Tx, id uuid.UUID, lock string) (registration, error) {
	r := registration{id: id}
	err := tx.QueryRowContext(ctx, `SELECT base_id,state,name,version,credential_version,branding_version,ttl_seconds,
		COALESCE(fingerprint_version,0),credential_digest,credential_expires_at,close_at,sync_display_name
		FROM app_registration WHERE id=?`+lock, id[:]).Scan(&r.base, &r.state, &r.name, &r.version,
		&r.credentialVersion, &r.brandingVersion, &r.ttl, &r.fingerprint, &r.digest, &r.expires, &r.closeAt, &r.syncDisplay)
	r.now = time.Now().UTC().Truncate(time.Microsecond)
	if errors.Is(err, sql.ErrNoRows) {
		err = authenticator.ErrMissing
	}
	if err == nil {
		audit := dbx.RequestAudit(ctx)
		audit.Registration, audit.ScopeOrg = r.id, r.base
	}
	return r, err
}

func (r registration) due() bool {
	return r.closeAt.Valid && !r.closeAt.Time.After(r.now)
}

func (p *Service) validCredential(r registration, raw string) bool {
	return p.keys.Matches(r.fingerprint, r.digest, "application-credential", raw) &&
		(r.state == "active" || r.state == "paused") && r.expires.Valid && r.expires.Time.After(r.now) && !r.due()
}

type credentialLookup interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// CredentialRegistration resolves a bearer to its current registration. Access
// uses it before taking account locks, then rechecks under the registration lock.
func CredentialRegistration(ctx context.Context, q credentialLookup, keys secret.Fingerprints, raw string) (uuid.UUID, error) {
	id, err := findCredential(ctx, q, keys, raw)
	if err != nil {
		return uuid.Nil, err
	}
	var valid bool
	err = q.QueryRowContext(ctx, `SELECT state IN ('active','paused') AND credential_expires_at>UTC_TIMESTAMP(6)
		AND (close_at IS NULL OR close_at>UTC_TIMESTAMP(6)) AND credential_digest=?
		AND fingerprint_version=? FROM app_registration WHERE id=?`, id.Digest[:], id.Version, id.Registration[:]).Scan(&valid)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !valid) {
		return uuid.Nil, authenticator.ErrAppCredential
	}
	return id.Registration, err
}

type credentialMatch struct {
	secret.Fingerprint
	Registration uuid.UUID
}

func findCredential(ctx context.Context, q credentialLookup, keys secret.Fingerprints, raw string) (credentialMatch, error) {
	if len(raw) == 43 {
		for _, fp := range keys.Candidates("application-credential", raw) {
			match := credentialMatch{Fingerprint: fp}
			err := q.QueryRowContext(ctx, "SELECT id FROM app_registration WHERE fingerprint_version=? AND credential_digest=?",
				fp.Version, fp.Digest[:]).Scan(&match.Registration)
			if err == nil {
				dbx.RequestAudit(ctx).Registration = match.Registration
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return match, err
			}
		}
	}
	return credentialMatch{}, authenticator.ErrAppCredential
}

func (p *Service) authenticate(ctx context.Context, tx *sql.Tx, raw string) (registration, error) {
	match, err := findCredential(ctx, tx, p.keys, raw)
	if err != nil {
		return registration{}, err
	}
	r, err := lockRegistration(ctx, tx, match.Registration)
	if err != nil {
		return r, err
	}
	if r.fingerprint != match.Version || !p.validCredential(r, raw) {
		return r, authenticator.ErrAppCredential
	}
	return r, nil
}

func applicationCall[T any](ctx context.Context, p *Service, raw, action string,
	run func(*sql.Tx, registration) (T, error)) (T, error) {
	var out T
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	r, err := p.authenticate(ctx, tx, raw)
	if err == nil {
		out, err = run(tx, r)
	} else if r.due() && errors.Is(err, authenticator.ErrAppCredential) {
		// Apply an elapsed schedule during the request; the worker covers idle apps.
		if closeErr := p.closeScheduled(ctx, tx, r); closeErr != nil {
			return out, closeErr
		}
		if auditErr := dbx.Audit(ctx, tx, uuid.Nil, r.id, action, "denied", err.Error()); auditErr != nil {
			return out, auditErr
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return out, commitErr
		}
		return out, err
	}
	if err != nil {
		_ = tx.Rollback()
		return out, p.auditApplicationError(ctx, r.id, action, err)
	}
	return out, tx.Commit()
}

func (p *Service) auditApplicationError(ctx context.Context, id uuid.UUID, action string, cause error) error {
	outcome, code := "denied", cause.Error()
	switch cause {
	case authenticator.ErrAppCredential, authenticator.ErrStaleEpoch, authenticator.ErrReconcile,
		authenticator.ErrVersion, authenticator.ErrPrecondition, authenticator.ErrMissing, authenticator.ErrTerminal,
		authenticator.ErrForbidden:
	case engine.ErrInput:
		code = "INVALID_REQUEST"
	case engine.ErrRateLimit:
		code = "RATE_LIMITED"
	default:
		if !errors.Is(cause, authenticator.ErrIdempotency) {
			outcome, code = "error", "DEPENDENCY_UNAVAILABLE"
		} else {
			code = authenticator.ErrIdempotency.Error()
		}
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := dbx.Audit(ctx, tx, uuid.Nil, id, action, outcome, code); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return cause
}

func (p *Service) Limit(ctx context.Context, raw string) error {
	return p.limit(ctx, raw, "application-http", 240)
}

func (p *Service) LimitDirectory(ctx context.Context, raw string) error {
	return p.limit(ctx, raw, "directory-http", 120)
}

func (p *Service) limit(ctx context.Context, raw, purpose string, limit int) error {
	match, err := findCredential(ctx, p.db, p.keys, raw)
	if errors.Is(err, authenticator.ErrAppCredential) {
		return nil // Authentication and its denial audit belong to the use case.
	}
	if err != nil {
		return err
	}
	start := time.Now().UTC().Truncate(10 * time.Second)
	bucket := p.keys.Make(purpose, match.Registration.String())
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO rate_limit_bucket (purpose,fingerprint_version,bucket_digest,window_start,expires_at,attempts)
		VALUES (?,?,?,?,?,1) ON DUPLICATE KEY UPDATE attempts=IF(window_start>=?,LEAST(attempts+1,?),1),
		window_start=GREATEST(window_start,?),expires_at=GREATEST(expires_at,?)`,
		purpose, bucket.Version, bucket.Digest[:], start, start.Add(10*time.Second), start, limit+1, start, start.Add(10*time.Second)); err != nil {
		return err
	}
	var attempts int
	err = tx.QueryRowContext(ctx, `SELECT attempts FROM rate_limit_bucket WHERE purpose=?
		AND fingerprint_version=? AND bucket_digest=?`, purpose, bucket.Version, bucket.Digest[:]).Scan(&attempts)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if attempts > limit {
		action := "application_rate_limit"
		if purpose == "directory-http" {
			action = "directory_rate_limit"
		}
		return p.auditApplicationError(ctx, match.Registration, action, engine.ErrRateLimit)
	}
	return nil
}

func (p *Service) CheckCredential(ctx context.Context, raw string) error {
	_, err := applicationCall(ctx, p, raw, "verify_branding_credential", func(*sql.Tx, registration) (struct{}, error) { return struct{}{}, nil })
	return err
}

type Heartbeat struct {
	Registration uuid.UUID  `json:"registration_id"`
	Epoch        uuid.UUID  `json:"stream_epoch"`
	ServerTime   time.Time  `json:"server_time"`
	ExpiresAt    time.Time  `json:"credential_expires_at"`
	Version      uint64     `json:"credential_version,string"`
	Interval     float64    `json:"heartbeat_interval_seconds"`
	State        string     `json:"state"`
	CloseAt      *time.Time `json:"close_at,omitempty"`
}

func (p *Service) Heartbeat(ctx context.Context, raw, instance string) (Heartbeat, error) {
	instance = strings.TrimSpace(instance)
	return applicationCall(ctx, p, raw, "application_heartbeat", func(tx *sql.Tx, r registration) (Heartbeat, error) {
		if instance == "" || utf8.RuneCountInString(instance) > 160 || strings.ContainsAny(instance, "\r\n\x00") {
			return Heartbeat{}, engine.ErrInput
		}
		progress, err := delivery.ReadProgress(ctx, tx, r.id)
		if err != nil {
			return Heartbeat{}, err
		}
		out := Heartbeat{Registration: r.id, Epoch: progress.Epoch, ServerTime: r.now, ExpiresAt: r.expires.Time,
			Version: r.credentialVersion, Interval: min(30, float64(r.ttl)/3), State: r.state}
		if r.closeAt.Valid {
			out.CloseAt = &r.closeAt.Time
		} else if deadline := r.now.Add(time.Duration(r.ttl) * time.Second); deadline.After(out.ExpiresAt) {
			out.ExpiresAt = deadline
			if _, err := tx.ExecContext(ctx, "UPDATE app_registration SET credential_expires_at=? WHERE id=?", deadline, r.id[:]); err != nil {
				return Heartbeat{}, err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_instance (registration_id,instance_name,last_heartbeat,credential_version)
			VALUES (?,?,?,?) ON DUPLICATE KEY UPDATE last_heartbeat=GREATEST(last_heartbeat,?),credential_version=?`,
			r.id[:], instance, r.now, r.credentialVersion, r.now, r.credentialVersion); err != nil {
			return Heartbeat{}, err
		}
		return out, dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, "application_heartbeat")
	})
}

type ConnectionStatus struct {
	Registration       uuid.UUID  `json:"registration_id"`
	State              string     `json:"state"`
	Version            uint64     `json:"credential_version,string"`
	ExpiresAt          *time.Time `json:"credential_expires_at,omitempty"`
	CloseAt            *time.Time `json:"close_at,omitempty"`
	Instances          []Instance `json:"instances"`
	UnconfirmedClosure bool       `json:"unconfirmed_closure"`
	OldestPendingAt    *time.Time `json:"oldest_pending_at,omitempty"`
	delivery.Progress  `json:",inline"`
}

type Instance struct {
	Name          string    `json:"instance_name"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
	Version       uint64    `json:"credential_version,string"`
	Connected     bool      `json:"connected"`
}

func connectionStatus(ctx context.Context, tx *sql.Tx, r registration) (ConnectionStatus, error) {
	out := ConnectionStatus{Registration: r.id, State: r.state, Version: r.credentialVersion, Instances: []Instance{}}
	if r.expires.Valid {
		out.ExpiresAt = &r.expires.Time
	}
	if r.closeAt.Valid {
		out.CloseAt = &r.closeAt.Time
	}
	var err error
	out.Progress, err = delivery.ReadProgress(ctx, tx, r.id)
	if err != nil {
		return out, err
	}
	out.UnconfirmedClosure = r.state == "closed" && out.Acked < out.Cutoff
	var oldest sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT MIN(committed_at) FROM outbox_event
		WHERE registration_id=? AND stream_epoch=? AND seq>?`, r.id[:], out.Epoch[:], out.Acked).Scan(&oldest)
	if err != nil {
		return out, err
	}
	if oldest.Valid {
		out.OldestPendingAt = &oldest.Time
	}
	rows, err := tx.QueryContext(ctx, `SELECT instance_name,last_heartbeat,credential_version FROM app_instance
		WHERE registration_id=? ORDER BY last_heartbeat DESC,instance_name LIMIT 100`, r.id[:])
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var i Instance
		if err := rows.Scan(&i.Name, &i.LastHeartbeat, &i.Version); err != nil {
			return out, err
		}
		i.Connected = r.state != "closed" && !r.due() && r.expires.Valid && r.expires.Time.After(r.now) &&
			i.Version == r.credentialVersion && i.LastHeartbeat.After(r.now.Add(-time.Duration(min(90, r.ttl))*time.Second))
		out.Instances = append(out.Instances, i)
	}
	return out, rows.Err()
}

func (p *Service) Connection(ctx context.Context, raw string) (ConnectionStatus, error) {
	return applicationCall(ctx, p, raw, "application_status", func(tx *sql.Tx, r registration) (ConnectionStatus, error) {
		out, err := connectionStatus(ctx, tx, r)
		if err != nil {
			return out, err
		}
		return out, dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, "application_status")
	})
}

type KnownSubject struct {
	Subject     string `json:"sub"`
	Eligible    bool   `json:"eligibility"`
	Cutoff      uint64 `json:"instant_cutoff,string"`
	DisplayName string `json:"display_name,omitempty"`
}

func knownSubject(ctx context.Context, tx *sql.Tx, r registration, subject string) (KnownSubject, error) {
	out := KnownSubject{Subject: subject}
	var id uuid.UUID
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT s.account_id,s.instant_cutoff,a.display_name,
		a.state='active' AND NOT a.frozen AND o.state='active' FROM app_subject s JOIN account a ON a.id=s.account_id
		JOIN organization o ON o.id=? WHERE s.registration_id=? AND s.external_subject=? AND s.first_admitted_at IS NOT NULL`,
		r.base[:], r.id[:], subject).Scan(&id, &out.Cutoff, &out.DisplayName, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return out, authenticator.ErrMissing
	}
	if err != nil {
		return out, err
	}
	if !r.syncDisplay {
		out.DisplayName = ""
	}
	if active && r.state == "active" {
		out.Eligible, err = entitlement.Eligible(ctx, tx, id, r.id, r.base)
	}
	return out, err
}

func (p *Service) Subject(ctx context.Context, raw, subject string) (KnownSubject, error) {
	return applicationCall(ctx, p, raw, "application_subject", func(tx *sql.Tx, r registration) (KnownSubject, error) {
		out, err := knownSubject(ctx, tx, r, subject)
		if err != nil {
			return out, err
		}
		return out, dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, "application_subject")
	})
}
