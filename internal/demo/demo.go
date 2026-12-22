// Package demo loads a made-up shop for the public demo. The server only calls it with
// INVENTORY_DEMO=true, and every start begins from the same stock.
package demo

import (
	"context"
	"fmt"

	"github.com/csjony/gin-inventory-api/internal/inventory"
)

var products = []inventory.NewProduct{
	{SKU: "MUG-STONE-01", Name: "Stoneware mug, sand", PriceCents: 1800, Stock: 42},
	{SKU: "MUG-STONE-02", Name: "Stoneware mug, slate", PriceCents: 1800, Stock: 17},
	{SKU: "POUR-OVER-V60", Name: "Pour-over dripper", PriceCents: 2400, Stock: 9},
	{SKU: "BEANS-ETH-250", Name: "Ethiopia Guji beans, 250 g", PriceCents: 1450, Stock: 64},
	{SKU: "BEANS-COL-250", Name: "Colombia Huila beans, 250 g", PriceCents: 1350, Stock: 38},
	{SKU: "GRINDER-HAND", Name: "Hand grinder, steel burrs", PriceCents: 8900, Stock: 5},
	{SKU: "KETTLE-GOOSE", Name: "Gooseneck kettle", PriceCents: 5400, Stock: 3},
	{SKU: "FILTER-100", Name: "Paper filters, pack of 100", PriceCents: 650, Stock: 120},
}

type order struct {
	email string
	lines map[string]int64 // SKU to quantity
}

var orders = []order{
	{"maya@example.com", map[string]int64{"MUG-STONE-01": 2, "BEANS-ETH-250": 1}},
	{"tom@example.com", map[string]int64{"POUR-OVER-V60": 1, "FILTER-100": 2}},
	{"lena@example.com", map[string]int64{"GRINDER-HAND": 1}},
	{"sam@example.com", map[string]int64{"BEANS-COL-250": 3, "MUG-STONE-02": 4}},
}

// Seed empties the store and loads the demo shop.
func Seed(ctx context.Context, store *inventory.Store) error {
	if err := store.DeleteEverything(ctx); err != nil {
		return err
	}
	ids := map[string]inventory.Product{}
	for _, p := range products {
		created, err := store.CreateProduct(ctx, p)
		if err != nil {
			return fmt.Errorf("demo product %s: %w", p.SKU, err)
		}
		ids[p.SKU] = *created
	}
	if _, err := store.AdjustStock(ctx, ids["BEANS-ETH-250"].ID, 24, "Delivery from the roaster"); err != nil {
		return err
	}
	if _, err := store.AdjustStock(ctx, ids["MUG-STONE-01"].ID, -1, "Broken in the shop"); err != nil {
		return err
	}
	for i, o := range orders {
		items := []inventory.OrderItem{}
		for _, p := range products { // product order, so the lines are always the same
			if q, ok := o.lines[p.SKU]; ok {
				items = append(items, inventory.OrderItem{ProductID: ids[p.SKU].ID, Quantity: q})
			}
		}
		if _, err := store.PlaceOrder(ctx, fmt.Sprintf("demo-%02d", i+1), o.email, items); err != nil {
			return fmt.Errorf("demo order %d: %w", i+1, err)
		}
	}
	return nil
}
