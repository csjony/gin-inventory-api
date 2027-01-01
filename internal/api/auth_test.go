package api_test

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/csjony/gin-inventory-api/internal/api"
	"github.com/csjony/gin-inventory-api/internal/testmongo"
)

func TestEveryRouteNeedsAKey(t *testing.T) {
	h, _ := newServerWithKeys(t)
	// No keys at all is not an open door either.
	unset := api.NewRouter(testmongo.Store(t), slog.New(slog.NewTextHandler(io.Discard, nil)), false)
	for _, r := range unset.Routes() {
		if !strings.HasPrefix(r.Path, "/v1/") {
			continue
		}
		path := strings.ReplaceAll(r.Path, ":id", "000000000000000000000000")
		for _, auth := range []string{"", "Bearer ", "Bearer wrong", "Basic abc"} {
			if code, _ := do(t, h, r.Method, path, nil, "Authorization", auth); code != http.StatusUnauthorized {
				t.Errorf("%s %s with %q: %d, want 401", r.Method, path, auth, code)
			}
		}
		if code, _ := do(t, unset, r.Method, path, nil); code != http.StatusUnauthorized {
			t.Errorf("%s %s with no keys configured: %d, want 401", r.Method, path, code)
		}
	}
}

func TestRolesAndWhatTheySee(t *testing.T) {
	h, key := newServerWithKeys(t)
	as := func(role api.Role, method, path string, body any, headers ...string) (int, map[string]any) {
		t.Helper()
		return do(t, h, method, path, body, append(headers, "Authorization", "Bearer "+key[role])...)
	}

	product := map[string]any{"sku": "mug", "name": "Mug", "price_cents": 1200, "stock": 10}
	for _, role := range []api.Role{api.Sales, api.Warehouse} {
		if code, _ := as(role, "POST", "/v1/products", product); code != http.StatusForbidden {
			t.Errorf("%s created a product: %d", role, code)
		}
		if code, _ := as(role, "GET", "/v1/dashboard", nil); code != http.StatusForbidden {
			t.Errorf("%s read the margins: %d", role, code)
		}
	}
	_, p := as(api.Manager, "POST", "/v1/products", product)
	id := p["id"].(string)

	order := map[string]any{"customer_email": "ana@example.com", "items": []map[string]any{{"product_id": id, "quantity": 1}}}
	if code, _ := as(api.Warehouse, "POST", "/v1/orders", order, "Idempotency-Key", "k1"); code != http.StatusForbidden {
		t.Errorf("the warehouse placed an order: %d", code)
	}
	code, o := as(api.Sales, "POST", "/v1/orders", order, "Idempotency-Key", "k1")
	if code != http.StatusCreated || o["customer_email"] != "ana@example.com" {
		t.Fatalf("sales: %d %v", code, o)
	}
	if code, _ := as(api.Sales, "POST", "/v1/products/"+id+"/stock", map[string]any{"delta": 5, "reason": "found"}); code != http.StatusForbidden {
		t.Errorf("sales changed the stock: %d", code)
	}

	// The warehouse packs the order without learning whose it is.
	_, list := as(api.Warehouse, "GET", "/v1/orders", nil)
	if got := list["data"].([]any)[0].(map[string]any)["customer_email"]; got != "a•••@example.com" {
		t.Errorf("the warehouse sees %v", got)
	}
	code, o = as(api.Warehouse, "POST", "/v1/orders/"+o["id"].(string)+"/status", map[string]any{"status": "packed"})
	if code != http.StatusOK || o["customer_email"] != "a•••@example.com" {
		t.Errorf("packing: %d %v", code, o)
	}

	// Every change says who made it.
	as(api.Warehouse, "POST", "/v1/products/"+id+"/count", map[string]any{"counted": 8})
	_, moves := as(api.Manager, "GET", "/v1/products/"+id+"/movements", nil)
	var by []string
	for _, m := range moves["data"].([]any) {
		by = append(by, m.(map[string]any)["by"].(string))
	}
	if fmt.Sprint(by) != "[the-warehouse the-sales the-manager]" {
		t.Errorf("changes were made by %v", by)
	}
}

func TestRetriesDoNotChangeStockTwice(t *testing.T) {
	h := newServer(t)
	_, p := do(t, h, "POST", "/v1/products", map[string]any{"sku": "tin", "name": "Tin", "stock": 10, "cost_cents": 300})
	id := p["id"].(string)
	adjust := map[string]any{"delta": -2, "reason": "dented", "version": p["version"]}
	if code, _ := do(t, h, "POST", "/v1/products/"+id+"/stock", adjust); code != http.StatusOK {
		t.Fatalf("adjust: %d", code)
	}
	// The answer got lost and the client sends the same request again.
	if code, _ := do(t, h, "POST", "/v1/products/"+id+"/stock", adjust); code != http.StatusConflict {
		t.Fatalf("the same change twice: %d, want 409", code)
	}

	_, sup := do(t, h, "POST", "/v1/suppliers", map[string]any{"name": "Tinworks"})
	_, po := do(t, h, "POST", "/v1/purchase-orders", map[string]any{"supplier_id": sup["id"], "submit": true, "lines": []map[string]any{{"product_id": id, "quantity": 12}}})
	receive := map[string]any{"lines": map[string]any{id: 5}, "version": po["version"]}
	path := "/v1/purchase-orders/" + po["id"].(string) + "/receive"
	if code, _ := do(t, h, "POST", path, receive); code != http.StatusOK {
		t.Fatalf("receive: %d", code)
	}
	if code, _ := do(t, h, "POST", path, receive); code != http.StatusConflict {
		t.Fatalf("the same delivery twice: %d, want 409", code)
	}
	if _, p = do(t, h, "GET", "/v1/products/"+id, nil); p["stock"].(float64) != 13 {
		t.Fatalf("stock = %v, want 13", p["stock"])
	}
}

func TestAnIdempotencyKeyDoesNotRevealSomeoneElsesOrder(t *testing.T) {
	h := newServer(t)
	_, p := do(t, h, "POST", "/v1/products", map[string]any{"sku": "tin", "name": "Tin", "stock": 10})
	items := []map[string]any{{"product_id": p["id"], "quantity": 1}}
	do(t, h, "POST", "/v1/orders", map[string]any{"customer_email": "ana@example.com", "items": items}, "Idempotency-Key", "1")
	code, body := do(t, h, "POST", "/v1/orders", map[string]any{"customer_email": "ben@example.com", "items": items}, "Idempotency-Key", "1")
	if code != http.StatusConflict || body["customer_email"] != nil {
		t.Fatalf("got %d %v, want a 409 that says nothing about the first order", code, body)
	}
}

func TestBodiesAreLimitedAndErrorsReadable(t *testing.T) {
	h := newServer(t)
	if code, _ := do(t, h, "POST", "/v1/products", map[string]any{"sku": "x", "name": strings.Repeat("x", 2<<20)}); code != http.StatusRequestEntityTooLarge {
		t.Errorf("2 MB body: %d, want 413", code)
	}
	for want, body := range map[string]map[string]any{
		"name is required; price_cents must be at least 0": {"sku": "x", "price_cents": -1},
		"stock must be a number":                           {"sku": "x", "name": "y", "stock": "ten"},
	} {
		if code, got := do(t, h, "POST", "/v1/products", body); code != http.StatusBadRequest || got["detail"] != want {
			t.Errorf("got %d %q, want %q", code, got["detail"], want)
		}
	}
	// Totals must fit in an int64 of cents.
	if code, _ := do(t, h, "POST", "/v1/products", map[string]any{"sku": "x", "name": "y", "price_cents": int64(1) << 60}); code != http.StatusBadRequest {
		t.Errorf("absurd price: %d, want 400", code)
	}
}

func TestParseKeys(t *testing.T) {
	_, good, err := api.NewKey("till-1", api.Sales)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"till-1", "till-1:sales:abcd", strings.Replace(good, "sales", "owner", 1), ":sales:" + good[len("till-1:sales:"):]} {
		if _, err := api.ParseKeys(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, _, err := api.NewKey("Bad Name", api.Sales); err == nil {
		t.Error("accepted a name with a space")
	}
}
