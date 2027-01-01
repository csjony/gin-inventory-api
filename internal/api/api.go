// Package api exposes the inventory over HTTP with Gin.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	sentrygin "github.com/getsentry/sentry-go/gin"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/csjony/gin-inventory-api/internal/inventory"
	"github.com/csjony/gin-inventory-api/internal/web"
)

type Server struct {
	store  *inventory.Store
	logger *slog.Logger
	demo   bool
	keys   *Keys
}

// Option changes what the router offers beyond the API.
type Option func(*Server)

// WithDemo marks the public demo: the web app says the data is made up, and no key is needed.
func WithDemo(on bool) Option { return func(s *Server) { s.demo = on } }

// WithKeys sets who may call the API. Without it, or the demo, every call is refused.
func WithKeys(k *Keys) Option { return func(s *Server) { s.keys = k } }

// NewRouter builds the HTTP handler. With sentryEnabled, panics and server errors are sent
// to Sentry with the request attached.
func NewRouter(store *inventory.Store, logger *slog.Logger, sentryEnabled bool, opts ...Option) *gin.Engine {
	s := &Server{store: store, logger: logger, keys: &Keys{}}
	for _, o := range opts {
		o(s)
	}
	r := gin.New()
	_ = r.SetTrustedProxies(nil) // nothing here reads the client's address
	r.Use(requestID(), accessLog(logger), headers(), limits())
	if sentryEnabled {
		r.Use(sentrygin.New(sentrygin.Options{Repanic: true}))
	}
	r.Use(gin.CustomRecovery(func(c *gin.Context, _ any) {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}))

	r.GET("/healthz", s.health)
	r.GET("/config", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"demo": s.demo}) })
	// A small web app on top of the API, served from files embedded in the binary.
	r.GET("/", func(c *gin.Context) { c.FileFromFS("/", http.FS(web.FS)) })
	r.StaticFS("/static", http.FS(web.FS))

	v1 := r.Group("/v1", s.signedIn())
	sales, floor, manage := only(Sales), only(Warehouse), only()
	v1.GET("/me", func(c *gin.Context) { c.JSON(http.StatusOK, caller(c)) })
	v1.POST("/products", manage, s.createProduct)
	v1.GET("/products", s.listProducts)
	v1.GET("/products/:id", s.getProduct)
	v1.PATCH("/products/:id", manage, s.updateProduct)
	v1.POST("/products/:id/stock", floor, s.adjustStock)
	v1.GET("/products/:id/movements", s.movements)
	v1.POST("/products/:id/count", floor, s.countStock)
	v1.GET("/products/:id/history", s.productHistory)
	v1.POST("/orders", sales, s.placeOrder)
	v1.GET("/orders", s.listOrders)
	v1.GET("/orders/:id", s.getOrder)
	v1.POST("/orders/:id/status", only(Sales, Warehouse), s.setOrderStatus)
	v1.GET("/stock", s.stockLevels)
	v1.GET("/dashboard", manage, s.dashboard)
	v1.GET("/suppliers", s.listSuppliers)
	v1.POST("/suppliers", manage, s.createSupplier)
	v1.GET("/purchase-orders", s.listPOs)
	v1.POST("/purchase-orders", manage, s.createPO)
	v1.GET("/purchase-orders/:id", s.getPO)
	v1.POST("/purchase-orders/:id/submit", manage, s.submitPO)
	v1.POST("/purchase-orders/:id/receive", floor, s.receivePO)
	v1.POST("/purchase-orders/:id/cancel", manage, s.cancelPO)
	v1.GET("/reorder-suggestions", manage, s.reorderSuggestions)
	return r
}

func (s *Server) health(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

type createProductBody struct {
	SKU          string `json:"sku" binding:"required,max=64"`
	Name         string `json:"name" binding:"required,max=200"`
	PriceCents   int64  `json:"price_cents" binding:"min=0"`
	Stock        int64  `json:"stock" binding:"min=0"`
	Category     string `json:"category" binding:"max=60"`
	CostCents    int64  `json:"cost_cents" binding:"min=0"`
	ReorderPoint int64  `json:"reorder_point" binding:"min=0"`
	ReorderQty   int64  `json:"reorder_qty" binding:"min=0"`
	SupplierID   string `json:"supplier_id"`
	Bin          string `json:"bin" binding:"max=20"`
}

func (s *Server) createProduct(c *gin.Context) {
	var body createProductBody
	if !bind(c, &body) {
		return
	}
	in := inventory.NewProduct{
		SKU: body.SKU, Name: body.Name, PriceCents: body.PriceCents, Stock: body.Stock, Category: body.Category,
		CostCents: body.CostCents, ReorderPoint: body.ReorderPoint, ReorderQty: body.ReorderQty, Bin: body.Bin,
	}
	if body.SupplierID != "" {
		id, err := bson.ObjectIDFromHex(body.SupplierID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "supplier_id must be a supplier id"})
			return
		}
		in.SupplierID = &id
	}
	p, err := s.store.CreateProduct(c.Request.Context(), in)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, p)
}

func (s *Server) listProducts(c *gin.Context) {
	limit := int64(50)
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 || n > 200 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be between 1 and 200"})
			return
		}
		limit = n
	}
	var after *bson.ObjectID
	if raw := c.Query("after"); raw != "" {
		id, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "after must be a product id"})
			return
		}
		after = &id
	}

	products, err := s.store.ListProducts(c.Request.Context(), after, limit)
	if err != nil {
		s.fail(c, err)
		return
	}
	resp := gin.H{"data": products, "next": nil}
	if int64(len(products)) == limit {
		resp["next"] = products[len(products)-1].ID.Hex()
	}
	c.JSON(http.StatusOK, resp)
}

func (s *Server) getProduct(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	p, err := s.store.GetProduct(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

type updateProductBody struct {
	Version      int64   `json:"version" binding:"required,min=1"`
	Name         *string `json:"name" binding:"omitempty,max=200"`
	PriceCents   *int64  `json:"price_cents"`
	CostCents    *int64  `json:"cost_cents"`
	Category     *string `json:"category" binding:"omitempty,max=60"`
	ReorderPoint *int64  `json:"reorder_point"`
	ReorderQty   *int64  `json:"reorder_qty"`
	Bin          *string `json:"bin" binding:"omitempty,max=20"`
	SupplierID   *string `json:"supplier_id"`
}

func (s *Server) updateProduct(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body updateProductBody
	if !bind(c, &body) {
		return
	}
	ch := inventory.ProductChanges{
		Name: body.Name, PriceCents: body.PriceCents, CostCents: body.CostCents, Category: body.Category,
		ReorderPoint: body.ReorderPoint, ReorderQty: body.ReorderQty, Bin: body.Bin,
	}
	if body.SupplierID != nil {
		sid, err := bson.ObjectIDFromHex(*body.SupplierID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "supplier_id must be a supplier id"})
			return
		}
		ch.SupplierID = &sid
	}
	p, err := s.store.UpdateProduct(c.Request.Context(), id, body.Version, ch)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

type adjustStockBody struct {
	Delta  int64  `json:"delta" binding:"required"`
	Reason string `json:"reason" binding:"required,max=200"`
	// Version is the product as the caller read it; 0 skips the check.
	Version int64 `json:"version" binding:"min=0"`
}

func (s *Server) adjustStock(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body adjustStockBody
	if !bind(c, &body) {
		return
	}
	p, err := s.store.AdjustStock(c.Request.Context(), id, body.Delta, body.Reason, body.Version)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (s *Server) movements(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	m, err := s.store.Movements(c.Request.Context(), id, 100)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": m})
}

type orderBody struct {
	CustomerEmail string `json:"customer_email" binding:"required,email,max=254"`
	Channel       string `json:"channel"`
	Items         []struct {
		ProductID string `json:"product_id" binding:"required"`
		Quantity  int64  `json:"quantity" binding:"required,min=1"`
	} `json:"items" binding:"required,min=1,max=100,dive"`
}

func (s *Server) placeOrder(c *gin.Context) {
	var body orderBody
	if !bind(c, &body) {
		return
	}
	items := make([]inventory.OrderItem, 0, len(body.Items))
	for _, it := range body.Items {
		id, err := bson.ObjectIDFromHex(it.ProductID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "product_id must be a product id"})
			return
		}
		items = append(items, inventory.OrderItem{ProductID: id, Quantity: it.Quantity})
	}

	if body.Channel == "" {
		body.Channel = "web"
	}
	order, err := s.store.PlaceOrderVia(c.Request.Context(), c.GetHeader("Idempotency-Key"), body.CustomerEmail, body.Channel, items)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, seen(c, *order))
}

func (s *Server) listOrders(c *gin.Context) {
	limit := int64(50)
	if n, err := strconv.ParseInt(c.Query("limit"), 10, 64); err == nil && n >= 1 && n <= 500 {
		limit = n
	}
	orders, err := s.store.FindOrders(c.Request.Context(), c.Query("status"), limit)
	if err != nil {
		s.fail(c, err)
		return
	}
	for i := range orders {
		orders[i] = seen(c, orders[i])
	}
	c.JSON(http.StatusOK, gin.H{"data": orders})
}

func (s *Server) getOrder(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	o, err := s.store.GetOrder(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, seen(c, *o))
}

// fail maps domain errors to status codes. Anything unexpected is a 500, logged and sent to Sentry.
func (s *Server) fail(c *gin.Context, err error) {
	var short *inventory.InsufficientStockError
	var invalid *inventory.ValidationError
	switch {
	case errors.As(err, &short):
		c.JSON(http.StatusConflict, gin.H{
			"error": short.Error(), "sku": short.SKU, "requested": short.Requested, "available": short.Available,
		})
	case errors.As(err, &invalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": invalid.Msg})
	case errors.Is(err, inventory.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.Is(err, inventory.ErrDuplicateSKU), errors.Is(err, inventory.ErrVersionClash),
		errors.Is(err, inventory.ErrIdempotencyKeyReused), errors.Is(err, inventory.ErrBadTransition):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		s.logger.Error("request failed", "request_id", c.GetString("request_id"), "error", err)
		if hub := sentrygin.GetHubFromContext(c); hub != nil {
			hub.CaptureException(err)
		} else {
			sentry.CaptureException(err)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

func bind(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "the request body is too large"})
			return false
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body", "detail": explain(err)})
		return false
	}
	return true
}

func pathID(c *gin.Context) (bson.ObjectID, bool) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return id, false
	}
	return id, true
}

// explain says what's wrong with a body in the API's words, not in Go's.
func explain(err error) string {
	var fields validator.ValidationErrors
	var wrong *json.UnmarshalTypeError
	switch {
	case errors.As(err, &wrong):
		return wrong.Field + " must be a " + jsonKind(wrong.Type.Kind())
	case errors.As(err, &fields):
		out := make([]string, len(fields))
		for i, f := range fields {
			_, path, _ := strings.Cut(f.Namespace(), ".")
			out[i] = path + " " + map[string]string{
				"required": "is required", "email": "must be an email address",
				"max": "must be at most " + f.Param(), "min": "must be at least " + f.Param(),
				"oneof": "must be one of " + f.Param(),
			}[f.Tag()]
		}
		return strings.Join(out, "; ")
	default:
		return "the body must be valid JSON"
	}
}

func jsonKind(k reflect.Kind) string {
	switch k {
	case reflect.String:
		return "string"
	case reflect.Int64, reflect.Float64:
		return "number"
	case reflect.Bool:
		return "boolean"
	case reflect.Slice:
		return "list"
	default:
		return "JSON object"
	}
}

func init() {
	// Validation errors name fields the way the JSON does.
	if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
		v.RegisterTagNameFunc(func(f reflect.StructField) string {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			return name
		})
	}
}
