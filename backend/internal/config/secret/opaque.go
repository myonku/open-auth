package secret

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
)

func Opaque() string {
	var value [32]byte
	rand.Read(value[:])
	return base64.RawURLEncoding.EncodeToString(value[:])
}

func FingerprintHex(fp Fingerprint) string {
	return hex.EncodeToString(fp.Digest[:])
}
