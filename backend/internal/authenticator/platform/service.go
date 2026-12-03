package platform

import (
	"context"
	"database/sql"

	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/credential"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/profile"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

// Service assembles the use cases of the identity platform.
type Service struct {
	db           *sql.DB
	engine       *engine.Service
	cipher       secret.PayloadCipher
	keys         secret.Fingerprints
	Sessions     *session.Service
	Credentials  *credential.Service
	Applications *application.Service
	Operations   *operation.Store
	Profiles     *profile.Service
}

func (p *Service) AuditResponse(ctx context.Context, action string, status int, code string) error {
	return dbx.AuditResponse(ctx, p.db, action, status, code)
}

func New(db *sql.DB, e *engine.Service, keys secret.Fingerprints, cipher secret.PayloadCipher, settings config.Settings, clientSecret string, avatars *profile.Avatars) *Service {
	operations := &operation.Store{DB: db}
	return &Service{
		db: db, engine: e, keys: keys, cipher: cipher, Operations: operations,
		Sessions:     session.New(db, e, keys, cipher, settings, clientSecret),
		Credentials:  credential.New(db, e, keys, cipher, operations, settings.SMTP.ActionOrigin),
		Applications: application.New(db, e, keys, cipher, operations, settings.Environment != "production"),
		Profiles:     profile.New(db, avatars, operations),
	}
}
