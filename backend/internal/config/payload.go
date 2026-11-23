package config

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json/v2"
	"errors"
)

// PayloadCipher protects short-lived, purpose-bound records in MySQL.
type PayloadCipher struct{ aead cipher.AEAD }

func NewPayloadCipher(key []byte) (PayloadCipher, error) {
	if len(key) != 32 {
		return PayloadCipher{}, errors.New("invalid payload key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return PayloadCipher{}, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return PayloadCipher{aead}, err
}

type payload struct {
	Contents []byte `json:"v1"`
}

func (c PayloadCipher) Seal(scope, value string) ([]byte, error) {
	return json.Marshal(payload{c.aead.Seal(nil, nil, []byte(value), []byte("open-auth/payload/"+scope))})
}

func (c PayloadCipher) Open(scope string, data []byte) (string, error) {
	var p payload
	if err := json.Unmarshal(data, &p, json.RejectUnknownMembers(true)); err != nil {
		return "", err
	}
	value, err := c.aead.Open(nil, nil, p.Contents, []byte("open-auth/payload/"+scope))
	return string(value), err
}
