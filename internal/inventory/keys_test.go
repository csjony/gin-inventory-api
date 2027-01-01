package inventory_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"

	"github.com/csjony/gin-inventory-api/internal/fieldcrypt"
	"github.com/csjony/gin-inventory-api/internal/inventory"
	"github.com/csjony/gin-inventory-api/internal/testmongo"
)

func TestReplacingTheEncryptionKey(t *testing.T) {
	ctx := context.Background()
	s := testmongo.Store(t)
	p, err := s.CreateProduct(ctx, inventory.NewProduct{SKU: "tin", Name: "Tin", Stock: 5})
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.PlaceOrder(ctx, "k1", "ana@example.com", []inventory.OrderItem{{ProductID: p.ID, Quantity: 1}})
	if err != nil {
		t.Fatal(err)
	}

	oldKey := base64.StdEncoding.EncodeToString(make([]byte, 32)) // testmongo's
	newKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	both, _ := fieldcrypt.New(newKey, oldKey)
	if n, err := s.WithCipher(both).ResealEmails(ctx); err != nil || n != 1 {
		t.Fatalf("resealed %d: %v", n, err)
	}
	if n, err := s.WithCipher(both).ResealEmails(ctx); err != nil || n != 0 {
		t.Fatalf("a second run resealed %d: %v", n, err)
	}

	// The old key can go now.
	only, _ := fieldcrypt.New(newKey)
	got, err := s.WithCipher(only).GetOrder(ctx, o.ID)
	if err != nil || got.CustomerEmail != "ana@example.com" {
		t.Fatalf("got %v, %v", got, err)
	}
}
