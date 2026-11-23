package engine

import (
	"context"
	"net/url"

	"github.com/ory/fosite"
	"github.com/ory/fosite/handler/oauth2"
	"github.com/ory/fosite/handler/pkce"
)

// exchangeStore hydrates Fosite from rows loaded under the account lock. Its
// writes are collected for the outer transaction, which also writes the signed
// issuance record and audit before committing. Fosite sees no shorter transaction.
type exchangeStore struct {
	input            fosite.Requester
	inputSignature   string
	kind             GrantKind
	consume          bool
	accessSignature  string
	refreshSignature string
}

var (
	_ oauth2.CoreStorage            = (*exchangeStore)(nil)
	_ oauth2.TokenRevocationStorage = (*exchangeStore)(nil)
	_ pkce.PKCERequestStorage       = (*exchangeStore)(nil)
)

func (s *exchangeStore) GetAuthorizeCodeSession(_ context.Context, signature string, _ fosite.Session) (fosite.Requester, error) {
	if s.kind != AuthorizationCode || signature != s.inputSignature {
		return nil, fosite.ErrNotFound
	}
	return s.input, nil
}

func (s *exchangeStore) InvalidateAuthorizeCodeSession(_ context.Context, signature string) error {
	if s.kind != AuthorizationCode || signature != s.inputSignature || s.consume {
		return fosite.ErrNotFound
	}
	s.consume = true
	return nil
}

func (s *exchangeStore) GetRefreshTokenSession(_ context.Context, signature string, _ fosite.Session) (fosite.Requester, error) {
	if s.kind != RefreshToken || signature != s.inputSignature {
		return nil, fosite.ErrNotFound
	}
	return s.input, nil
}

func (s *exchangeStore) RotateRefreshToken(_ context.Context, requestID, signature string) error {
	if s.kind != RefreshToken || signature != s.inputSignature || requestID != s.input.GetID() || s.consume {
		return fosite.ErrNotFound
	}
	s.consume = true
	return nil
}

func (s *exchangeStore) CreateAccessTokenSession(_ context.Context, signature string, _ fosite.Requester) error {
	if !s.consume || signature == "" || s.accessSignature != "" {
		return fosite.ErrServerError
	}
	s.accessSignature = signature
	return nil
}

func (s *exchangeStore) CreateRefreshTokenSession(_ context.Context, signature, access string, _ fosite.Requester) error {
	if s.accessSignature == "" || access != s.accessSignature || signature == "" || s.refreshSignature != "" {
		return fosite.ErrServerError
	}
	s.refreshSignature = signature
	return nil
}

func (s *exchangeStore) GetPKCERequestSession(ctx context.Context, signature string, session fosite.Session) (fosite.Requester, error) {
	return s.GetAuthorizeCodeSession(ctx, signature, session)
}

func (s *exchangeStore) DeletePKCERequestSession(_ context.Context, signature string) error {
	if signature != s.inputSignature {
		return fosite.ErrNotFound
	}
	// PKCE lives on the code's request and becomes unusable on code consumption.
	return nil
}

// The closed flow never calls these methods. Replay is handled with client
// authentication and durable audit before invoking the Fosite grant handler.
func (*exchangeStore) CreateAuthorizeCodeSession(context.Context, string, fosite.Requester) error {
	return fosite.ErrServerError
}
func (*exchangeStore) GetAccessTokenSession(context.Context, string, fosite.Session) (fosite.Requester, error) {
	return nil, fosite.ErrNotFound
}
func (*exchangeStore) DeleteAccessTokenSession(context.Context, string) error {
	return fosite.ErrServerError
}
func (*exchangeStore) DeleteRefreshTokenSession(context.Context, string) error {
	return fosite.ErrServerError
}
func (*exchangeStore) RevokeAccessToken(context.Context, string) error  { return fosite.ErrServerError }
func (*exchangeStore) RevokeRefreshToken(context.Context, string) error { return fosite.ErrServerError }
func (*exchangeStore) CreatePKCERequestSession(context.Context, string, fosite.Requester) error {
	return fosite.ErrServerError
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
