package inventory_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/csjony/gin-inventory-api/internal/inventory"
	"github.com/csjony/gin-inventory-api/internal/testmongo"
)

var ctx = context.Background()

func product(t *testing.T, s *inventory.Store, sku string, price, stock int64) *inventory.Product {
	t.Helper()
	p, err := s.CreateProduct(ctx, inventory.NewProduct{SKU: sku, Name: "Item " + sku, PriceCents: price, Stock: stock})
	if err != nil {
		t.Fatalf("create %s: %v", sku, err)
	}
	return p
}

func TestCreateProductNormalisesSKUAndRejectsDuplicates(t *testing.T) {
	s := testmongo.Store(t)
	p := product(t, s, " mug-01 ", 1200, 5)
	if p.SKU != "MUG-01" || p.Version != 1 {
		t.Fatalf("got sku %q version %d", p.SKU, p.Version)
	}
	_, err := s.CreateProduct(ctx, inventory.NewProduct{SKU: "MUG-01", Name: "Other", PriceCents: 1})
	if !errors.Is(err, inventory.ErrDuplicateSKU) {
		t.Fatalf("want ErrDuplicateSKU, got %v", err)
	}
	m, _ := s.Movements(ctx, p.ID, 10)
	if len(m) != 1 || m[0].Delta != 5 || m[0].Reason != "initial stock" {
		t.Fatalf("initial movement missing: %+v", m)
	}
}

func TestUpdateUsesOptimisticConcurrency(t *testing.T) {
	s := testmongo.Store(t)
	p := product(t, s, "LAMP", 4000, 0)

	name := "Desk lamp"
	updated, err := s.UpdateProduct(ctx, p.ID, 1, inventory.ProductChanges{Name: &name})
	if err != nil || updated.Name != name || updated.Version != 2 {
		t.Fatalf("update: %+v %v", updated, err)
	}
	// A second client still holding version 1 must not overwrite the change.
	price := int64(1)
	if _, err := s.UpdateProduct(ctx, p.ID, 1, inventory.ProductChanges{PriceCents: &price}); !errors.Is(err, inventory.ErrVersionClash) {
		t.Fatalf("want ErrVersionClash, got %v", err)
	}
	if _, err := s.UpdateProduct(ctx, bson.NewObjectID(), 1, inventory.ProductChanges{Name: &name}); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestAdjustStockNeverGoesNegative(t *testing.T) {
	s := testmongo.Store(t)
	p := product(t, s, "PEN", 100, 3)

	if _, err := s.AdjustStock(ctx, p.ID, 7, "delivery", 0); err != nil {
		t.Fatal(err)
	}
	var short *inventory.InsufficientStockError
	if _, err := s.AdjustStock(ctx, p.ID, -11, "damaged", 0); !errors.As(err, &short) || short.Available != 10 {
		t.Fatalf("want InsufficientStockError with 10 available, got %v", err)
	}
	got, _ := s.GetProduct(ctx, p.ID)
	if got.Stock != 10 {
		t.Fatalf("stock = %d, want 10", got.Stock)
	}
	m, _ := s.Movements(ctx, p.ID, 10)
	if len(m) != 2 {
		t.Fatalf("a refused change must not leave a movement; got %d movements", len(m))
	}
}

func TestOrderTakesAllOrNothing(t *testing.T) {
	s := testmongo.Store(t)
	a := product(t, s, "A", 500, 5)
	b := product(t, s, "B", 300, 1)

	_, err := s.PlaceOrder(ctx, "key-1", "ana@example.com", []inventory.OrderItem{
		{ProductID: a.ID, Quantity: 2}, {ProductID: b.ID, Quantity: 2},
	})
	var short *inventory.InsufficientStockError
	if !errors.As(err, &short) || short.SKU != "B" {
		t.Fatalf("want shortage on B, got %v", err)
	}
	if got, _ := s.GetProduct(ctx, a.ID); got.Stock != 5 {
		t.Fatalf("A lost stock on a failed order: %d", got.Stock)
	}

	order, err := s.PlaceOrder(ctx, "key-2", "Ana@Example.com", []inventory.OrderItem{
		{ProductID: a.ID, Quantity: 1}, {ProductID: b.ID, Quantity: 1}, {ProductID: a.ID, Quantity: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if order.TotalCents != 2*500+300 || len(order.Lines) != 2 {
		t.Fatalf("order: %+v", order)
	}
	if got, _ := s.GetProduct(ctx, a.ID); got.Stock != 3 {
		t.Fatalf("A stock = %d, want 3", got.Stock)
	}
}

func TestOrderRetryWithSameKeyIsIdempotent(t *testing.T) {
	s := testmongo.Store(t)
	p := product(t, s, "CUP", 250, 10)
	items := []inventory.OrderItem{{ProductID: p.ID, Quantity: 2}}

	first, err := s.PlaceOrder(ctx, "retry-me", "ana@example.com", items)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.PlaceOrder(ctx, "retry-me", "ana@example.com", items)
	if err != nil || second.ID != first.ID {
		t.Fatalf("retry made a new order: %v %v", second, err)
	}
	if got, _ := s.GetProduct(ctx, p.ID); got.Stock != 8 {
		t.Fatalf("stock = %d, want 8 (taken once)", got.Stock)
	}
	_, err = s.PlaceOrder(ctx, "retry-me", "ana@example.com", []inventory.OrderItem{{ProductID: p.ID, Quantity: 3}})
	if !errors.Is(err, inventory.ErrIdempotencyKeyReused) {
		t.Fatalf("want ErrIdempotencyKeyReused, got %v", err)
	}
}

func TestCustomerEmailIsEncryptedAtRest(t *testing.T) {
	s := testmongo.Store(t)
	p := product(t, s, "BAG", 900, 1)
	order, err := s.PlaceOrder(ctx, "k", "ana@example.com", []inventory.OrderItem{{ProductID: p.ID, Quantity: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if string(order.EmailSealed) == "ana@example.com" || len(order.EmailSealed) < 30 {
		t.Fatal("email stored in plain text")
	}
	got, err := s.GetOrder(ctx, order.ID)
	if err != nil || got.CustomerEmail != "ana@example.com" {
		t.Fatalf("read back: %+v %v", got, err)
	}
}

// The last units of a product go to exactly as many buyers as there are units,
// however many orders arrive at once.
func TestConcurrentOrdersNeverOversell(t *testing.T) {
	s := testmongo.Store(t)
	p := product(t, s, "HOT", 1000, 10)

	var wg sync.WaitGroup
	var placed, refused atomic.Int64
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.PlaceOrder(ctx, fmt.Sprintf("buyer-%d", i), "x@example.com",
				[]inventory.OrderItem{{ProductID: p.ID, Quantity: 1}})
			var short *inventory.InsufficientStockError
			switch {
			case err == nil:
				placed.Add(1)
			case errors.As(err, &short):
				refused.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	got, _ := s.GetProduct(ctx, p.ID)
	if placed.Load() != 10 || refused.Load() != 30 || got.Stock != 0 {
		t.Fatalf("placed %d, refused %d, stock %d", placed.Load(), refused.Load(), got.Stock)
	}
}

func TestListProductsPagesByID(t *testing.T) {
	s := testmongo.Store(t)
	for i := range 5 {
		product(t, s, fmt.Sprintf("P%d", i), 100, 0)
	}
	page1, _ := s.ListProducts(ctx, nil, 3)
	page2, _ := s.ListProducts(ctx, &page1[2].ID, 3)
	if len(page1) != 3 || len(page2) != 2 || page2[0].SKU != "P3" {
		t.Fatalf("pages: %d then %d", len(page1), len(page2))
	}
}
