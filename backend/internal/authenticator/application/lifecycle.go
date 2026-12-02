package application

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type LifecycleInput struct {
	Version     uint64         `json:"expected_version,string"`
	Reason      string         `json:"reason"`
	Action      string         `json:"action"`
	Name        *string        `json:"name"`
	Redirect    *string        `json:"redirect_uri"`
	LaunchURI   jsontext.Value `json:"launch_uri,omitempty"`
	TTL         *uint32        `json:"ttl_seconds"`
	SyncDisplay *bool          `json:"sync_display_name"`
	CloseAt     *time.Time     `json:"close_at"`
}

func (p *Service) ChangeRegistration(ctx context.Context, a session.Actor, id uuid.UUID, key string, in LifecycleInput) (operation.Result, error) {
	if !a.System {
		return operation.Result{}, authenticator.ErrForbidden
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		in.Name = &name
	}
	if in.CloseAt != nil {
		at := in.CloseAt.UTC().Truncate(time.Microsecond)
		in.CloseAt = &at
	}
	settings := in.Name != nil || in.Redirect != nil || len(in.LaunchURI) > 0 || in.TTL != nil || in.SyncDisplay != nil
	if in.Version == 0 || !operation.ValidReason(in.Reason) || (in.CloseAt != nil) != (in.Action == "schedule_close") ||
		settings != (in.Action == "configure") {
		return operation.Result{}, engine.ErrInput
	}
	// Also resolve elapsed plans for administrators acting without an application request.
	if err := p.closeIfDue(ctx, id); err != nil {
		return operation.Result{}, err
	}
	return p.operations.RunChecked(ctx, a.ID.String(), "registration_"+in.Action, key, struct {
		ID    uuid.UUID
		Input LifecycleInput
	}{id, in}, func(ctx context.Context, tx *sql.Tx) error { return session.LockActor(ctx, tx, a) },
		func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
			r, err := lockRegistration(ctx, tx, id)
			if err != nil {
				return operation.Result{}, err
			}
			if r.state == "closed" || r.due() {
				return operation.Result{}, authenticator.ErrTerminal
			}
			if r.version != in.Version {
				return operation.Result{}, authenticator.ErrVersion
			}
			out := operation.Result{ID: id, State: r.state, Version: strconv.FormatUint(r.version+1, 10)}
			if err := p.applyChange(ctx, tx, r, in, op, &out); err != nil {
				return operation.Result{}, err
			}
			return out, operation.Audit(ctx, tx, a.ID, r.base, uuid.Nil, id, op, "registration_"+in.Action, in.Reason)
		})
}

func (p *Service) applyChange(ctx context.Context, tx *sql.Tx, r registration, in LifecycleInput, op uuid.UUID, out *operation.Result) error {
	var err error
	publish := true
	switch in.Action {
	case "configure":
		if in.Redirect != nil && r.state != "paused" {
			return authenticator.ErrVersion
		}
		if in.Name != nil && (*in.Name == "" || utf8.RuneCountInString(*in.Name) > 160) || in.TTL != nil && *in.TTL == 0 {
			return engine.ErrInput
		}
		var launch *string
		if len(in.LaunchURI) > 0 {
			if json.Unmarshal(in.LaunchURI, &launch) != nil || (launch != nil && config.LaunchURL(*launch, p.allowLoopback) == nil) {
				return engine.ErrInput
			}
		}
		if in.Redirect != nil {
			if err := p.engine.ConfigureApplicationClient(ctx, tx, r.id, false, in.Redirect); err != nil {
				return err
			}
		}
		publish = false
		_, err = tx.ExecContext(ctx, `UPDATE app_registration SET branding_version=branding_version+IF(name<>COALESCE(?,name),1,0),
			name=COALESCE(?,name),ttl_seconds=COALESCE(?,ttl_seconds),sync_display_name=COALESCE(?,sync_display_name),
			launch_uri=IF(?,?,launch_uri),version=version+1
			WHERE id=?`, in.Name, in.Name, in.TTL, in.SyncDisplay, len(in.LaunchURI) > 0, launch, r.id[:])
	case "pause", "resume":
		active := in.Action == "resume"
		if active && r.state != "paused" || !active && r.state != "active" {
			return authenticator.ErrVersion
		}
		r.state = "paused"
		if active {
			r.state = "active"
		}
		out.State = r.state
		if err := p.engine.ConfigureApplicationClient(ctx, tx, r.id, active, nil); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE app_registration SET state=?,version=version+1 WHERE id=?", r.state, r.id[:])
	case "schedule_close":
		if r.closeAt.Valid || !r.expires.Valid || !in.CloseAt.After(r.now) || in.CloseAt.After(r.expires.Time) {
			return authenticator.ErrVersion
		}
		r.closeAt = sql.NullTime{Time: *in.CloseAt, Valid: true}
		_, err = tx.ExecContext(ctx, "UPDATE app_registration SET close_at=?,version=version+1 WHERE id=?", r.closeAt.Time, r.id[:])
	case "cancel_close":
		if !r.closeAt.Valid {
			return authenticator.ErrVersion
		}
		r.closeAt = sql.NullTime{}
		_, err = tx.ExecContext(ctx, "UPDATE app_registration SET close_at=NULL,version=version+1 WHERE id=?", r.id[:])
	case "close":
		out.State = "closed"
		return p.closeRegistration(ctx, tx, r, op)
	case "reissue_application":
		publish = false
		out.AppCredential = secret.Opaque()
		fp := p.keys.Make("application-credential", out.AppCredential)
		deadline := r.now.Add(time.Duration(r.ttl) * time.Second)
		if r.expires.Valid && r.expires.Time.After(deadline) {
			deadline = r.expires.Time
		}
		_, err = tx.ExecContext(ctx, `UPDATE app_registration SET credential_digest=?,fingerprint_version=?,credential_expires_at=?,
			credential_version=credential_version+1,version=version+1 WHERE id=?`, fp.Digest[:], fp.Version, deadline, r.id[:])
	case "reissue_oidc":
		out.OIDCSecret = secret.Opaque()
		if err := p.engine.ReissueApplicationClientSecret(ctx, tx, r.id, out.OIDCSecret); err != nil {
			return err
		}
		publish = false
		_, err = tx.ExecContext(ctx, "UPDATE app_registration SET version=version+1 WHERE id=?", r.id[:])
	default:
		return engine.ErrInput
	}
	if err != nil || !publish {
		return err
	}
	payload := delivery.Payload{Scope: "registration", State: r.state, Mode: "normal"}
	if r.closeAt.Valid {
		payload.CloseAt = &r.closeAt.Time
	}
	_, err = delivery.Publish(ctx, tx, op, r.id, "registration_changed", payload, false)
	return err
}

func (p *Service) closeRegistration(ctx context.Context, tx *sql.Tx, r registration, op uuid.UUID) error {
	if err := p.engine.ConfigureApplicationClient(ctx, tx, r.id, false, nil); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE app_registration SET state='closed',close_at=NULL,credential_digest=NULL,credential_expires_at=NULL,
		fingerprint_version=NULL,version=version+1 WHERE id=?`, r.id[:]); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE grant_source SET ended_at=UTC_TIMESTAMP(6) WHERE registration_id=? AND ended_at IS NULL", r.id[:]); err != nil {
		return err
	}
	allowed := false
	_, err := delivery.Publish(ctx, tx, op, r.id, "registration_changed",
		delivery.Payload{Scope: "registration", State: "closed", Mode: "instant", Eligibility: &allowed}, true)
	return err
}

func (p *Service) closeScheduled(ctx context.Context, tx *sql.Tx, r registration) error {
	if r.state == "closed" || !r.due() {
		return nil
	}
	op := uuid.New()
	if err := p.closeRegistration(ctx, tx, r, op); err != nil {
		return err
	}
	const action = "registration_close_due"
	if err := operation.RecordSystem(ctx, tx, action, operation.Result{
		ID: r.id, State: "closed", Version: strconv.FormatUint(r.version+1, 10), Operation: op,
	}); err != nil {
		return err
	}
	return operation.Audit(ctx, tx, uuid.Nil, r.base, uuid.Nil, r.id, op, action)
}

func (p *Service) closeIfDue(ctx context.Context, id uuid.UUID) error {
	var due bool
	err := p.db.QueryRowContext(ctx, `SELECT close_at IS NOT NULL AND close_at<=UTC_TIMESTAMP(6)
		FROM app_registration WHERE id=?`, id[:]).Scan(&due)
	if errors.Is(err, sql.ErrNoRows) {
		return authenticator.ErrMissing
	}
	if err != nil || !due {
		return err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := lockRegistration(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := p.closeScheduled(ctx, tx, r); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service) CloseDue(ctx context.Context) error {
	rows, err := p.db.QueryContext(ctx, `SELECT id FROM app_registration
		WHERE state IN ('active','paused','provisioning') AND close_at<=UTC_TIMESTAMP(6) ORDER BY close_at LIMIT 32`)
	if err != nil {
		return err
	}
	var due []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		due = append(due, id)
	}
	err = rows.Err()
	rows.Close()
	for _, id := range due {
		err = errors.Join(err, p.closeIfDue(ctx, id))
	}
	return err
}

func (p *Service) AdminConnection(ctx context.Context, a session.Actor, id uuid.UUID) (ConnectionStatus, error) {
	if !a.System {
		return ConnectionStatus{}, authenticator.ErrForbidden
	}
	if err := p.closeIfDue(ctx, id); err != nil {
		return ConnectionStatus{}, err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return ConnectionStatus{}, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return ConnectionStatus{}, err
	}
	r, err := lockRegistration(ctx, tx, id)
	if err != nil {
		return ConnectionStatus{}, err
	}
	result, err := connectionStatus(ctx, tx, r)
	if err != nil {
		return result, err
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, r.base, uuid.Nil, id, "read_delivery_progress"); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
