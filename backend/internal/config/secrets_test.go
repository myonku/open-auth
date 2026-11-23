package config

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestOpenEnvelope(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	t.Setenv("OPEN_AUTH_KEK_ID", "test-kek")
	t.Setenv("OPEN_AUTH_KEK", base64.StdEncoding.EncodeToString(key))
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	payload := []byte("test runtime material")
	aad := strings.Join([]string{"1", "AES-256-GCM", "test-kek", "mysql-dsn", "test-key"}, "\x00")
	sealed := aead.Seal(nil, nonce, payload, []byte(aad))
	end := len(sealed) - aead.Overhead()
	data, err := json.Marshal(map[string]any{
		"v": 1, "alg": "AES-256-GCM", "kek_id": "test-kek", "purpose": "mysql-dsn",
		"key_id": "test-key", "nonce": nonce, "ciphertext": sealed[:end], "tag": sealed[end:],
	})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := openEnvelope(data, "mysql-dsn")
	if err != nil || !bytes.Equal(decoded, payload) {
		t.Fatal("could not authenticate and decode the envelope", err)
	}
	for _, test := range []struct {
		name    string
		data    []byte
		purpose string
	}{
		{"wrong purpose", data, "mongo-uri"},
		{"duplicate version", append([]byte(`{"v":1,`), data[1:]...), "mysql-dsn"},
		{"altered header", bytes.Replace(data, []byte(`"test-key"`), []byte(`"other-key"`), 1), "mysql-dsn"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := openEnvelope(test.data, test.purpose); err == nil {
				t.Fatal("invalid envelope was accepted")
			}
		})
	}
}
