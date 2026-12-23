package demo

import (
	"crypto/rand"
	"encoding/base64"
	"slices"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/csjony/gin-inventory-api/internal/fieldcrypt"
	"github.com/csjony/gin-inventory-api/internal/inventory"
)

// The simulation runs without a database, so the story can be checked quickly.
func TestSimulationTellsAConsistentStory(t *testing.T) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	cipher, err := fieldcrypt.New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{
		time.Date(2026, 12, 23, 14, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 23, 2, 10, 0, 0, time.UTC),
		time.Date(2027, 3, 1, 22, 50, 0, 0, time.UTC),
	} {
		checkStory(t, now, cipher)
	}
}

func checkStory(t *testing.T, now time.Time, cipher encrypter) {
	t.Helper()
	s, err := simulate(now, cipher)
	if err != nil {
		t.Fatal(err)
	}

	// Replaying each product's movements in time order gives its stock, never below zero.
	byProduct := map[bson.ObjectID][]inventory.StockMovement{}
	for _, m := range s.movements {
		if m.At.After(now) {
			t.Fatalf("movement in the future: %+v", m)
		}
		byProduct[m.ProductID] = append(byProduct[m.ProductID], m)
	}
	for _, p := range s.products {
		ms := byProduct[p.ID]
		slices.SortStableFunc(ms, func(a, b inventory.StockMovement) int { return a.At.Compare(b.At) })
		level := int64(0)
		for _, m := range ms {
			level += m.Delta
			if level < 0 || m.StockAfter != level {
				t.Fatalf("%s: stock_after %d, replayed %d at %v (%s)", p.SKU, m.StockAfter, level, m.At, m.Reason)
			}
		}
		if level != p.Stock {
			t.Fatalf("%s: stock %d, movements add up to %d", p.SKU, p.Stock, level)
		}
	}

	stock := map[string]inventory.Product{}
	low := 0
	for i, p := range s.products {
		stock[p.SKU] = p
		if p.Stock > 0 && p.Stock <= p.ReorderPoint && p.Stock+s.inbound[i] <= p.ReorderPoint {
			low++
		}
	}
	toReorder := 0
	for i, p := range s.products {
		if p.Stock+s.inbound[i] <= p.ReorderPoint {
			toReorder++
		}
	}
	if toReorder == 0 {
		t.Error("nothing to reorder today")
	}
	if stock["KETTLE-GOOSE"].Stock != 0 {
		t.Errorf("the kettles should be sold out, have %d", stock["KETTLE-GOOSE"].Stock)
	}
	if low < 1 || low > 6 {
		t.Errorf("want a few products at their reorder point, got %d", low)
	}
	if n := len(s.orders); n < 1000 || n > 2500 {
		t.Errorf("%d orders over 90 days", n)
	}
	statuses := map[string]int{}
	for _, o := range s.orders {
		statuses[o.Status]++
	}
	if statuses[inventory.OrderPlaced]+statuses[inventory.OrderPacked] == 0 || statuses[inventory.OrderCancelled] == 0 {
		t.Errorf("statuses: %v", statuses)
	}
	poStatus := map[string]int{}
	overdue := 0
	for _, po := range s.pos {
		poStatus[po.Status]++
		if po.Status == inventory.POOrdered && po.ExpectedAt.Before(now) {
			overdue++
		}
	}
	if poStatus[inventory.PODraft] != 1 || poStatus[inventory.POPartiallyReceived] != 1 || overdue == 0 || poStatus[inventory.POReceived] < 20 {
		t.Errorf("purchase orders: %v, overdue %d", poStatus, overdue)
	}
	t.Logf("orders %d %v, purchase orders %v, movements %d, low %d", len(s.orders), statuses, poStatus, len(s.movements), low)
}

func TestReorderPointsKeepMostThingsInStock(t *testing.T) {
	key := make([]byte, 32)
	cipher, _ := fieldcrypt.New(base64.StdEncoding.EncodeToString(key))
	s, err := simulate(time.Date(2026, 12, 23, 14, 30, 0, 0, time.UTC), cipher)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, p := range s.products {
		if p.Stock == 0 {
			out = append(out, p.SKU)
		}
		t.Logf("%-16s stock %4d  reorder at %3d, %3d at a time", p.SKU, p.Stock, p.ReorderPoint, p.ReorderQty)
	}
	if len(out) != 1 || out[0] != "KETTLE-GOOSE" {
		t.Errorf("sold out: %v, want only the kettles", out)
	}
}
