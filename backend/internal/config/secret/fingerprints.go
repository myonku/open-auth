package secret

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"slices"
	"strconv"
)

// Derive recreates a scoped opaque reference from its persisted version and ID.
func (f Fingerprints) Derive(version uint16, purpose, value string) (string, bool) {
	if _, ok := f.keys[version]; !ok {
		return "", false
	}
	digest := f.sum(version, purpose, value)
	return base64.RawURLEncoding.EncodeToString(digest[:]), true
}

// Fingerprints computes versioned, purpose-separated digests for opaque material.
type Fingerprints struct {
	active uint16
	keys   map[uint16][]byte
}

type Fingerprint struct {
	Version uint16
	Digest  [32]byte
}

func ReadFingerprints(ref string) (Fingerprints, error) {
	data, err := ReadSecret(ref, "fingerprint-keyring")
	if err != nil {
		return Fingerprints{}, err
	}
	defer clear(data)
	var ring struct {
		Version int               `json:"v"`
		Active  uint16            `json:"active_version"`
		Keys    map[string][]byte `json:"keys"`
	}
	if err := json.Unmarshal(data, &ring, json.RejectUnknownMembers(true)); err != nil || ring.Version != 1 || ring.Active == 0 {
		return Fingerprints{}, errors.New("invalid fingerprint keyring or version")
	}
	keys := make(map[uint16][]byte, len(ring.Keys))
	for version, key := range ring.Keys {
		number, err := strconv.ParseUint(version, 10, 16)
		if err != nil || number == 0 || strconv.FormatUint(number, 10) != version || len(key) != 32 {
			return Fingerprints{}, errors.New("invalid fingerprint key or version")
		}
		keys[uint16(number)] = key
	}
	if _, ok := keys[ring.Active]; !ok {
		return Fingerprints{}, errors.New("active fingerprint key is missing")
	}
	return Fingerprints{active: ring.Active, keys: keys}, nil
}

func (f Fingerprints) Make(purpose, value string) Fingerprint {
	return Fingerprint{Version: f.active, Digest: f.sum(f.active, purpose, value)}
}

func (f Fingerprints) Candidates(purpose, value string) []Fingerprint {
	versions := make([]uint16, 0, len(f.keys))
	for version := range f.keys {
		versions = append(versions, version)
	}
	slices.Sort(versions)
	result := make([]Fingerprint, 0, len(versions))
	for _, version := range versions {
		result = append(result, Fingerprint{Version: version, Digest: f.sum(version, purpose, value)})
	}
	return result
}

func (f Fingerprints) Matches(version uint16, digest []byte, purpose, value string) bool {
	if _, ok := f.keys[version]; !ok {
		return false
	}
	expected := f.sum(version, purpose, value)
	return hmac.Equal(digest, expected[:])
}

func (f Fingerprints) sum(version uint16, purpose, value string) [32]byte {
	derive := hmac.New(sha256.New, f.keys[version])
	derive.Write([]byte("open-auth/v1/" + purpose))
	mac := hmac.New(sha256.New, derive.Sum(nil))
	mac.Write([]byte(value))
	return [32]byte(mac.Sum(nil))
}
