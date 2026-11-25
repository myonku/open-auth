package application

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/imageasset"
)

func branding(ctx context.Context, tx *sql.Tx, r registration) (operation.Branding, error) {
	out := operation.Branding{Name: r.name, Version: r.brandingVersion}
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM app_logo WHERE registration_id=?)", r.id[:]).Scan(&out.HasLogo)
	return out, err
}

func (p *Service) Branding(ctx context.Context, raw string) (operation.Branding, error) {
	return applicationCall(ctx, p, raw, "branding_read", func(tx *sql.Tx, r registration) (operation.Branding, error) {
		out, err := branding(ctx, tx, r)
		if err != nil {
			return out, err
		}
		return out, dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, "branding_read")
	})
}

func (p *Service) ChangeLogo(ctx context.Context, raw, key string, version uint64, img *imageasset.Image) (operation.Result, error) {
	match, err := findCredential(ctx, p.db, p.keys, raw)
	if err != nil {
		return operation.Result{}, p.auditApplicationError(ctx, uuid.Nil, "branding_write", err)
	}
	input := struct {
		Version uint64
		Media   string
		Digest  [32]byte
	}{Version: version}
	if img != nil {
		input.Media, input.Digest = img.MediaType, sha256.Sum256(img.Bytes)
	}
	var r registration
	out, err := p.operations.RunChecked(ctx, "app:"+match.Registration.String(), "branding_write", key, input,
		func(ctx context.Context, tx *sql.Tx) error {
			var err error
			r, err = p.authenticate(ctx, tx, raw)
			if err == nil && r.id != match.Registration {
				return authenticator.ErrAppCredential
			}
			return err
		}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
			b, err := branding(ctx, tx, r)
			if err != nil {
				return operation.Result{}, err
			}
			if b.Version != version {
				return operation.Result{}, authenticator.ErrPrecondition
			}
			if img != nil || b.HasLogo {
				if err := saveLogo(ctx, tx, r.id, img); err != nil {
					return operation.Result{}, err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE app_registration SET branding_version=branding_version+1 WHERE id=?", r.id[:]); err != nil {
					return operation.Result{}, err
				}
				b.Version++
				b.HasLogo = img != nil
			}
			return operation.Result{ID: r.id, State: "completed", Branding: &b},
				operation.Audit(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, op, "branding_write")
		})
	if err != nil {
		return out, p.auditApplicationError(ctx, match.Registration, "branding_write", err)
	}
	return out, nil
}

func saveLogo(ctx context.Context, tx *sql.Tx, id uuid.UUID, img *imageasset.Image) error {
	if img == nil {
		_, err := tx.ExecContext(ctx, "DELETE FROM app_logo WHERE registration_id=?", id[:])
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO app_logo (registration_id,media_type,image_bytes,width,height,updated_at)
		VALUES (?,?,?,?,?,UTC_TIMESTAMP(6)) AS uploaded ON DUPLICATE KEY UPDATE media_type=uploaded.media_type,
		image_bytes=uploaded.image_bytes,width=uploaded.width,height=uploaded.height,updated_at=uploaded.updated_at`,
		id[:], img.MediaType, img.Bytes, img.Width, img.Height)
	return err
}

func (p *Service) LoginLogo(ctx context.Context, interaction string) (imageasset.Image, error) {
	var img imageasset.Image
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return img, err
	}
	defer tx.Rollback()
	id, err := p.engine.InteractionRegistration(ctx, tx, interaction)
	if err != nil {
		return img, err
	}
	if id == uuid.Nil {
		return img, authenticator.ErrMissing
	}
	r, err := lockRegistration(ctx, tx, id)
	if err != nil {
		return img, err
	}
	if r.state != "active" || r.due() {
		return img, authenticator.ErrMissing
	}
	current, err := p.engine.InteractionRegistration(ctx, tx, interaction)
	if err != nil {
		return img, err
	}
	if current != id {
		return img, authenticator.ErrMissing
	}
	err = tx.QueryRowContext(ctx, `SELECT l.media_type,l.image_bytes FROM app_registration r JOIN app_logo l ON l.registration_id=r.id
		WHERE r.id=? AND r.state='active' AND (r.close_at IS NULL OR r.close_at>UTC_TIMESTAMP(6))`, id[:]).Scan(&img.MediaType, &img.Bytes)
	if err != nil {
		return img, operation.DomainError(err)
	}
	if err := dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, id, "branding_login"); err != nil {
		return img, err
	}
	return img, tx.Commit()
}

func (p *Service) ManagementLogo(ctx context.Context, a session.Actor, org, id uuid.UUID) (imageasset.Image, error) {
	var img imageasset.Image
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return img, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return img, err
	}
	if !a.System {
		if _, err := organization.ActiveDuty(ctx, tx, a.ID, org); err != nil {
			return img, err
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT l.media_type,l.image_bytes FROM app_registration r JOIN app_logo l ON l.registration_id=r.id
		WHERE r.id=? AND r.state<>'closed' AND (r.close_at IS NULL OR r.close_at>UTC_TIMESTAMP(6))
		AND (? OR EXISTS(SELECT 1 FROM grant_source g WHERE g.registration_id=r.id AND g.holder_org_id=? AND g.ended_at IS NULL))`,
		id[:], a.System, org[:]).Scan(&img.MediaType, &img.Bytes)
	if errors.Is(err, sql.ErrNoRows) {
		return img, authenticator.ErrMissing
	}
	if err != nil {
		return img, err
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, org, uuid.Nil, id, "branding_management"); err != nil {
		return img, err
	}
	return img, tx.Commit()
}
