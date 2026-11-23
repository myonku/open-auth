package config

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var secretID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ReadSecret resolves a deployment reference. Its errors never include secret data.
func ReadSecret(ref, purpose string) ([]byte, error) {
	if !validReference(ref) {
		return nil, errors.New("invalid secret reference")
	}
	scheme, target, _ := strings.Cut(ref, ":")
	if scheme == "env" {
		value := os.Getenv(target)
		if strings.TrimSpace(value) == "" {
			return nil, errors.New("secret environment variable is empty or missing")
		}
		return []byte(value), nil
	}
	file, err := os.Open(target)
	if err != nil {
		return nil, errors.New("cannot open secret envelope")
	}
	defer file.Close()
	const maxEnvelopeSize = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxEnvelopeSize+1))
	if err != nil || len(data) > maxEnvelopeSize {
		return nil, errors.New("cannot read secret envelope")
	}
	return openEnvelope(data, purpose)
}

func openEnvelope(data []byte, purpose string) ([]byte, error) {
	var envelope struct {
		Version    int    `json:"v"`
		Algorithm  string `json:"alg"`
		KEKID      string `json:"kek_id"`
		Purpose    string `json:"purpose"`
		KeyID      string `json:"key_id"`
		Nonce      []byte `json:"nonce"`
		Ciphertext []byte `json:"ciphertext"`
		Tag        []byte `json:"tag"`
	}
	invalid := errors.New("invalid secret envelope")
	if err := json.Unmarshal(data, &envelope, json.RejectUnknownMembers(true)); err != nil ||
		envelope.Version != 1 || envelope.Algorithm != "AES-256-GCM" || envelope.Purpose != purpose ||
		!secretID.MatchString(envelope.KEKID) || !secretID.MatchString(envelope.Purpose) ||
		!secretID.MatchString(envelope.KeyID) || len(envelope.Nonce) != 12 || len(envelope.Tag) != 16 || len(envelope.Ciphertext) == 0 {
		return nil, invalid
	}
	if os.Getenv("OPEN_AUTH_KEK_ID") != envelope.KEKID {
		return nil, errors.New("wrapping key ID does not match the envelope")
	}
	key, err := base64.StdEncoding.Strict().DecodeString(os.Getenv("OPEN_AUTH_KEK"))
	if err != nil || len(key) != 32 {
		return nil, errors.New("wrapping key is missing or invalid")
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, invalid
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, invalid
	}
	aad := strings.Join([]string{"1", envelope.Algorithm, envelope.KEKID, envelope.Purpose, envelope.KeyID}, "\x00")
	plaintext, err := aead.Open(nil, envelope.Nonce, append(envelope.Ciphertext, envelope.Tag...), []byte(aad))
	if err != nil {
		return nil, errors.New("secret envelope authentication failed")
	}
	return plaintext, nil
}

// ReadBase64Key reads a 256-bit AES key represented as padded Base64.
func ReadBase64Key(ref, purpose string) ([]byte, error) {
	data, err := ReadSecret(ref, purpose)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	decoded, err := base64.StdEncoding.Strict().DecodeString(string(data))
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("secret must encode a 256-bit key in padded Base64")
	}
	return decoded, nil
}

// CheckFingerprintKeyring validates the v1, versioned HMAC root keys.
func CheckFingerprintKeyring(ref string) error {
	data, err := ReadSecret(ref, "fingerprint-keyring")
	if err != nil {
		return err
	}
	defer clear(data)
	var ring struct {
		Version int               `json:"v"`
		Active  uint16            `json:"active_version"`
		Keys    map[string][]byte `json:"keys"`
	}
	if err := json.Unmarshal(data, &ring, json.RejectUnknownMembers(true)); err != nil {
		return errors.New("invalid fingerprint keyring JSON")
	}
	if ring.Version != 1 || ring.Active == 0 || len(ring.Keys) == 0 {
		return errors.New("invalid fingerprint keyring version or active key")
	}
	if _, ok := ring.Keys[strconv.Itoa(int(ring.Active))]; !ok {
		return errors.New("active fingerprint key is missing")
	}
	for version, key := range ring.Keys {
		defer clear(key)
		number, err := strconv.ParseUint(version, 10, 16)
		if err != nil || number == 0 || strconv.FormatUint(number, 10) != version || len(key) != 32 {
			return errors.New("invalid fingerprint key or version")
		}
	}
	return nil
}
