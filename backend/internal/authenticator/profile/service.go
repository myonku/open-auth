package profile

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/directory"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
	"open-auth/internal/imageasset"
)

type Service struct {
	db         *sql.DB
	avatars    *Avatars
	operations *operation.Store
}

func New(db *sql.DB, avatars *Avatars, ops *operation.Store) *Service {
	return &Service{db: db, avatars: avatars, operations: ops}
}

type View struct {
	Display   string  `json:"display_name"`
	Phone     *string `json:"phone"`
	HasAvatar bool    `json:"has_avatar"`
	Version   uint64  `json:"version,string"`
}

func (p *Service) Read(ctx context.Context, a session.Actor) (View, error) {
	var out View
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, `SELECT a.display_name,a.phone,a.version,v.blob_id IS NOT NULL
		FROM account a LEFT JOIN avatar v ON v.account_id=a.id WHERE a.id=?`, a.ID[:]).Scan(&out.Display, &out.Phone, &out.Version, &out.HasAvatar)
	if err != nil {
		return out, err
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, uuid.Nil, a.ID, uuid.Nil, "profile_read"); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

type DisplayPatch struct {
	Display string `json:"display_name"`
	Version uint64 `json:"expected_version,string"`
}

func (p *Service) Name(ctx context.Context, a session.Actor, key string, in DisplayPatch) (operation.Result, error) {
	in.Display = strings.TrimSpace(in.Display)
	return p.update(ctx, a, key, "profile_display_name", in, in.Version, &in.Display, nil, false)
}

type ManagedDisplayPatch struct {
	DisplayPatch
	Reason string `json:"reason"`
}

func (p *Service) ManagedName(ctx context.Context, a session.Actor, id uuid.UUID, key string, in ManagedDisplayPatch) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg, audit.Subject = uuid.Nil, uuid.Nil, id
	if !a.System {
		return operation.Result{}, authenticator.ErrForbidden
	}
	in.Display = strings.TrimSpace(in.Display)
	if id == uuid.Nil || in.Version == 0 || !validDisplayName(in.Display) || !operation.ValidReason(in.Reason) {
		return operation.Result{}, engine.ErrInput
	}
	const action = "cross_base_display_name"
	input := struct {
		ID    uuid.UUID
		Patch ManagedDisplayPatch
	}{id, in}
	return p.operations.RunChecked(ctx, a.ID.String(), action, key, input, func(ctx context.Context, tx *sql.Tx) error {
		if err := account.LockAll(ctx, tx, a.ID, id); err != nil {
			return err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return err
		}
		var kind string
		if err := tx.QueryRowContext(ctx, "SELECT kind FROM account WHERE id=?", id[:]).Scan(&kind); err != nil {
			return err
		}
		if kind != account.CrossBase {
			return authenticator.ErrForbidden
		}
		return nil
	}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		if err := updateFields(ctx, tx, op, id, in.Version, &in.Display, nil, false); err != nil {
			return operation.Result{}, err
		}
		return result(id, in.Version+1), operation.Audit(ctx, tx, a.ID, uuid.Nil, id, uuid.Nil, op, action, in.Reason)
	})
}

type PhonePatch struct {
	Phone   *string `json:"phone"`
	Version uint64  `json:"expected_version,string"`
}

func (p *Service) Phone(ctx context.Context, a session.Actor, key string, in PhonePatch) (operation.Result, error) {
	in.Phone = cleanPhone(in.Phone)
	return p.update(ctx, a, key, "profile_phone", in, in.Version, nil, in.Phone, true)
}

func (p *Service) Legacy(ctx context.Context, a session.Actor, key, display, phone string, version uint64) (operation.Result, error) {
	return p.update(ctx, a, key, "update_profile", struct {
		Display, Phone string
		Version        uint64
	}{display, phone, version}, version, &display, cleanPhone(&phone), true)
}

func cleanPhone(raw *string) *string {
	if raw == nil {
		return nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" {
		return nil
	}
	return &value
}

func validDisplayName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 160
}

func (p *Service) update(ctx context.Context, a session.Actor, key, action string, input any, version uint64, name, phone *string, changePhone bool) (operation.Result, error) {
	if version == 0 || name != nil && !validDisplayName(*name) ||
		phone != nil && utf8.RuneCountInString(*phone) > 32 {
		return operation.Result{}, engine.ErrInput
	}
	return p.operations.RunChecked(ctx, a.ID.String(), action, key, input,
		func(ctx context.Context, tx *sql.Tx) error { return session.LockActor(ctx, tx, a) },
		func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
			if err := updateFields(ctx, tx, op, a.ID, version, name, phone, changePhone); err != nil {
				return operation.Result{}, err
			}
			return result(a.ID, version+1), operation.Audit(ctx, tx, a.ID, uuid.Nil, a.ID, uuid.Nil, op, action)
		})
}

func updateFields(ctx context.Context, tx *sql.Tx, op, id uuid.UUID, version uint64, name, phone *string, changePhone bool) error {
	var previous string
	if err := checkVersion(ctx, tx, id, version, &previous); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE account SET display_name=COALESCE(?,display_name),
		phone=IF(?,?,phone),version=version+1 WHERE id=?`, name, changePhone, phone, id[:]); err != nil {
		return err
	}
	if name != nil && *name != previous {
		if err := publishDisplay(ctx, tx, op, id, *name); err != nil {
			return err
		}
		return directory.Publish(ctx, tx, op, uuid.Nil, directory.AffectedPerson{ID: id})
	}
	return nil
}

func publishDisplay(ctx context.Context, tx *sql.Tx, op, account uuid.UUID, name string) error {
	rows, err := tx.QueryContext(ctx, `SELECT r.id FROM app_registration r WHERE r.state IN ('active','paused')
		AND r.sync_display_name AND (r.close_at IS NULL OR r.close_at>UTC_TIMESTAMP(6))
		AND EXISTS(SELECT 1 FROM app_subject s WHERE s.registration_id=r.id AND s.account_id=? AND s.first_admitted_at IS NOT NULL)
		ORDER BY r.id FOR UPDATE`, account[:])
	if err != nil {
		return err
	}
	var regs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		regs = append(regs, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range regs {
		var subject string
		if err := tx.QueryRowContext(ctx, "SELECT external_subject FROM app_subject WHERE registration_id=? AND account_id=?", id[:], account[:]).Scan(&subject); err != nil {
			return err
		}
		_, err := delivery.Publish(ctx, tx, op, id, "display_name_changed", delivery.Payload{Scope: "subject", Subject: subject, DisplayName: name}, false)
		if err != nil {
			return err
		}
	}
	return nil
}

func checkVersion(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id uuid.UUID, expected uint64, name *string) error {
	var got uint64
	if err := q.QueryRowContext(ctx, "SELECT version,display_name FROM account WHERE id=?", id[:]).Scan(&got, name); err != nil {
		return err
	}
	if got != expected {
		return authenticator.ErrVersion
	}
	return nil
}

func result(id uuid.UUID, version uint64) operation.Result {
	return operation.Result{ID: id, State: "completed", Version: strconv.FormatUint(version, 10)}
}

func (p *Service) Avatar(ctx context.Context, a session.Actor) (imageasset.Image, string, error) {
	var id uuid.UUID
	err := p.db.QueryRowContext(ctx, "SELECT blob_id FROM avatar WHERE account_id=?", a.ID[:]).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return imageasset.Image{}, "", err
	}
	var img imageasset.Image
	state := "default"
	if id != uuid.Nil {
		img, state = p.avatars.read(ctx, id, a.ID)
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return img, state, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return img, state, err
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, uuid.Nil, a.ID, uuid.Nil, "avatar_"+state); err != nil {
		return img, state, err
	}
	return img, state, tx.Commit()
}

func (p *Service) SetAvatar(ctx context.Context, a session.Actor, key string, version uint64, img *imageasset.Image) (operation.Result, error) {
	if version == 0 {
		return operation.Result{}, engine.ErrInput
	}
	input := struct {
		Version uint64
		Media   string
		Digest  [32]byte
	}{Version: version}
	const action = "profile_avatar"
	var blob uuid.UUID
	if img != nil {
		input.Media, input.Digest = img.MediaType, sha256.Sum256(img.Bytes)
		exists, err := p.operations.HasReceipt(ctx, a.ID.String(), action, key, input)
		if err != nil {
			return operation.Result{}, err
		}
		if !exists {
			var previous string
			if err := checkVersion(ctx, p.db, a.ID, version, &previous); err != nil {
				// Another identical upload may have committed since we checked the receipt.
				exists, lookupErr := p.operations.HasReceipt(ctx, a.ID.String(), action, key, input)
				if lookupErr != nil {
					return operation.Result{}, lookupErr
				}
				if !exists {
					return operation.Result{}, err
				}
			} else {
				blob = uuid.New()
				if err := p.avatars.write(ctx, p.db, blob, a.ID, *img); err != nil {
					return operation.Result{}, errors.New("avatar storage unavailable")
				}
			}
		}
	}
	return p.operations.RunChecked(ctx, a.ID.String(), action, key, input,
		func(ctx context.Context, tx *sql.Tx) error { return session.LockActor(ctx, tx, a) },
		func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
			var previous string
			if err := checkVersion(ctx, tx, a.ID, version, &previous); err != nil {
				return operation.Result{}, err
			}
			if img != nil && blob == uuid.Nil {
				return operation.Result{}, errors.New("avatar upload receipt unavailable")
			}
			var old uuid.UUID
			err := tx.QueryRowContext(ctx, "SELECT blob_id FROM avatar WHERE account_id=?", a.ID[:]).Scan(&old)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return operation.Result{}, err
			}
			if old != blob {
				_, err = tx.ExecContext(ctx, `INSERT INTO avatar(account_id,blob_id,version,updated_at) VALUES (?,?,1,UTC_TIMESTAMP(6))
					ON DUPLICATE KEY UPDATE blob_id=?,version=version+1,updated_at=UTC_TIMESTAMP(6)`, a.ID[:], dbx.NullableID(blob), dbx.NullableID(blob))
				if err != nil {
					return operation.Result{}, err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE account SET version=version+1 WHERE id=?", a.ID[:]); err != nil {
					return operation.Result{}, err
				}
				version++
			}
			return result(a.ID, version), operation.Audit(ctx, tx, a.ID, uuid.Nil, a.ID, uuid.Nil, op, action)
		})
}
