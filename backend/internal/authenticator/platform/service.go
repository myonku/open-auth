package platform

import (
	"database/sql"

	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/credential"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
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
}

func New(db *sql.DB, e *engine.Service, keys secret.Fingerprints, cipher secret.PayloadCipher, settings config.Settings, clientSecret string) *Service {
	operations := &operation.Store{DB: db}
	return &Service{
		db: db, engine: e, keys: keys, cipher: cipher, Operations: operations,
		Sessions:     session.New(db, e, keys, cipher, settings, clientSecret),
		Credentials:  credential.New(db, e, keys, cipher, operations, settings.SMTP.ActionOrigin),
		Applications: application.New(db, e, keys, operations),
	}
}
