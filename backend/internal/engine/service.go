package engine

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/ory/fosite"
	"github.com/ory/fosite/handler/oauth2"
	"github.com/ory/fosite/token/hmac"

	"open-auth/internal/config"
)

var (
	ErrGrant  = errors.New("invalid_grant")
	ErrClient = errors.New("invalid_client")
	ErrInput  = errors.New("invalid_request")
	ErrLogin  = errors.New("login_required")
)

// AccountAuthority reads platform-owned facts in the caller's transaction.
type AccountAuthority interface {
	FindLogin(context.Context, string) (uuid.UUID, error)
	CheckLogin(context.Context, *sql.Tx, string, uuid.UUID) error
	LockAccount(context.Context, *sql.Tx, uuid.UUID) (uint64, bool, error)
	LockRegistration(context.Context, *sql.Tx, uuid.UUID) error
}

type Service struct {
	db        *sql.DB
	authority AccountAuthority
	issuer    string
	keys      config.Fingerprints
	public    SigningReadiness
	signer    jose.Signer
	protocol  *fosite.Config
	opaque    *oauth2.HMACSHAStrategy
	hashSlots chan struct{}
}

func (s *Service) CheckSigningReadiness(ctx context.Context) error {
	return s.public.Check(ctx, s.db, true)
}

func NewService(db *sql.DB, authority AccountAuthority, c config.Settings, keys config.Fingerprints) (*Service, error) {
	public, private, err := readSigningKey(c.OIDC.SigningKeyringRef)
	if err != nil {
		return nil, err
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: private},
		(&jose.SignerOptions{}).WithHeader("kid", public.kid))
	if err != nil {
		return nil, err
	}
	active := keys.Make("fosite-opaque", "")
	var previous [][]byte
	for _, candidate := range keys.Candidates("fosite-opaque", "") {
		if candidate.Version != active.Version {
			previous = append(previous, candidate.Digest[:])
		}
	}
	settings := &fosite.Config{
		GlobalSecret: active.Digest[:], RotatedGlobalSecrets: previous,
		AuthorizeCodeLifespan: time.Minute, AccessTokenLifespan: 5 * time.Minute,
		RefreshTokenLifespan: -1, RefreshTokenScopes: []string{"openid"}, EnforcePKCE: true,
		ScopeStrategy: fosite.ExactScopeStrategy,
	}
	return &Service{db: db, authority: authority, issuer: c.OIDC.Issuer, keys: keys, public: public,
		signer: signer, protocol: settings, opaque: oauth2.NewHMACSHAStrategy(&hmac.HMACStrategy{Config: settings}, settings),
		hashSlots: make(chan struct{}, 4)}, nil
}

type client struct {
	id, audience, redirect string
	registration           uuid.UUID
	version                uint64
	fingerprintVersion     uint16
	secret                 []byte
}

type scanner interface{ Scan(...any) error }

func scanClient(row scanner) (client, error) {
	var c client
	err := row.Scan(&c.id, &c.audience, &c.redirect, &c.registration, &c.version, &c.fingerprintVersion, &c.secret)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrClient
	}
	return c, err
}

const clientQuery = `SELECT id,audience,redirect_uri,registration_id,config_version,fingerprint_version,secret_digest
	FROM oidc_client WHERE id=? AND enabled=1`

func (c client) protocolClient() *fosite.DefaultClient {
	return &fosite.DefaultClient{ID: c.id, Audience: []string{c.audience}, RedirectURIs: []string{c.redirect},
		Scopes: []string{"openid"}, ResponseTypes: []string{"code"}, GrantTypes: []string{"authorization_code", "refresh_token"}}
}

func (s *Service) authenticateClient(r ExchangeRequest, row scanner) (client, error) {
	c, err := scanClient(row)
	if err != nil {
		return c, err
	}
	if r.ClientSecret == "" || !s.keys.Matches(c.fingerprintVersion, c.secret, "oidc-client", r.ClientSecret) {
		return c, ErrClient
	}
	return c, nil
}

type sessionState struct {
	id, account                uuid.UUID
	subject                    string
	authEpoch, credentialEpoch uint64
	generation                 uint64
	authenticatedAt, expiresAt time.Time
	ended                      sql.NullTime
}

const sessionQuery = `SELECT s.sid,s.account_id,e.subject,s.auth_epoch,s.credential_epoch,s.recovery_generation,
	s.authenticated_at,s.expires_at,s.ended_at FROM sso_session s JOIN engine_subject e ON e.account_id=s.account_id
	WHERE e.issuer=? AND `

func readSession(row scanner) (sessionState, error) {
	var state sessionState
	err := row.Scan(&state.id, &state.account, &state.subject, &state.authEpoch, &state.credentialEpoch,
		&state.generation, &state.authenticatedAt, &state.expiresAt, &state.ended)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrGrant
	}
	return state, err
}

func (s *Service) currentSession(ctx context.Context, tx *sql.Tx, session sessionState, epoch uint64, now time.Time) error {
	var credential, generation uint64
	err := tx.QueryRowContext(ctx, `SELECT e.credential_epoch,r.generation FROM engine_subject e
		JOIN recovery_state r ON r.singleton=1 WHERE e.account_id=? AND e.issuer=?`, session.account[:], s.issuer).Scan(&credential, &generation)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil || session.ended.Valid || !session.expiresAt.After(now) || session.authEpoch != epoch ||
		session.credentialEpoch != credential || session.generation != generation {
		return ErrGrant
	}
	return nil
}
