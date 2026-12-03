package session

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"regexp"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type Service struct {
	db           *sql.DB
	engine       *engine.Service
	keys         secret.Fingerprints
	cipher       secret.PayloadCipher
	settings     config.Settings
	clientSecret string
}

func New(db *sql.DB, e *engine.Service, keys secret.Fingerprints, cipher secret.PayloadCipher, settings config.Settings, clientSecret string) *Service {
	return &Service{db: db, engine: e, keys: keys, cipher: cipher, settings: settings, clientSecret: clientSecret}
}

var loginName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func (p *Service) Initialize(ctx context.Context, version uint64, login, alias, password string) error {
	if version == 0 || !loginName.MatchString(login) || len(p.clientSecret) < 32 {
		return engine.ErrInput
	}
	alias, err := account.NormalizeAlias(alias)
	if err != nil || alias == login {
		return engine.ErrInput
	}
	prepared, err := p.engine.PreparePassword(ctx, password)
	if err != nil {
		return err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var generation, prev uint64
	var id uuid.UUID
	var digest []byte
	if err := tx.QueryRowContext(ctx, "SELECT generation FROM recovery_state WHERE singleton=1 FOR UPDATE").Scan(&generation); err != nil {
		return err
	}
	configParts := []string{login, password}
	if alias != "" {
		configParts = append(configParts, alias)
	}
	adminConfig, err := json.Marshal(configParts)
	if err != nil {
		return err
	}
	defer clear(adminConfig)
	err = tx.QueryRowContext(ctx, "SELECT account_id,config_version,config_digest FROM system_admin WHERE singleton=1 FOR UPDATE").Scan(&id, &prev, &digest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if prev > version {
		return authenticator.ErrConflict
	}
	cfg := p.keys.Make("administrator-config", string(adminConfig))
	if prev == version {
		same := false
		for _, fp := range p.keys.Candidates("administrator-config", string(adminConfig)) {
			same = same || p.keys.Matches(fp.Version, digest, "administrator-config", string(adminConfig))
		}
		if !same {
			return authenticator.ErrConflict
		}
	}
	c := p.settings.OIDC
	if prev == 0 {
		id = uuid.New()
		if _, err := tx.ExecContext(ctx, `INSERT INTO account (id,login_name,display_name,state,created_at)
			VALUES (?,?,'系统管理员','active',UTC_TIMESTAMP(6))`, id[:], login); err != nil {
			return operation.DomainError(err)
		}
		if err := p.engine.ProvisionSubject(ctx, tx, id); err != nil {
			return err
		}
		if err := p.engine.InitializeSigning(ctx, tx); err != nil {
			return err
		}
		if err := p.engine.ProvisionClient(ctx, tx, c.PlatformClientID, c.PlatformAudience, c.PlatformRedirect, p.clientSecret, uuid.Nil); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO system_admin VALUES (1,?,?,?)", id[:], version, cfg.Digest[:]); err != nil {
			return err
		}
	} else {
		if err := account.Lock(ctx, tx, id); err != nil {
			return err
		}
		if err := p.engine.CheckPlatform(ctx, tx, c.PlatformClientID, c.PlatformAudience, c.PlatformRedirect, p.clientSecret); err != nil {
			return err
		}
		if prev == version {
			return tx.Commit()
		}
		if err := account.SetAlias(ctx, tx, id, ""); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account SET login_name=? WHERE id=?", login, id[:]); err != nil {
			return operation.DomainError(err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE system_admin SET config_version=?,config_digest=? WHERE singleton=1", version, cfg.Digest[:]); err != nil {
			return err
		}
	}
	if alias != "" {
		if err := account.SetAlias(ctx, tx, id, alias); err != nil {
			return operation.DomainError(err)
		}
	}
	if err := p.engine.SetPassword(ctx, tx, id, prepared); err != nil {
		return err
	}
	if err := account.InvalidateCredentials(ctx, tx, id); err != nil {
		return err
	}
	if err := dbx.Audit(ctx, tx, id, uuid.Nil, "system_admin_config", "success", "OK"); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service) CheckReady(ctx context.Context) error {
	if err := checkAdministrator(ctx, p.db); err != nil {
		return err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c := p.settings.OIDC
	if err := p.engine.CheckPlatform(ctx, tx, c.PlatformClientID, c.PlatformAudience, c.PlatformRedirect, p.clientSecret); err != nil {
		return errors.New("platform OIDC client unavailable")
	}
	return tx.Commit()
}

// checkAdministrator requires an active system administrator.
func checkAdministrator(ctx context.Context, db *sql.DB) error {
	const query = `SELECT a.id FROM system_admin AS s JOIN account AS a ON a.id = s.account_id
		WHERE s.singleton = 1 AND a.state = 'active' AND a.frozen = 0`
	var accountID []byte
	if err := db.QueryRowContext(ctx, query).Scan(&accountID); err != nil {
		return errors.New("system administrator is unavailable")
	}
	return nil
}
