package demo_test

import (
	"context"
	"testing"

	"github.com/csjony/gin-inventory-api/internal/demo"
	"github.com/csjony/gin-inventory-api/internal/testmongo"
)

func TestSeedTwiceGivesTheSameShop(t *testing.T) {
	ctx := context.Background()
	store := testmongo.Store(t)
	for range 2 {
		if err := demo.Seed(ctx, store); err != nil {
			t.Fatal(err)
		}
	}
	products, err := store.ListProducts(ctx, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(products) != 8 {
		t.Fatalf("got %d products, want 8", len(products))
	}
	stock := map[string]int64{}
	for _, p := range products {
		stock[p.SKU] = p.Stock
	}
	if stock["BEANS-ETH-250"] != 64+24-1 || stock["MUG-STONE-01"] != 42-1-2 || stock["GRINDER-HAND"] != 4 {
		t.Errorf("unexpected stock: %v", stock)
	}
	orders, err := store.ListOrders(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 4 || orders[0].CustomerEmail != "sam@example.com" {
		t.Fatalf("orders: %d, newest %q", len(orders), orders[0].CustomerEmail)
	}
}
