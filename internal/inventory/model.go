// Package inventory holds the products, stock and orders, and the rules that keep stock correct.
package inventory

import (
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// The largest price and quantity. An order of 100 lines at both still fits an int64 in cents.
const (
	MaxCents int64 = 100_000_000
	MaxUnits int64 = 1_000_000
)

type Product struct {
	ID         bson.ObjectID `bson:"_id" json:"id"`
	SKU        string        `bson:"sku" json:"sku"`
	Name       string        `bson:"name" json:"name"`
	Category   string        `bson:"category" json:"category"`
	PriceCents int64         `bson:"price_cents" json:"price_cents"`
	// CostCents is what one unit costs to buy in; it values the stock and the margin.
	CostCents int64 `bson:"cost_cents" json:"cost_cents"`
	Stock     int64 `bson:"stock" json:"stock"`
	// At or below ReorderPoint the product needs reordering, ReorderQty at a time.
	ReorderPoint int64          `bson:"reorder_point" json:"reorder_point"`
	ReorderQty   int64          `bson:"reorder_qty" json:"reorder_qty"`
	SupplierID   *bson.ObjectID `bson:"supplier_id,omitempty" json:"supplier_id,omitempty"`
	Bin          string         `bson:"bin" json:"bin"`
	// Version goes up on every change, so clients can update without overwriting each other.
	Version   int64     `bson:"version" json:"version"`
	CreatedAt time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt time.Time `bson:"updated_at" json:"updated_at"`
}

// StockMovement is the audit trail: every change to stock has one, written in the same transaction.
type StockMovement struct {
	ID        bson.ObjectID `bson:"_id" json:"id"`
	ProductID bson.ObjectID `bson:"product_id" json:"product_id"`
	// Kind is one of the Movement* values, Reason the human note.
	Kind  string `bson:"kind" json:"kind"`
	Delta int64  `bson:"delta" json:"delta"`
	// StockAfter is the product's stock right after this change.
	StockAfter      int64          `bson:"stock_after" json:"stock_after"`
	Reason          string         `bson:"reason" json:"reason"`
	OrderID         *bson.ObjectID `bson:"order_id,omitempty" json:"order_id,omitempty"`
	PurchaseOrderID *bson.ObjectID `bson:"purchase_order_id,omitempty" json:"purchase_order_id,omitempty"`
	// By is the name on the API key that made the change.
	By string    `bson:"by,omitempty" json:"by,omitempty"`
	At time.Time `bson:"at" json:"at"`
}

const (
	MovementInitial    = "initial"
	MovementOrder      = "order"
	MovementCancel     = "order_cancelled"
	MovementReceipt    = "receipt"
	MovementAdjustment = "adjustment"
	MovementCount      = "count"
)

// Order statuses. Placed orders take stock; cancelling one gives it back.
const (
	OrderPlaced    = "placed"
	OrderPacked    = "packed"
	OrderShipped   = "shipped"
	OrderCancelled = "cancelled"
)

type OrderLine struct {
	ProductID  bson.ObjectID `bson:"product_id" json:"product_id"`
	SKU        string        `bson:"sku" json:"sku"`
	Name       string        `bson:"name" json:"name"`
	Quantity   int64         `bson:"quantity" json:"quantity"`
	PriceCents int64         `bson:"price_cents" json:"price_cents"`
	// CostCents is copied at the time of the order, so margins stay right when costs change.
	CostCents int64 `bson:"cost_cents" json:"cost_cents"`
}

type Order struct {
	ID             bson.ObjectID `bson:"_id" json:"id"`
	Number         string        `bson:"number" json:"number"`
	IdempotencyKey string        `bson:"idempotency_key" json:"-"`
	Channel        string        `bson:"channel" json:"channel"`
	Status         string        `bson:"status" json:"status"`
	Lines          []OrderLine   `bson:"lines" json:"lines"`
	TotalCents     int64         `bson:"total_cents" json:"total_cents"`
	// StatusAt records when each status was reached.
	StatusAt map[string]time.Time `bson:"status_at" json:"status_at"`
	// CustomerEmail is only ever stored encrypted (EmailSealed); it's filled in on read.
	CustomerEmail string    `bson:"-" json:"customer_email"`
	EmailSealed   []byte    `bson:"email_sealed" json:"-"`
	CreatedAt     time.Time `bson:"created_at" json:"created_at"`
}

type NewProduct struct {
	SKU          string
	Name         string
	PriceCents   int64
	Stock        int64
	Category     string
	CostCents    int64
	ReorderPoint int64
	ReorderQty   int64
	SupplierID   *bson.ObjectID
	Bin          string
}

type ProductChanges struct {
	Name         *string
	PriceCents   *int64
	CostCents    *int64
	Category     *string
	ReorderPoint *int64
	ReorderQty   *int64
	Bin          *string
	SupplierID   *bson.ObjectID
}

// Supplier is a company stock is bought from.
type Supplier struct {
	ID           bson.ObjectID `bson:"_id" json:"id"`
	Name         string        `bson:"name" json:"name"`
	Email        string        `bson:"email" json:"email"`
	LeadTimeDays int64         `bson:"lead_time_days" json:"lead_time_days"`
	CreatedAt    time.Time     `bson:"created_at" json:"created_at"`
}

// Purchase order statuses.
const (
	PODraft             = "draft"
	POOrdered           = "ordered"
	POPartiallyReceived = "partially_received"
	POReceived          = "received"
	POCancelled         = "cancelled"
)

type POLine struct {
	ProductID bson.ObjectID `bson:"product_id" json:"product_id"`
	SKU       string        `bson:"sku" json:"sku"`
	Name      string        `bson:"name" json:"name"`
	Quantity  int64         `bson:"quantity" json:"quantity"`
	Received  int64         `bson:"received" json:"received"`
	CostCents int64         `bson:"cost_cents" json:"cost_cents"`
}

// PurchaseOrder is stock ordered from a supplier. Receiving it adds the stock.
type PurchaseOrder struct {
	ID           bson.ObjectID `bson:"_id" json:"id"`
	Number       string        `bson:"number" json:"number"`
	SupplierID   bson.ObjectID `bson:"supplier_id" json:"supplier_id"`
	SupplierName string        `bson:"supplier_name" json:"supplier_name"`
	Status       string        `bson:"status" json:"status"`
	Lines        []POLine      `bson:"lines" json:"lines"`
	TotalCents   int64         `bson:"total_cents" json:"total_cents"`
	Note         string        `bson:"note" json:"note"`
	CreatedAt    time.Time     `bson:"created_at" json:"created_at"`
	OrderedAt    *time.Time    `bson:"ordered_at,omitempty" json:"ordered_at,omitempty"`
	ExpectedAt   *time.Time    `bson:"expected_at,omitempty" json:"expected_at,omitempty"`
	ReceivedAt   *time.Time    `bson:"received_at,omitempty" json:"received_at,omitempty"`
	// Version guards status changes against two people acting at once.
	Version int64 `bson:"version" json:"version"`
}

type POItem struct {
	ProductID bson.ObjectID
	Quantity  int64
}

type OrderItem struct {
	ProductID bson.ObjectID
	Quantity  int64
}

var (
	ErrNotFound             = errors.New("not found")
	ErrDuplicateSKU         = errors.New("a product with this SKU already exists")
	ErrVersionClash         = errors.New("this changed since you read it; fetch it again and retry")
	ErrIdempotencyKeyReused = errors.New("this idempotency key was used for a different order")
	ErrBadTransition        = errors.New("that change isn't possible from the current status")
)

// InsufficientStockError names the product that ran short, so clients can tell the customer.
type InsufficientStockError struct {
	SKU       string
	Requested int64
	Available int64
}

func (e *InsufficientStockError) Error() string {
	return "not enough stock for " + e.SKU
}

// ValidationError is a problem with the request that the client can fix.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }
