package signing

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"math/big"
	"regexp"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"open-auth/internal/config/secret"
)

func ValidKeyID(id string) bool { return keyIDPattern.MatchString(id) }

var keyIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// Key keeps the signer and its expected public identity together.
type Key struct {
	kid, modulus, exponent string
	expiresAt              time.Time
	signer                 jose.Signer
}

func Load(ref string) (Key, error) {
	data, err := secret.ReadSecret(ref, "signing-keyring")
	if err != nil {
		return Key{}, err
	}
	defer clear(data)
	active, private, err := parseSigningKeyring(data, time.Now())
	if err != nil {
		return Key{}, err
	}
	active.signer, err = jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: private}, (&jose.SignerOptions{}).WithHeader("kid", active.kid))
	return active, err
}

func (s Key) ID() string            { return s.kid }
func (s Key) Expiration() time.Time { return s.expiresAt }
func (s Key) Sign(claims any) (string, error) {
	return jwt.Signed(s.signer).Claims(claims).Serialize()
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func parseSigningKeyring(data []byte, now time.Time) (Key, *rsa.PrivateKey, error) {
	var ring struct {
		Version int    `json:"v"`
		Active  string `json:"active_kid"`
		Keys    map[string]struct {
			ExpiresAt time.Time `json:"expires_at"`
			PKCS8     []byte    `json:"pkcs8"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(data, &ring, json.RejectUnknownMembers(true)); err != nil || ring.Version != 1 {
		return Key{}, nil, errors.New("invalid signing keyring JSON or version")
	}
	if _, ok := ring.Keys[ring.Active]; !ok {
		return Key{}, nil, errors.New("active signing key is missing")
	}
	var active Key
	var private *rsa.PrivateKey
	for kid, entry := range ring.Keys {
		defer clear(entry.PKCS8)
		if !keyIDPattern.MatchString(kid) || !entry.ExpiresAt.After(now) {
			return Key{}, nil, errors.New("invalid signing key ID or expiration")
		}
		key, err := x509.ParsePKCS8PrivateKey(entry.PKCS8)
		if err != nil {
			return Key{}, nil, errors.New("invalid PKCS#8 signing key")
		}
		privateKey, ok := key.(*rsa.PrivateKey)
		if !ok || privateKey.N.BitLen() < 3072 || privateKey.Validate() != nil {
			return Key{}, nil, errors.New("signing key must be a valid RSA key of at least 3072 bits")
		}
		if kid == ring.Active {
			private = privateKey
			active = Key{
				kid: kid, expiresAt: entry.ExpiresAt,
				modulus:  base64.RawURLEncoding.EncodeToString(privateKey.N.Bytes()),
				exponent: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privateKey.E)).Bytes()),
			}
		}
	}
	return active, private, nil
}

// Check verifies the active key lifetime and its public record in MySQL.
func (s Key) Check(ctx context.Context, db queryer) error {
	if !s.expiresAt.After(time.Now()) {
		return errors.New("active signing key expired")
	}
	var jwk struct {
		KeyType string `json:"kty"`
		KeyID   string `json:"kid"`
		Alg     string `json:"alg"`
		Use     string `json:"use"`
		Modulus string `json:"n"`
		Exp     string `json:"e"`
	}
	var data []byte
	err := db.QueryRowContext(ctx, "SELECT public_jwk FROM signing_key WHERE kid = ? AND state = 'active' AND (retire_after IS NULL OR retire_after > UTC_TIMESTAMP(6)) FOR SHARE", s.kid).Scan(&data)
	if err != nil || json.Unmarshal(data, &jwk) != nil || jwk.KeyType != "RSA" || jwk.KeyID != s.kid ||
		(jwk.Alg != "" && jwk.Alg != "RS256") || (jwk.Use != "" && jwk.Use != "sig") ||
		jwk.Modulus != s.modulus || jwk.Exp != s.exponent {
		return errors.New("active signing key does not match published key")
	}
	return nil
}

func (s Key) Initialize(ctx context.Context, tx *sql.Tx) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM signing_key").Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return errors.New("initialization requires an empty signing key table")
	}
	jwk, err := json.Marshal(map[string]string{"kty": "RSA", "kid": s.kid, "alg": "RS256", "use": "sig", "n": s.modulus, "e": s.exponent})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO signing_key (kid,public_jwk,state,published_at) VALUES (?,?,'active',UTC_TIMESTAMP(6))", s.kid, jwk)
	return err
}
