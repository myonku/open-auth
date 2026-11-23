package fositeadapter

import (
	"context"

	"github.com/ory/fosite"
	"github.com/ory/fosite/handler/oauth2"
	"github.com/ory/fosite/handler/pkce"
)

// Store hydrates Fosite from rows loaded under the account lock. Its
// writes are collected for the outer transaction, which also writes the signed
// issuance record and audit before committing. Fosite sees no shorter transaction.
type Store struct {
	input            fosite.Requester
	inputSignature   string
	refresh          bool
	consume          bool
	accessSignature  string
	refreshSignature string
}

var (
	_ oauth2.CoreStorage            = (*Store)(nil)
	_ oauth2.TokenRevocationStorage = (*Store)(nil)
	_ pkce.PKCERequestStorage       = (*Store)(nil)
)

func (s *Store) GetAuthorizeCodeSession(_ context.Context, signature string, _ fosite.Session) (fosite.Requester, error) {
	if s.refresh || signature != s.inputSignature {
		return nil, fosite.ErrNotFound
	}
	return s.input, nil
}

func (s *Store) InvalidateAuthorizeCodeSession(_ context.Context, signature string) error {
	if s.refresh || signature != s.inputSignature || s.consume {
		return fosite.ErrNotFound
	}
	s.consume = true
	return nil
}

func (s *Store) GetRefreshTokenSession(_ context.Context, signature string, _ fosite.Session) (fosite.Requester, error) {
	if !s.refresh || signature != s.inputSignature {
		return nil, fosite.ErrNotFound
	}
	return s.input, nil
}

func (s *Store) RotateRefreshToken(_ context.Context, requestID, signature string) error {
	if !s.refresh || signature != s.inputSignature || requestID != s.input.GetID() || s.consume {
		return fosite.ErrNotFound
	}
	s.consume = true
	return nil
}

func (s *Store) CreateAccessTokenSession(_ context.Context, signature string, _ fosite.Requester) error {
	if !s.consume || signature == "" || s.accessSignature != "" {
		return fosite.ErrServerError
	}
	s.accessSignature = signature
	return nil
}

func (s *Store) CreateRefreshTokenSession(_ context.Context, signature, access string, _ fosite.Requester) error {
	if s.accessSignature == "" || access != s.accessSignature || signature == "" || s.refreshSignature != "" {
		return fosite.ErrServerError
	}
	s.refreshSignature = signature
	return nil
}

func (s *Store) GetPKCERequestSession(ctx context.Context, signature string, session fosite.Session) (fosite.Requester, error) {
	return s.GetAuthorizeCodeSession(ctx, signature, session)
}

func (s *Store) DeletePKCERequestSession(_ context.Context, signature string) error {
	if signature != s.inputSignature {
		return fosite.ErrNotFound
	}
	// PKCE lives on the code's request and becomes unusable on code consumption.
	return nil
}

// The closed flow never calls these methods. Replay is handled with client
// authentication and durable audit before invoking the Fosite grant handler.
func (*Store) CreateAuthorizeCodeSession(context.Context, string, fosite.Requester) error {
	return fosite.ErrServerError
}
func (*Store) GetAccessTokenSession(context.Context, string, fosite.Session) (fosite.Requester, error) {
	return nil, fosite.ErrNotFound
}
func (*Store) DeleteAccessTokenSession(context.Context, string) error {
	return fosite.ErrServerError
}
func (*Store) DeleteRefreshTokenSession(context.Context, string) error {
	return fosite.ErrServerError
}
func (*Store) RevokeAccessToken(context.Context, string) error  { return fosite.ErrServerError }
func (*Store) RevokeRefreshToken(context.Context, string) error { return fosite.ErrServerError }
func (*Store) CreatePKCERequestSession(context.Context, string, fosite.Requester) error {
	return fosite.ErrServerError
}

func New(input fosite.Requester, signature string, refresh bool) *Store {
	return &Store{input: input, inputSignature: signature, refresh: refresh}
}

func (s *Store) IsRefresh() bool { return s.refresh }

func (s *Store) Signatures() (access, refresh string, consumed bool) {
	return s.accessSignature, s.refreshSignature, s.consume
}
