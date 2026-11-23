// Package password implements the engine's Argon2id hash format.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"strings"

	"golang.org/x/crypto/argon2"
)

const passwordPrefix = "$argon2id$v=19$m=65536,t=3,p=1$"

func Hash(password string) string {
	var salt [16]byte
	rand.Read(salt[:])
	hash := argon2.IDKey([]byte(password), salt[:], 3, 65536, 1, 32)
	return passwordPrefix + base64.RawStdEncoding.EncodeToString(salt[:]) + "$" + base64.RawStdEncoding.EncodeToString(hash)
}

func Verify(password, encoded string) bool {
	value, valid := strings.CutPrefix(encoded, passwordPrefix)
	salt64, hash64, separator := strings.Cut(value, "$")
	salt, saltErr := base64.RawStdEncoding.Strict().DecodeString(salt64)
	expected, hashErr := base64.RawStdEncoding.Strict().DecodeString(hash64)
	valid = valid && separator && saltErr == nil && hashErr == nil && len(salt) == 16 && len(expected) == 32
	if !valid {
		salt, expected = make([]byte, 16), make([]byte, 32)
	}
	hash := argon2.IDKey([]byte(password), salt, 3, 65536, 1, 32)
	return subtle.ConstantTimeCompare(hash, expected) == 1 && valid
}
