// Package fieldcrypt encrypts single fields (such as a customer's email) before they're
// stored, with AES-256-GCM. A database dump or backup then doesn't expose them.
package fieldcrypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// A sealed value starts with a format byte. Format 1 doesn't say which key it was sealed
// with; format 2 does, so keys can be replaced while old values stay readable.
const (
	format1 byte = 1
	format2 byte = 2
	idSize       = 4
)

type key struct {
	id   [idSize]byte
	aead cipher.AEAD
}

// Cipher seals with its first key and opens with any of them.
type Cipher struct {
	keys []key
}

// New takes a 32-byte key, base64-encoded (generate one with `openssl rand -base64 32`),
// and any keys it replaced, which only open what they sealed.
func New(base64Key string, previous ...string) (*Cipher, error) {
	c := &Cipher{}
	for _, k := range append([]string{base64Key}, previous...) {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(k))
		if err != nil {
			return nil, errors.New("a field key isn't valid base64")
		}
		if len(raw) != 32 {
			return nil, fmt.Errorf("a field key must be 32 bytes for AES-256, got %d", len(raw))
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(append([]byte("fieldcrypt key id\x00"), raw...))
		c.keys = append(c.keys, key{id: [idSize]byte(sum[:idSize]), aead: aead})
	}
	return c, nil
}

// Encrypt returns format || key id || nonce || ciphertext+tag. Each call uses a fresh random
// nonce. context is bound to the result (for example the record's id), so a value can't be
// copied onto another record and still decrypt.
func (c *Cipher) Encrypt(plaintext, context []byte) ([]byte, error) {
	k := c.keys[0]
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte{format2}, k.id[:]...)
	out = append(out, nonce...)
	return k.aead.Seal(out, nonce, plaintext, context), nil
}

var ErrDecrypt = errors.New("field could not be decrypted")

func (c *Cipher) Decrypt(sealed, context []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, ErrDecrypt
	}
	format, rest := sealed[0], sealed[1:]
	if format == format2 {
		if len(rest) < idSize {
			return nil, ErrDecrypt
		}
	} else if format != format1 {
		return nil, ErrDecrypt
	}
	for _, k := range c.keys {
		body := rest
		if format == format2 {
			if [idSize]byte(rest[:idSize]) != k.id {
				continue
			}
			body = rest[idSize:]
		}
		n := k.aead.NonceSize()
		if len(body) < n+k.aead.Overhead() {
			return nil, ErrDecrypt
		}
		if plain, err := k.aead.Open(nil, body[:n], body[n:], context); err == nil {
			return plain, nil
		}
	}
	return nil, ErrDecrypt
}

// Current reports whether a value is sealed with the key in use, so it needs no re-sealing.
func (c *Cipher) Current(sealed []byte) bool {
	return len(sealed) > idSize && sealed[0] == format2 && [idSize]byte(sealed[1:1+idSize]) == c.keys[0].id
}
