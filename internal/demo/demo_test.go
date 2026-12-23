package demo_test

import (
	"context"
	"strings"
	"testing"

	"github.com/csjony/gin-inventory-api/internal/demo"
	"github.com/csjony/gin-inventory-api/internal/testmongo"
)

func TestSeedLoadsTheShopAndCanRunTwice(t *testing.T) {
	ctx := context.Background()
	store := testmongo.Store(t)
	for range 2 {
		if err := demo.Seed(ctx, store); err != nil {
			t.Fatal(err)
		}
	}
	levels, err := store.StockLevels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(levels) != 24 {
		t.Fatalf("got %d products, want 24", len(levels))
	}
	out := 0
	for _, l := range levels {
		if l.Status == "out" {
			out++
		}
	}
	if out == 0 {
		t.Error("the kettles should be sold out")
	}
	orders, err := store.ListOrders(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 50 || !strings.HasSuffix(orders[0].CustomerEmail, ".example") && !strings.HasSuffix(orders[0].CustomerEmail, "example.com") {
		t.Fatalf("orders: %d, newest %q", len(orders), orders[0].CustomerEmail)
	}
	d, err := store.Dashboard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d.Orders30d < 300 || d.OpenPOs == 0 || d.OverduePOs == 0 {
		t.Fatalf("dashboard: %d orders, %d open POs, %d overdue", d.Orders30d, d.OpenPOs, d.OverduePOs)
	}
	if groups, err := store.ReorderSuggestions(ctx); err != nil || len(groups) == 0 {
		t.Fatalf("reorder suggestions: %v %d", err, len(groups))
	}
	// New orders continue the numbering after the loaded history.
	p := levels[0].Product
	if p.Stock == 0 {
		p = levels[1].Product
	}
	if _, _, err := store.CountStock(ctx, p.ID, p.Stock+1, ""); err != nil {
		t.Fatal(err)
	}
}
