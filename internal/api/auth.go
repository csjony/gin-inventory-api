package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/csjony/gin-inventory-api/internal/inventory"
)

// Role is what the holder of a key may do.
type Role string

const (
	// Sales places orders and sees customers.
	Sales Role = "sales"
	// Warehouse moves stock, packs and ships; customers' emails are masked.
	Warehouse Role = "warehouse"
	// Manager does everything, including prices, purchasing and reports.
	Manager Role = "manager"
)

// Caller is who sent a request.
type Caller struct {
	Name string `json:"name"`
	Role Role   `json:"role"`
}

type keyEntry struct {
	Caller
	hash [32]byte
}

// Keys maps API keys to callers. Only SHA-256 hashes are configured, so a leaked setting
// doesn't leak a usable key.
type Keys struct{ entries []keyEntry }

var validKeyName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

// ParseKeys reads "name:role:sha256hex" entries separated by commas.
func ParseKeys(spec string) (*Keys, error) {
	k := &Keys{}
	for i, part := range strings.Split(spec, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		f := strings.Split(part, ":")
		if len(f) != 3 || !validKeyName.MatchString(f[0]) {
			return nil, fmt.Errorf("API_KEYS entry %d must look like name:role:sha256hex", i+1)
		}
		role := Role(f[1])
		if role != Sales && role != Warehouse && role != Manager {
			return nil, fmt.Errorf("API_KEYS: %s has the role %q; use sales, warehouse or manager", f[0], f[1])
		}
		raw, err := hex.DecodeString(f[2])
		if err != nil || len(raw) != sha256.Size {
			return nil, fmt.Errorf("API_KEYS: the hash for %s isn't a SHA-256 hex digest", f[0])
		}
		k.entries = append(k.entries, keyEntry{Caller{f[0], role}, [32]byte(raw)})
	}
	return k, nil
}

// Len is how many keys are configured.
func (k *Keys) Len() int { return len(k.entries) }

// NewKey makes a random key and the API_KEYS entry for it.
func NewKey(name string, role Role) (key, entry string, err error) {
	b := make([]byte, 24)
	_, _ = rand.Read(b) // never fails; see crypto/rand
	key = "sk_" + hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(key))
	entry = fmt.Sprintf("%s:%s:%s", name, role, hex.EncodeToString(sum[:]))
	_, err = ParseKeys(entry)
	return key, entry, err
}

func (k *Keys) find(raw string) (Caller, bool) {
	sum := sha256.Sum256([]byte(raw))
	var found Caller
	ok := false
	for _, e := range k.entries { // every entry, so the time says nothing about which one matched
		if subtle.ConstantTimeCompare(sum[:], e.hash[:]) == 1 {
			found, ok = e.Caller, true
		}
	}
	return found, ok
}

// signedIn finds out who is calling, or stops the request. The caller's name travels with
// the request's context and ends up on every stock movement it makes.
func (s *Server) signedIn() gin.HandlerFunc {
	return func(c *gin.Context) {
		who, ok := Caller{}, false
		if s.demo {
			who, ok = Caller{"demo", Manager}, true
		} else if raw, isBearer := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer "); isBearer {
			who, ok = s.keys.find(raw)
		}
		if !ok {
			c.Header("WWW-Authenticate", "Bearer")
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "an API key is required"})
			return
		}
		c.Set("caller", who)
		c.Request = c.Request.WithContext(inventory.WithActor(c.Request.Context(), who.Name))
		c.Next()
	}
}

func caller(c *gin.Context) Caller {
	who, _ := c.Get("caller")
	out, _ := who.(Caller)
	return out
}

// only lets the named roles through. Managers always pass.
func only(roles ...Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		role := caller(c).Role
		if role == Manager {
			return
		}
		for _, r := range roles {
			if r == role {
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "your key isn't allowed to do this"})
	}
}

// seen hides a customer's email from callers who don't need it.
func seen(c *gin.Context, o inventory.Order) inventory.Order {
	if caller(c).Role == Warehouse {
		if at := strings.IndexByte(o.CustomerEmail, '@'); at > 0 {
			o.CustomerEmail = o.CustomerEmail[:1] + "•••" + o.CustomerEmail[at:]
		}
	}
	return o
}
