package inventory_test

import (
	"errors"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/csjony/gin-inventory-api/internal/inventory"
	"github.com/csjony/gin-inventory-api/internal/testmongo"
)

func supplier(t *testing.T, s *inventory.Store) *inventory.Supplier {
	t.Helper()
	sup, err := s.CreateSupplier(ctx, "Kilnworks", "studio@kilnworks.example", 10)
	if err != nil {
		t.Fatal(err)
	}
	return sup
}

func TestPurchaseOrderIsReceivedInParts(t *testing.T) {
	s := testmongo.Store(t)
	sup := supplier(t, s)
	mug, err := s.CreateProduct(ctx, inventory.NewProduct{SKU: "MUG", Name: "Mug", PriceCents: 1800, CostCents: 600, Stock: 2, SupplierID: &sup.ID})
	if err != nil {
		t.Fatal(err)
	}
	cup := product(t, s, "CUP", 900, 0)

	po, err := s.CreatePurchaseOrder(ctx, sup.ID, []inventory.POItem{{ProductID: mug.ID, Quantity: 24}, {ProductID: cup.ID, Quantity: 10}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if po.Status != inventory.PODraft || po.Number != "PO-1001" || po.TotalCents != 24*600 {
		t.Fatalf("draft: %+v", po)
	}
	if _, err := s.ReceivePurchaseOrder(ctx, po.ID, nil, 0); !errors.Is(err, inventory.ErrBadTransition) {
		t.Fatalf("receiving a draft: %v", err)
	}
	po, err = s.SubmitPurchaseOrder(ctx, po.ID)
	if err != nil || po.Status != inventory.POOrdered || po.ExpectedAt == nil || po.ExpectedAt.Sub(*po.OrderedAt) != 10*24*time.Hour {
		t.Fatalf("submit: %v %+v", err, po)
	}

	// More than was ordered is refused, and nothing changes.
	if _, err := s.ReceivePurchaseOrder(ctx, po.ID, map[bson.ObjectID]int64{mug.ID: 25}, 0); err == nil {
		t.Fatal("received more than ordered")
	}
	po, err = s.ReceivePurchaseOrder(ctx, po.ID, map[bson.ObjectID]int64{mug.ID: 20}, 0)
	if err != nil || po.Status != inventory.POPartiallyReceived {
		t.Fatalf("partial: %v %+v", err, po)
	}
	if _, err := s.CancelPurchaseOrder(ctx, po.ID); !errors.Is(err, inventory.ErrBadTransition) {
		t.Fatalf("cancelling a part-received order: %v", err)
	}
	levels, _ := s.StockLevels(ctx)
	for _, l := range levels {
		if l.Product.SKU == "MUG" && (l.Product.Stock != 22 || l.Inbound != 4) {
			t.Fatalf("mug after part delivery: stock %d inbound %d", l.Product.Stock, l.Inbound)
		}
	}

	po, err = s.ReceivePurchaseOrder(ctx, po.ID, nil, 0) // the rest
	if err != nil || po.Status != inventory.POReceived || po.ReceivedAt == nil {
		t.Fatalf("rest: %v %+v", err, po)
	}
	m, _ := s.Movements(ctx, mug.ID, 10)
	if len(m) != 3 || m[0].Kind != inventory.MovementReceipt || m[0].Delta != 4 || m[0].StockAfter != 26 || m[0].PurchaseOrderID == nil {
		t.Fatalf("movements: %+v", m)
	}
	if c, _ := s.GetProduct(ctx, cup.ID); c.Stock != 10 {
		t.Fatalf("cup stock %d", c.Stock)
	}
}

func TestCancellingAnOrderPutsStockBack(t *testing.T) {
	s := testmongo.Store(t)
	p := product(t, s, "BEANS", 1400, 5)
	o, err := s.PlaceOrder(ctx, "k1", "ana@example.com", []inventory.OrderItem{{ProductID: p.ID, Quantity: 3}})
	if err != nil || o.Status != inventory.OrderPlaced || o.Number != "SO-10001" {
		t.Fatalf("place: %v %+v", err, o)
	}
	if _, err := s.SetOrderStatus(ctx, o.ID, inventory.OrderShipped); !errors.Is(err, inventory.ErrBadTransition) {
		t.Fatalf("placed straight to shipped: %v", err)
	}
	o, err = s.SetOrderStatus(ctx, o.ID, inventory.OrderPacked)
	if err != nil || o.Status != inventory.OrderPacked || o.StatusAt[inventory.OrderPacked].IsZero() {
		t.Fatalf("pack: %v %+v", err, o)
	}
	if _, err := s.SetOrderStatus(ctx, o.ID, inventory.OrderCancelled); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetProduct(ctx, p.ID); got.Stock != 5 {
		t.Fatalf("stock after cancel: %d", got.Stock)
	}
	// Cancelling twice must not put the stock back twice.
	if _, err := s.SetOrderStatus(ctx, o.ID, inventory.OrderCancelled); !errors.Is(err, inventory.ErrBadTransition) {
		t.Fatalf("second cancel: %v", err)
	}
	if got, _ := s.GetProduct(ctx, p.ID); got.Stock != 5 {
		t.Fatalf("stock after second cancel: %d", got.Stock)
	}
}

func TestStockCountRecordsTheDifference(t *testing.T) {
	s := testmongo.Store(t)
	p := product(t, s, "CUP", 900, 12)
	got, diff, err := s.CountStock(ctx, p.ID, 10, "two broken")
	if err != nil || got.Stock != 10 || diff != -2 {
		t.Fatalf("count: %v %+v %d", err, got, diff)
	}
	m, _ := s.Movements(ctx, p.ID, 1)
	if m[0].Kind != inventory.MovementCount || m[0].Delta != -2 || m[0].Reason != "stock count: two broken" {
		t.Fatalf("movement: %+v", m[0])
	}
}

func TestReorderSuggestionsCountWhatIsOnTheWay(t *testing.T) {
	s := testmongo.Store(t)
	sup := supplier(t, s)
	low, _ := s.CreateProduct(ctx, inventory.NewProduct{SKU: "LOW", Name: "Low", CostCents: 100, Stock: 3, ReorderPoint: 5, ReorderQty: 12, SupplierID: &sup.ID})
	_, _ = s.CreateProduct(ctx, inventory.NewProduct{SKU: "FINE", Name: "Fine", CostCents: 100, Stock: 30, ReorderPoint: 5, ReorderQty: 12, SupplierID: &sup.ID})
	covered, _ := s.CreateProduct(ctx, inventory.NewProduct{SKU: "COVERED", Name: "Covered", CostCents: 100, Stock: 1, ReorderPoint: 5, ReorderQty: 12, SupplierID: &sup.ID})
	po, _ := s.CreatePurchaseOrder(ctx, sup.ID, []inventory.POItem{{ProductID: covered.ID, Quantity: 12}}, "")
	if _, err := s.SubmitPurchaseOrder(ctx, po.ID); err != nil {
		t.Fatal(err)
	}

	groups, err := s.ReorderSuggestions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Lines) != 1 || groups[0].Lines[0].Product.ID != low.ID || groups[0].Lines[0].Suggest != 12 {
		t.Fatalf("suggestions: %+v", groups)
	}
}

func TestHistoryAndDashboard(t *testing.T) {
	s := testmongo.Store(t)
	start := time.Now().UTC().AddDate(0, 0, -3)
	p, err := s.At(start).CreateProduct(ctx, inventory.NewProduct{SKU: "BEANS", Name: "Beans", PriceCents: 1500, CostCents: 500, Stock: 20, ReorderPoint: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.At(start.AddDate(0, 0, 1)).PlaceOrder(ctx, "a", "a@example.com", []inventory.OrderItem{{ProductID: p.ID, Quantity: 4}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlaceOrderVia(ctx, "b", "b@example.com", "shop", []inventory.OrderItem{{ProductID: p.ID, Quantity: 2}}); err != nil {
		t.Fatal(err)
	}

	h, err := s.ProductHistory(ctx, p.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if h[6].Stock != 14 || h[6].Sold != 2 || h[4].Stock != 16 || h[4].Sold != 4 || h[3].Stock != 20 || h[2].Stock != 0 {
		t.Fatalf("history: %+v", h)
	}

	d, err := s.Dashboard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d.Revenue30dCents != 6*1500 || d.Margin30dCents != 6*1000 || d.Orders30d != 2 || d.StockCostCents != 14*500 ||
		d.ToPack != 2 || len(d.Days) != 30 || d.Channels["shop"] != 3000 || d.Top[0].Units != 6 {
		t.Fatalf("dashboard: %+v", d)
	}
}
