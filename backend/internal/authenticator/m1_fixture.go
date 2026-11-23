package authenticator

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/config"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

const FixtureLogin = "m1-user"

type FixtureSecrets struct {
	Password, PlatformSecret, ASecret, BSecret, ACredential, BCredential string
}

// SeedFixture provisions one local account, one base, and two separate app
// registrations. It refuses to layer a second fixture over existing data.
func (g *Gate) SeedFixture(ctx context.Context, settings config.Settings, callbackOrigin string, secrets FixtureSecrets) error {
	if settings.Environment == "production" {
		return errors.New("M1 fixture provisioning is disabled in production")
	}
	unique := map[string]bool{secrets.Password: true}
	for _, secret := range []string{secrets.PlatformSecret, secrets.ASecret, secrets.BSecret, secrets.ACredential, secrets.BCredential} {
		if len(secret) < 32 || unique[secret] {
			return errors.New("each fixture client secret and application credential must be distinct and at least 32 bytes")
		}
		unique[secret] = true
	}
	tx, err := dbx.Begin(ctx, g.authority.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var populated bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM account)`).Scan(&populated); err != nil {
		return err
	}
	if populated {
		return errors.New("M1 fixture requires an empty account database")
	}
	base, account, member, appA, appB := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err = tx.ExecContext(ctx, `INSERT INTO organization (id,kind,name,state) VALUES (?,'base','M1 Validation','active')`, base[:])
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO account (id,home_base_id,login_name,display_name,state,created_at)
		VALUES (?,?,?,'M1 Validation User','active',UTC_TIMESTAMP(6))`, account[:], base[:], FixtureLogin)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO membership (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))`, member[:], account[:], base[:])
	if err != nil {
		return err
	}
	for _, app := range []struct {
		id              uuid.UUID
		key, credential string
	}{{appA, "m1-a", secrets.ACredential}, {appB, "m1-b", secrets.BCredential}} {
		fp := g.keys.Make("application-credential", app.credential)
		_, err := tx.ExecContext(ctx, `INSERT INTO app_registration (id,app_key,name,base_id,state,ttl_seconds,credential_version,
			credential_digest,fingerprint_version,credential_expires_at) VALUES (?,?,?,?,'active',86400,1,?,?,TIMESTAMPADD(HOUR,24,UTC_TIMESTAMP(6)))`,
			app.id[:], app.key, app.key, base[:], fp.Digest[:], fp.Version)
		if err != nil {
			return err
		}
		stream := uuid.New()
		if _, err := tx.ExecContext(ctx, `INSERT INTO delivery_progress (registration_id,stream_epoch) VALUES (?,?)`, app.id[:], stream[:]); err != nil {
			return err
		}
	}
	origin := strings.TrimRight(callbackOrigin, "/")
	clients := []engine.FixtureClient{
		{ID: settings.OIDC.PlatformClientID, Audience: settings.OIDC.PlatformAudience, Redirect: settings.OIDC.PlatformRedirect, Secret: secrets.PlatformSecret},
		{ID: "m1-a-client", Audience: "m1-a-api", Redirect: origin + "/callback/a", Secret: secrets.ASecret, Registration: appA},
		{ID: "m1-b-client", Audience: "m1-b-api", Redirect: origin + "/callback/b", Secret: secrets.BSecret, Registration: appB},
	}
	if err := g.engine.SeedFixture(ctx, tx, account, secrets.Password, clients); err != nil {
		return err
	}
	if err := dbx.Audit(ctx, tx, account, uuid.Nil, "seed_fixture", "success", "OK"); err != nil {
		return err
	}
	return tx.Commit()
}
