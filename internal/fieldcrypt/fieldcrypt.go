// Package fieldcrypt encrypts single fields (such as a customer's email) before they're
// stored, with AES-256-GCM. A database dump or backup then doesn't expose them.
package fieldcrypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// Version 1 is the only format so far. Keeping a version byte leaves room to rotate keys.
const version1 byte = 1

type Cipher struct {
	aead cipher.AEAD
}

// New takes a 32-byte key, base64-encoded (generate one with `openssl rand -base64 32`).
func New(base64Key string) (*Cipher, error) {
	key, err := base64.StdEncoding.DecodeString(base64Key)
	if err != nil {
		return nil, fmt.Errorf("field key isn't valid base64: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("field key must be 32 bytes for AES-256, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt returns version || nonce || ciphertext+tag. Each call uses a fresh random nonce.
// context is bound to the result (for example the record's id), so a value can't be
// copied onto another record and still decrypt.
func (c *Cipher) Encrypt(plaintext, context []byte) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte{version1}, nonce...)
	return c.aead.Seal(out, nonce, plaintext, context), nil
}

var ErrDecrypt = errors.New("field could not be decrypted")

func (c *Cipher) Decrypt(sealed, context []byte) ([]byte, error) {
	n := c.aead.NonceSize()
	if len(sealed) < 1+n+c.aead.Overhead() || sealed[0] != version1 {
		return nil, ErrDecrypt
	}
	plain, err := c.aead.Open(nil, sealed[1:1+n], sealed[1+n:], context)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plain, nil
}
