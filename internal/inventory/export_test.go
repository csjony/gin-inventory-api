package inventory

import "github.com/csjony/gin-inventory-api/internal/fieldcrypt"

// WithCipher is the same store after the server was restarted with other keys.
func (s *Store) WithCipher(c *fieldcrypt.Cipher) *Store {
	out := *s
	out.cipher = c
	return &out
}
