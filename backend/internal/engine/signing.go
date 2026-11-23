package engine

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

	"open-auth/internal/config"
)

var keyIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// SigningReadiness holds only the active signing key's public identity and expiry.
type SigningReadiness struct {
	kid       string
	modulus   string
	exponent  string
	expiresAt time.Time
}

// CheckSigningConfiguration validates the engine's deployment signing material.
func CheckSigningConfiguration(ref string) (SigningReadiness, error) {
	data, err := config.ReadSecret(ref, "signing-keyring")
	if err != nil {
		return SigningReadiness{}, err
	}
	defer clear(data)
	return parseSigningKeyring(data, time.Now())
}

func parseSigningKeyring(data []byte, now time.Time) (SigningReadiness, error) {
	var ring struct {
		Version int    `json:"v"`
		Active  string `json:"active_kid"`
		Keys    map[string]struct {
			ExpiresAt time.Time `json:"expires_at"`
			PKCS8     []byte    `json:"pkcs8"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(data, &ring, json.RejectUnknownMembers(true)); err != nil || ring.Version != 1 {
		return SigningReadiness{}, errors.New("invalid signing keyring JSON or version")
	}
	if _, ok := ring.Keys[ring.Active]; !ok {
		return SigningReadiness{}, errors.New("active signing key is missing")
	}
	var active SigningReadiness
	for kid, entry := range ring.Keys {
		defer clear(entry.PKCS8)
		if !keyIDPattern.MatchString(kid) || !entry.ExpiresAt.After(now) {
			return SigningReadiness{}, errors.New("invalid signing key ID or expiration")
		}
		key, err := x509.ParsePKCS8PrivateKey(entry.PKCS8)
		if err != nil {
			return SigningReadiness{}, errors.New("invalid PKCS#8 signing key")
		}
		privateKey, ok := key.(*rsa.PrivateKey)
		if !ok || privateKey.N.BitLen() < 3072 || privateKey.Validate() != nil {
			return SigningReadiness{}, errors.New("signing key must be a valid RSA key of at least 3072 bits")
		}
		if kid == ring.Active {
			active = SigningReadiness{
				kid: kid, expiresAt: entry.ExpiresAt,
				modulus:  base64.RawURLEncoding.EncodeToString(privateKey.N.Bytes()),
				exponent: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privateKey.E)).Bytes()),
			}
		}
	}
	return active, nil
}

// Check confirms the active key still has a valid lifetime and, in production,
// that the corresponding public key is published and active in MySQL.
func (s SigningReadiness) Check(ctx context.Context, db *sql.DB, production bool) error {
	if !s.expiresAt.After(time.Now()) {
		return errors.New("active signing key expired")
	}
	if !production {
		return nil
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
	err := db.QueryRowContext(ctx, "SELECT public_jwk FROM signing_key WHERE kid = ? AND state = 'active' AND (retire_after IS NULL OR retire_after > UTC_TIMESTAMP(6))", s.kid).Scan(&data)
	if err != nil || json.Unmarshal(data, &jwk) != nil || jwk.KeyType != "RSA" || jwk.KeyID != s.kid ||
		(jwk.Alg != "" && jwk.Alg != "RS256") || (jwk.Use != "" && jwk.Use != "sig") ||
		jwk.Modulus != s.modulus || jwk.Exp != s.exponent {
		return errors.New("active signing key does not match published key")
	}
	return nil
}
