package engine

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"net/url"
	"open-auth/internal/engine/internal/fositeadapter"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"
	"github.com/ory/fosite/handler/oauth2"
	"github.com/ory/fosite/handler/pkce"

	"open-auth/internal/dbx"
)

type material struct {
	id, sid, family           uuid.UUID
	clientID, redirect, nonce string
	version                   uint64
	challenge                 []byte
	deadline                  time.Time
	consumed, familyEnded     sql.NullTime
}

func (s *Service) material(ctx context.Context, tx *sql.Tx, raw ExchangeRequest) (material, string, error) {
	var m material
	var signature, purpose string
	var query string
	var destinations []any
	switch raw.Kind {
	case AuthorizationCode:
		signature, purpose = s.opaque.AuthorizeCodeSignature(ctx, raw.Code), "code-index"
		query = `SELECT c.id,c.sid,r.client_id,r.client_config_version,r.redirect_uri,r.nonce,r.pkce_s256,c.expires_at,c.consumed_at
			FROM authorization_code c JOIN oidc_authorization_request r ON r.id=c.request_id
			WHERE c.fingerprint_version=? AND c.digest=?`
		destinations = []any{&m.id, &m.sid, &m.clientID, &m.version, &m.redirect, &m.nonce, &m.challenge, &m.deadline, &m.consumed}
	case RefreshToken:
		signature, purpose = s.opaque.RefreshTokenSignature(ctx, raw.RefreshToken), "refresh-index"
		query = `SELECT t.id,f.sid,f.client_id,f.client_config_version,f.expires_at,t.consumed_at,f.id,f.ended_at
			FROM refresh_token t JOIN refresh_family f ON f.id=t.family_id
			WHERE t.fingerprint_version=? AND t.digest=?`
		destinations = []any{&m.id, &m.sid, &m.clientID, &m.version, &m.deadline, &m.consumed, &m.family, &m.familyEnded}
	default:
		return m, "", ErrInput
	}
	if signature == "" {
		return m, "", ErrGrant
	}
	for _, index := range s.keys.Candidates(purpose, signature) {
		err := tx.QueryRowContext(ctx, query, index.Version, index.Digest[:]).Scan(destinations...)
		if !errors.Is(err, sql.ErrNoRows) {
			return m, signature, err
		}
	}
	return m, "", ErrGrant
}

func (m material) request(c client, state sessionState) fosite.Requester {
	request := fosite.NewRequest()
	request.ID = m.id.String()
	request.Client = c.protocolClient()
	request.RequestedScope, request.GrantedScope = fosite.Arguments{"openid"}, fosite.Arguments{"openid"}
	request.RequestedAudience, request.GrantedAudience = fosite.Arguments{c.audience}, fosite.Arguments{c.audience}
	request.Form = url.Values{"redirect_uri": {m.redirect}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(m.challenge)}}
	request.Session = &fosite.DefaultSession{Subject: state.subject}
	request.Session.SetExpiresAt(fosite.AuthorizeCode, m.deadline)
	request.Session.SetExpiresAt(fosite.RefreshToken, m.deadline)
	return request
}

func (s *Service) PrepareExchange(ctx context.Context, raw ExchangeRequest) (PreparedExchange, error) {
	_, prepared, err := s.exchange(ctx, raw, nil)
	return prepared, err
}

func (s *Service) Exchange(ctx context.Context, raw ExchangeRequest, prepared PreparedExchange) (ExchangeResult, error) {
	result, _, err := s.exchange(ctx, raw, &prepared)
	return result, err
}

func (s *Service) exchange(ctx context.Context, raw ExchangeRequest, prepared *PreparedExchange) (ExchangeResult, PreparedExchange, error) {
	var result ExchangeResult
	var next PreparedExchange
	binding := exchangeBinding(raw)
	if prepared != nil && (!prepared.ExpiresAt.After(time.Now()) || !hmac.Equal(prepared.requestBinding[:], binding[:])) {
		return result, next, ErrGrant
	}
	tx, err := dbx.Begin(ctx, s.db)
	if err != nil {
		return result, next, err
	}
	defer tx.Rollback()
	c, err := s.authenticateClient(raw, tx.QueryRowContext(ctx, clientQuery, raw.ClientID))
	if err != nil {
		return result, next, err
	}
	m, signature, err := s.material(ctx, tx, raw)
	if err != nil {
		return result, next, err
	}
	if m.clientID != c.id {
		return result, next, ErrGrant
	}
	state, err := readSession(tx.QueryRowContext(ctx, sessionQuery+"s.sid=?", s.issuer, m.sid[:]))
	if err != nil {
		return result, next, err
	}
	epoch, active, err := s.authority.LockAccount(ctx, tx, state.account)
	if err != nil {
		return result, next, err
	}
	if c.registration != uuid.Nil {
		if err := s.authority.LockRegistration(ctx, tx, c.registration); err != nil {
			return result, next, err
		}
	}
	locked, err := s.authenticateClient(raw, tx.QueryRowContext(ctx, clientQuery+" FOR UPDATE", raw.ClientID))
	if err != nil {
		return result, next, err
	}
	if c.registration != locked.registration || c.version != locked.version {
		return result, next, ErrGrant
	}
	c = locked
	m, signature, err = s.material(ctx, tx, raw)
	if err != nil {
		return result, next, err
	}
	state, err = readSession(tx.QueryRowContext(ctx, sessionQuery+"s.sid=?", s.issuer, m.sid[:]))
	if err != nil {
		return result, next, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if m.clientID != c.id || !m.deadline.After(now) || m.familyEnded.Valid {
		return result, next, ErrGrant
	}
	input := m.request(c, state)
	if raw.Kind == RefreshToken && m.consumed.Valid {
		if err := s.opaque.ValidateRefreshToken(ctx, input, raw.RefreshToken); err != nil {
			return result, next, ErrGrant
		}
		if err := s.replay(ctx, tx, m, state, c, now); err != nil {
			return result, next, err
		}
		return result, next, ErrGrant
	}
	if !active || m.consumed.Valid || m.version != c.version {
		return result, next, ErrGrant
	}
	if err := s.currentSession(ctx, tx, state, epoch, now); err != nil {
		return result, next, err
	}
	store := fositeadapter.New(input, signature, raw.Kind == RefreshToken)
	access := accessStrategy{service: s}
	request := protocolRequest(raw, c)
	var handler fosite.TokenEndpointHandler
	if raw.Kind == AuthorizationCode {
		handler = &oauth2.AuthorizeExplicitGrantHandler{CoreStorage: store, TokenRevocationStorage: store,
			AuthorizeCodeStrategy: s.opaque, RefreshTokenStrategy: s.opaque, AccessTokenStrategy: &access, Config: s.protocol}
	} else {
		handler = &oauth2.RefreshTokenGrantHandler{TokenRevocationStorage: store,
			RefreshTokenStrategy: s.opaque, AccessTokenStrategy: &access, Config: s.protocol}
	}
	if err := handler.HandleTokenEndpointRequest(ctx, request); err != nil {
		return result, next, ErrGrant
	}
	if raw.Kind == AuthorizationCode {
		check := pkce.Handler{Storage: store, AuthorizeCodeStrategy: s.opaque, Config: s.protocol}
		if err := check.HandleTokenEndpointRequest(ctx, request); err != nil {
			return result, next, ErrGrant
		}
	}
	if prepared == nil {
		next = PreparedExchange{ClientID: c.id, ClientConfigVersion: c.version, SessionID: state.id.String(),
			ExpiresAt: now.Add(30 * time.Second), requestBinding: binding}
		if raw.Kind == RefreshToken {
			next.RefreshFamilyID, next.RefreshID = m.family.String(), m.id.String()
		}
		return result, next, tx.Commit()
	}
	if prepared.ClientConfigVersion != c.version || prepared.SessionID != state.id.String() {
		return result, next, ErrGrant
	}
	now = time.Now().UTC().Truncate(time.Microsecond)
	if !m.deadline.After(now) || !state.expiresAt.After(now.Add(time.Second)) {
		return result, next, ErrGrant
	}
	if err := s.signing.Check(ctx, tx); err != nil {
		return result, next, err
	}
	access.claims = makeTokenClaims(s.issuer, c, state, now)
	if s.signing.Expiration().Before(access.claims.ExpiresAt()) {
		return result, next, errors.New("signing key expires before the new access token")
	}
	response := fosite.NewAccessResponse()
	if err := handler.PopulateTokenEndpointResponse(ctx, request, response); err != nil {
		return result, next, errors.New("OIDC token response failed")
	}
	result, err = s.saveIssuance(ctx, tx, now, c, state, m, store, response, access.claims)
	if err != nil {
		return ExchangeResult{}, next, err
	}
	if err := tx.Commit(); err != nil {
		return ExchangeResult{}, next, err
	}
	return result, next, nil
}

func exchangeBinding(raw ExchangeRequest) [32]byte {
	data, _ := json.Marshal(raw)
	defer clear(data)
	return sha256.Sum256(data)
}

func (s *Service) replay(ctx context.Context, tx *sql.Tx, m material, state sessionState, c client, now time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE refresh_family SET ended_at=?,end_reason='replay' WHERE id=? AND ended_at IS NULL`, now, m.family[:])
	if err != nil {
		return err
	}
	if err := dbx.Audit(ctx, tx, state.account, c.registration, "refresh_replay", "denied", "INVALID_GRANT"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) saveIssuance(ctx context.Context, tx *sql.Tx, now time.Time, c client, state sessionState, m material,
	store *fositeadapter.Store, response *fosite.AccessResponse, claims tokenClaims) (ExchangeResult, error) {
	var result ExchangeResult
	refresh, _ := response.GetExtra("refresh_token").(string)
	accessSignature, refreshSignature, consumed := store.Signatures()
	if !consumed || refresh == "" || refreshSignature == "" || accessSignature == "" {
		return result, errors.New("incomplete Fosite issuance")
	}
	var code, previous uuid.UUID
	family := m.family
	var err error
	if !store.IsRefresh() {
		code, family = m.id, uuid.New()
		if err := consume(ctx, tx, `UPDATE authorization_code SET consumed_at=? WHERE id=? AND consumed_at IS NULL`, now, code); err != nil {
			return result, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO refresh_family (id,sid,client_id,client_config_version,created_at,expires_at)
			VALUES (?,?,?,?,?,?)`, family[:], state.id[:], c.id, c.version, now, state.expiresAt)
	} else {
		previous = m.id
		err = consume(ctx, tx, `UPDATE refresh_token SET consumed_at=? WHERE id=? AND consumed_at IS NULL`, now, previous)
	}
	if err != nil {
		return result, err
	}
	refreshID := uuid.New()
	refreshFP := s.keys.Make("refresh-index", refreshSignature)
	_, err = tx.ExecContext(ctx, `INSERT INTO refresh_token (id,family_id,predecessor_id,fingerprint_version,digest,created_at)
		VALUES (?,?,?,?,?,?)`, refreshID[:], family[:], dbx.NullableID(previous), refreshFP.Version, refreshFP.Digest[:], now)
	if err != nil {
		return result, err
	}
	access := response.GetAccessToken()
	var idToken string
	var idDigest []byte
	if code != uuid.Nil {
		idClaims := claims
		idClaims.Kind, idClaims.Audience, idClaims.Nonce = "id", []string{c.id}, m.nonce
		hash := sha256.Sum256([]byte(access))
		idClaims.AccessHash = base64.RawURLEncoding.EncodeToString(hash[:16])
		idToken, err = s.sign(idClaims)
		if err != nil {
			return result, err
		}
		idFP := s.keys.Make("issued-id", idToken)
		idDigest = idFP.Digest[:]
	}
	id := uuid.New()
	jti, err := uuid.Parse(claims.ID)
	if err != nil {
		return result, err
	}
	accessFP := s.keys.Make("issued-access", access)
	_, err = tx.ExecContext(ctx, `INSERT INTO token_issuance
		(id,client_id,client_config_version,sid,kid,code_id,previous_refresh_id,refresh_id,access_jti,fingerprint_version,
		 access_digest,id_token_digest,issued_at,expires_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id[:], c.id, c.version, state.id[:], s.signing.ID(), dbx.NullableID(code), dbx.NullableID(previous), refreshID[:],
		jti[:], accessFP.Version, accessFP.Digest[:], idDigest, now, claims.ExpiresAt())
	if err != nil {
		return result, err
	}
	if err := dbx.Audit(ctx, tx, state.account, c.registration, "exchange", "success", "OK"); err != nil {
		return result, err
	}
	result.Tokens = TokenResponse{AccessToken: access, IDToken: idToken, RefreshToken: refresh,
		TokenType: "Bearer", Scope: "openid", ExpiresIn: int(claims.ExpiresAt().Sub(now) / time.Second)}
	result.Issuance, err = s.readIssuance(ctx, tx, id)
	return result, err
}

func consume(ctx context.Context, tx *sql.Tx, query string, at time.Time, id uuid.UUID) error {
	r, err := tx.ExecContext(ctx, query, at, id[:])
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrGrant
	}
	return nil
}

type accessStrategy struct {
	service *Service
	claims  tokenClaims
}

func (a *accessStrategy) GenerateAccessToken(ctx context.Context, _ fosite.Requester) (string, string, error) {
	value, err := a.service.sign(a.claims)
	return value, a.AccessTokenSignature(ctx, value), err
}

func (*accessStrategy) AccessTokenSignature(_ context.Context, value string) string {
	_, signature, _ := strings.Cut(value, ".")
	_, signature, _ = strings.Cut(signature, ".")
	return signature
}

func (*accessStrategy) ValidateAccessToken(context.Context, fosite.Requester, string) error {
	return fosite.ErrServerError // Access tokens are verified by the platform's binding path.
}

func protocolRequest(raw ExchangeRequest, c client) *fosite.AccessRequest {
	request := fosite.NewAccessRequest(&fosite.DefaultSession{})
	request.Client = c.protocolClient()
	request.GrantTypes = fosite.Arguments{string(raw.Kind)}
	request.Form = url.Values{
		"code": {raw.Code}, "redirect_uri": {raw.RedirectURI}, "code_verifier": {raw.CodeVerifier},
		"refresh_token": {raw.RefreshToken},
	}
	return request
}
