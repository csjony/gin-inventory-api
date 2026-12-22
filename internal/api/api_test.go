package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/csjony/gin-inventory-api/internal/api"
	"github.com/csjony/gin-inventory-api/internal/testmongo"
)

func newServer(t *testing.T) http.Handler {
	gin.SetMode(gin.TestMode)
	return api.NewRouter(testmongo.Store(t), slog.New(slog.NewTextHandler(io.Discard, nil)), false)
}

func do(t *testing.T, h http.Handler, method, path string, body any, headers ...string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestProductAndOrderFlow(t *testing.T) {
	h := newServer(t)

	code, p := do(t, h, "POST", "/v1/products", map[string]any{"sku": "kb-1", "name": "Keyboard", "price_cents": 4500, "stock": 2})
	if code != http.StatusCreated || p["sku"] != "KB-1" {
		t.Fatalf("create: %d %v", code, p)
	}
	id := p["id"].(string)

	if code, _ := do(t, h, "POST", "/v1/products", map[string]any{"sku": "KB-1", "name": "Again"}); code != http.StatusConflict {
		t.Fatalf("duplicate sku: %d", code)
	}

	order := map[string]any{"customer_email": "ana@example.com", "items": []map[string]any{{"product_id": id, "quantity": 2}}}
	if code, _ := do(t, h, "POST", "/v1/orders", order); code != http.StatusBadRequest {
		t.Fatalf("missing idempotency key: %d", code)
	}
	code, o := do(t, h, "POST", "/v1/orders", order, "Idempotency-Key", "abc")
	if code != http.StatusCreated || o["total_cents"].(float64) != 9000 || o["customer_email"] != "ana@example.com" {
		t.Fatalf("order: %d %v", code, o)
	}
	if _, has := o["email_sealed"]; has {
		t.Fatal("ciphertext leaked into the response")
	}

	order["items"] = []map[string]any{{"product_id": id, "quantity": 1}}
	code, short := do(t, h, "POST", "/v1/orders", order, "Idempotency-Key", "def")
	if code != http.StatusConflict || short["sku"] != "KB-1" || short["available"].(float64) != 0 {
		t.Fatalf("out of stock: %d %v", code, short)
	}

	if code, got := do(t, h, "GET", "/v1/orders/"+o["id"].(string), nil); code != http.StatusOK || got["customer_email"] != "ana@example.com" {
		t.Fatalf("get order: %d %v", code, got)
	}
}

func TestValidationAndNotFound(t *testing.T) {
	h := newServer(t)
	cases := []struct {
		method, path string
		body         any
		want         int
	}{
		{"POST", "/v1/products", map[string]any{"sku": "X"}, http.StatusBadRequest},
		{"POST", "/v1/products", map[string]any{"sku": "X", "name": "Y", "price_cents": -1}, http.StatusBadRequest},
		{"GET", "/v1/products/not-an-id", nil, http.StatusNotFound},
		{"GET", "/v1/products/000000000000000000000000", nil, http.StatusNotFound},
		{"GET", "/v1/products?limit=0", nil, http.StatusBadRequest},
		{"PATCH", "/v1/products/000000000000000000000000", map[string]any{"version": 1, "name": "Z"}, http.StatusNotFound},
	}
	for _, c := range cases {
		if code, body := do(t, h, c.method, c.path, c.body); code != c.want {
			t.Errorf("%s %s: got %d %v, want %d", c.method, c.path, code, body, c.want)
		}
	}
}

func TestRequestIDAndHealth(t *testing.T) {
	h := newServer(t)
	req := httptest.NewRequest("GET", "/healthz", nil)
	req.Header.Set("X-Request-Id", "trace-123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Request-Id") != "trace-123" {
		t.Fatalf("health: %d, request id %q", rec.Code, rec.Header().Get("X-Request-Id"))
	}
}

func TestWebAppAndOrderList(t *testing.T) {
	h := newServer(t)
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("Stockroom")) {
		t.Fatalf("GET /: %d", rec.Code)
	}
	if code, body := do(t, h, "GET", "/config", nil); code != http.StatusOK || body["demo"] != false {
		t.Fatalf("GET /config: %d %v", code, body)
	}
	code, body := do(t, h, "GET", "/v1/orders", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /v1/orders: %d", code)
	}
	if list, ok := body["data"].([]any); !ok || len(list) != 0 {
		t.Fatalf("orders: %v", body["data"])
	}
}
