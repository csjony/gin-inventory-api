package fieldcrypt

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"testing"
)

func newCipher(t *testing.T) *Cipher {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	c, err := New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRoundTrip(t *testing.T) {
	c := newCipher(t)
	sealed, err := c.Encrypt([]byte("ana@example.com"), []byte("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("ana@example.com")) {
		t.Fatal("plaintext visible in ciphertext")
	}
	got, err := c.Decrypt(sealed, []byte("order-1"))
	if err != nil || string(got) != "ana@example.com" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSamePlaintextEncryptsDifferently(t *testing.T) {
	c := newCipher(t)
	a, _ := c.Encrypt([]byte("x"), nil)
	b, _ := c.Encrypt([]byte("x"), nil)
	if bytes.Equal(a, b) {
		t.Fatal("nonce reused: identical ciphertexts")
	}
}

func TestRejectsTamperingWrongContextAndWrongKey(t *testing.T) {
	c := newCipher(t)
	sealed, _ := c.Encrypt([]byte("secret"), []byte("order-1"))

	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 1
	cases := map[string]func() error{
		"tampered":     func() error { _, err := c.Decrypt(tampered, []byte("order-1")); return err },
		"other record": func() error { _, err := c.Decrypt(sealed, []byte("order-2")); return err },
		"other key":    func() error { _, err := newCipher(t).Decrypt(sealed, []byte("order-1")); return err },
		"truncated":    func() error { _, err := c.Decrypt(sealed[:5], []byte("order-1")); return err },
	}
	for name, fn := range cases {
		if err := fn(); !errors.Is(err, ErrDecrypt) {
			t.Errorf("%s: want ErrDecrypt, got %v", name, err)
		}
	}
}

func TestKeyMustBe32Bytes(t *testing.T) {
	if _, err := New(base64.StdEncoding.EncodeToString(make([]byte, 16))); err == nil {
		t.Fatal("accepted a 16-byte key")
	}
	if _, err := New("not base64!"); err == nil {
		t.Fatal("accepted invalid base64")
	}
}

func TestReplacingAKeyKeepsOldValuesReadable(t *testing.T) {
	oldKey, newKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)), base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	before, err := New(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := before.Encrypt([]byte("ana@example.com"), []byte("order-1"))
	// The first format, without a key id, as written by earlier versions.
	k := before.keys[0]
	nonce := make([]byte, k.aead.NonceSize())
	first := k.aead.Seal(append([]byte{format1}, nonce...), nonce, []byte("ana@example.com"), []byte("order-1"))

	after, err := New(newKey, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string][]byte{"with a key id": sealed, "first format": first} {
		got, err := after.Decrypt(v, []byte("order-1"))
		if err != nil || string(got) != "ana@example.com" {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
		if after.Current(v) {
			t.Errorf("%s: still sealed with the old key, but called current", name)
		}
	}
	again, _ := after.Encrypt([]byte("ana@example.com"), []byte("order-1"))
	if !after.Current(again) {
		t.Error("a new value isn't sealed with the new key")
	}
	if _, err := before.Decrypt(again, []byte("order-1")); !errors.Is(err, ErrDecrypt) {
		t.Errorf("the old key opened a new value: %v", err)
	}
}
