package engine

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"unicode/utf8"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"open-auth/internal/dbx"
)

type FixtureClient struct {
	ID, Audience, Redirect, Secret string
	Registration                   uuid.UUID
}

// SeedFixture persists the engine-owned portion of the development fixture.
func (s *Service) SeedFixture(ctx context.Context, tx *sql.Tx, account uuid.UUID, password string, clients []FixtureClient) error {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 15 || utf8.RuneCountInString(password) > 128 {
		return errors.New("fixture password must have 15–128 characters")
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO engine_subject (account_id,issuer,subject) VALUES (?,?,?)`, account[:], s.issuer, account.String())
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO password_credential (account_id,password_hash,hash_version,updated_at)
		VALUES (?,?,1,UTC_TIMESTAMP(6))`, account[:], fixturePasswordHash(password))
	if err != nil {
		return err
	}
	// Parse from the validated public parameters to keep the fixture out of the
	// private signing interface and persist exactly the JWKS representation.
	jwk, err := json.Marshal(map[string]string{"kty": "RSA", "kid": s.public.kid, "alg": "RS256", "use": "sig", "n": s.public.modulus, "e": s.public.exponent})
	if err != nil {
		return err
	}
	var public jose.JSONWebKey
	if err := json.Unmarshal(jwk, &public); err != nil || !public.IsPublic() {
		return errors.New("invalid fixture public signing key")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO signing_key (kid,public_jwk,state,published_at) VALUES (?,?,'active',UTC_TIMESTAMP(6))`, s.public.kid, jwk)
	if err != nil {
		return err
	}
	for _, c := range clients {
		if len(c.Secret) < 32 || !validCallback(c.Redirect) {
			return errors.New("fixture client secret or redirect is invalid")
		}
		kind := "application"
		if c.Registration == uuid.Nil {
			kind = "platform"
		}
		fp := s.keys.Make("oidc-client", c.Secret)
		_, err = tx.ExecContext(ctx, `INSERT INTO oidc_client (id,audience,redirect_uri,registration_id,kind,config_version,
			secret_version,fingerprint_version,secret_digest,enabled) VALUES (?,?,?,?,?,1,1,?,?,1)`,
			c.ID, c.Audience, c.Redirect, dbx.NullableID(c.Registration), kind, fp.Version, fp.Digest[:])
		if err != nil {
			return err
		}
	}
	return nil
}
