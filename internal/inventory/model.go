// Package inventory holds the products, stock and orders, and the rules that keep stock correct.
package inventory

import (
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type Product struct {
	ID         bson.ObjectID `bson:"_id" json:"id"`
	SKU        string        `bson:"sku" json:"sku"`
	Name       string        `bson:"name" json:"name"`
	PriceCents int64         `bson:"price_cents" json:"price_cents"`
	Stock      int64         `bson:"stock" json:"stock"`
	// Version goes up on every change, so clients can update without overwriting each other.
	Version   int64     `bson:"version" json:"version"`
	CreatedAt time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt time.Time `bson:"updated_at" json:"updated_at"`
}

// StockMovement is the audit trail: every change to stock has one, written in the same transaction.
type StockMovement struct {
	ID        bson.ObjectID  `bson:"_id" json:"id"`
	ProductID bson.ObjectID  `bson:"product_id" json:"product_id"`
	Delta     int64          `bson:"delta" json:"delta"`
	Reason    string         `bson:"reason" json:"reason"`
	OrderID   *bson.ObjectID `bson:"order_id,omitempty" json:"order_id,omitempty"`
	At        time.Time      `bson:"at" json:"at"`
}

type OrderLine struct {
	ProductID  bson.ObjectID `bson:"product_id" json:"product_id"`
	SKU        string        `bson:"sku" json:"sku"`
	Quantity   int64         `bson:"quantity" json:"quantity"`
	PriceCents int64         `bson:"price_cents" json:"price_cents"`
}

type Order struct {
	ID             bson.ObjectID `bson:"_id" json:"id"`
	IdempotencyKey string        `bson:"idempotency_key" json:"-"`
	Lines          []OrderLine   `bson:"lines" json:"lines"`
	TotalCents     int64         `bson:"total_cents" json:"total_cents"`
	// CustomerEmail is only ever stored encrypted (EmailSealed); it's filled in on read.
	CustomerEmail string    `bson:"-" json:"customer_email"`
	EmailSealed   []byte    `bson:"email_sealed" json:"-"`
	CreatedAt     time.Time `bson:"created_at" json:"created_at"`
}

type NewProduct struct {
	SKU        string
	Name       string
	PriceCents int64
	Stock      int64
}

type ProductChanges struct {
	Name       *string
	PriceCents *int64
}

type OrderItem struct {
	ProductID bson.ObjectID
	Quantity  int64
}

var (
	ErrNotFound             = errors.New("not found")
	ErrDuplicateSKU         = errors.New("a product with this SKU already exists")
	ErrVersionClash         = errors.New("the product changed since you read it; fetch it again and retry")
	ErrIdempotencyKeyReused = errors.New("this idempotency key was used for a different order")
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
