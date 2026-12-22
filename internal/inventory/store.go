package inventory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/csjony/gin-inventory-api/internal/fieldcrypt"
)

// Store keeps inventory in MongoDB. Changes that touch more than one document run in a
// multi-document transaction, so MongoDB must run as a replica set (one node is enough).
type Store struct {
	client    *mongo.Client
	products  *mongo.Collection
	movements *mongo.Collection
	orders    *mongo.Collection
	cipher    *fieldcrypt.Cipher
	now       func() time.Time
}

func NewStore(client *mongo.Client, dbName string, cipher *fieldcrypt.Cipher) *Store {
	db := client.Database(dbName)
	return &Store{
		client:    client,
		products:  db.Collection("products"),
		movements: db.Collection("stock_movements"),
		orders:    db.Collection("orders"),
		cipher:    cipher,
		now:       func() time.Time { return time.Now().UTC().Truncate(time.Millisecond) },
	}
}

// EnsureIndexes creates the indexes the rules depend on. Safe to run on every start.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	if _, err := s.products.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "sku", Value: 1}},
		Options: options.Index().SetUnique(true),
	}); err != nil {
		return fmt.Errorf("products index: %w", err)
	}
	if _, err := s.movements.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "product_id", Value: 1}, {Key: "at", Value: -1}},
	}); err != nil {
		return fmt.Errorf("movements index: %w", err)
	}
	if _, err := s.orders.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "idempotency_key", Value: 1}},
		Options: options.Index().SetUnique(true),
	}); err != nil {
		return fmt.Errorf("orders index: %w", err)
	}
	return nil
}

func (s *Store) Ping(ctx context.Context) error {
	return s.client.Ping(ctx, nil)
}

func (s *Store) CreateProduct(ctx context.Context, in NewProduct) (*Product, error) {
	in.SKU = strings.ToUpper(strings.TrimSpace(in.SKU))
	in.Name = strings.TrimSpace(in.Name)
	if in.SKU == "" || in.Name == "" {
		return nil, &ValidationError{"sku and name are required"}
	}
	if in.PriceCents < 0 || in.Stock < 0 {
		return nil, &ValidationError{"price_cents and stock can't be negative"}
	}

	now := s.now()
	p := &Product{
		ID: bson.NewObjectID(), SKU: in.SKU, Name: in.Name, PriceCents: in.PriceCents,
		Stock: in.Stock, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		if _, err := s.products.InsertOne(ctx, p); err != nil {
			return err
		}
		if p.Stock > 0 {
			return s.recordMovement(ctx, p.ID, p.Stock, "initial stock", nil)
		}
		return nil
	})
	if mongo.IsDuplicateKeyError(err) {
		return nil, ErrDuplicateSKU
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Store) GetProduct(ctx context.Context, id bson.ObjectID) (*Product, error) {
	var p Product
	err := s.products.FindOne(ctx, bson.M{"_id": id}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &p, err
}

// ListProducts pages by _id: pass the last id of the previous page as after. Unlike skip,
// this stays fast on large collections and doesn't repeat or miss items while data changes.
func (s *Store) ListProducts(ctx context.Context, after *bson.ObjectID, limit int64) ([]Product, error) {
	filter := bson.M{}
	if after != nil {
		filter["_id"] = bson.M{"$gt": *after}
	}
	cur, err := s.products.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}).SetLimit(limit))
	if err != nil {
		return nil, err
	}
	products := []Product{}
	if err := cur.All(ctx, &products); err != nil {
		return nil, err
	}
	return products, nil
}

// UpdateProduct changes name or price only if the product is still at expectedVersion.
func (s *Store) UpdateProduct(ctx context.Context, id bson.ObjectID, expectedVersion int64, ch ProductChanges) (*Product, error) {
	set := bson.M{"updated_at": s.now()}
	if ch.Name != nil {
		name := strings.TrimSpace(*ch.Name)
		if name == "" {
			return nil, &ValidationError{"name can't be empty"}
		}
		set["name"] = name
	}
	if ch.PriceCents != nil {
		if *ch.PriceCents < 0 {
			return nil, &ValidationError{"price_cents can't be negative"}
		}
		set["price_cents"] = *ch.PriceCents
	}

	var p Product
	err := s.products.FindOneAndUpdate(ctx,
		bson.M{"_id": id, "version": expectedVersion},
		bson.M{"$set": set, "$inc": bson.M{"version": 1}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		if _, getErr := s.GetProduct(ctx, id); errors.Is(getErr, ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, ErrVersionClash
	}
	return &p, err
}

// AdjustStock adds or removes stock (a delivery, a count correction, damage). Stock never
// goes below zero: the update only matches while enough is left, so concurrent removals
// can't both succeed on the last unit.
func (s *Store) AdjustStock(ctx context.Context, id bson.ObjectID, delta int64, reason string) (*Product, error) {
	reason = strings.TrimSpace(reason)
	if delta == 0 {
		return nil, &ValidationError{"delta can't be zero"}
	}
	if reason == "" {
		return nil, &ValidationError{"reason is required"}
	}

	var p Product
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		updated, err := s.takeOrAdd(ctx, id, delta)
		if err != nil {
			return err
		}
		p = *updated
		return s.recordMovement(ctx, id, delta, reason, nil)
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) Movements(ctx context.Context, productID bson.ObjectID, limit int64) ([]StockMovement, error) {
	cur, err := s.movements.Find(ctx, bson.M{"product_id": productID},
		options.Find().SetSort(bson.D{{Key: "at", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(limit))
	if err != nil {
		return nil, err
	}
	out := []StockMovement{}
	return out, cur.All(ctx, &out)
}

// PlaceOrder takes stock for every line or for none. Retrying with the same idempotency key
// returns the order that was already placed instead of taking stock twice.
func (s *Store) PlaceOrder(ctx context.Context, idempotencyKey, customerEmail string, items []OrderItem) (*Order, error) {
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	customerEmail = strings.ToLower(strings.TrimSpace(customerEmail))
	if at := strings.IndexByte(customerEmail, '@'); at < 1 || at == len(customerEmail)-1 || len(customerEmail) > 254 {
		return nil, &ValidationError{"customer_email must be an email address"}
	}
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		return nil, &ValidationError{"an Idempotency-Key header of 1 to 200 characters is required"}
	}
	if len(items) == 0 || len(items) > 100 {
		return nil, &ValidationError{"an order needs between 1 and 100 items"}
	}
	merged := map[bson.ObjectID]int64{}
	for _, it := range items {
		if it.Quantity <= 0 {
			return nil, &ValidationError{"each quantity must be at least 1"}
		}
		merged[it.ProductID] += it.Quantity
	}
	// A fixed order keeps concurrent orders from locking the same products in opposite orders.
	ids := make([]bson.ObjectID, 0, len(merged))
	for id := range merged {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b bson.ObjectID) int { return strings.Compare(a.Hex(), b.Hex()) })

	if existing, err := s.orderByKey(ctx, idempotencyKey); err == nil {
		return existing, sameOrder(existing, merged)
	}

	order := &Order{ID: bson.NewObjectID(), IdempotencyKey: idempotencyKey, CustomerEmail: customerEmail, CreatedAt: s.now()}
	sealed, err := s.cipher.Encrypt([]byte(customerEmail), order.ID[:])
	if err != nil {
		return nil, err
	}
	order.EmailSealed = sealed
	err = s.inTransaction(ctx, func(ctx context.Context) error {
		order.Lines, order.TotalCents = nil, 0
		for _, id := range ids {
			p, err := s.takeOrAdd(ctx, id, -merged[id])
			if err != nil {
				return err
			}
			order.Lines = append(order.Lines, OrderLine{ProductID: id, SKU: p.SKU, Quantity: merged[id], PriceCents: p.PriceCents})
			order.TotalCents += p.PriceCents * merged[id]
			if err := s.recordMovement(ctx, id, -merged[id], "order", &order.ID); err != nil {
				return err
			}
		}
		_, err := s.orders.InsertOne(ctx, order)
		return err
	})
	if mongo.IsDuplicateKeyError(err) {
		// Another request with the same key won the race; its order stands.
		existing, getErr := s.orderByKey(ctx, idempotencyKey)
		if getErr != nil {
			return nil, getErr
		}
		return existing, sameOrder(existing, merged)
	}
	if err != nil {
		return nil, err
	}
	return order, nil
}

func (s *Store) GetOrder(ctx context.Context, id bson.ObjectID) (*Order, error) {
	return s.findOrder(ctx, bson.M{"_id": id})
}

func (s *Store) orderByKey(ctx context.Context, key string) (*Order, error) {
	return s.findOrder(ctx, bson.M{"idempotency_key": key})
}

func (s *Store) findOrder(ctx context.Context, filter bson.M) (*Order, error) {
	var o Order
	err := s.orders.FindOne(ctx, filter).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	email, err := s.cipher.Decrypt(o.EmailSealed, o.ID[:])
	if err != nil {
		return nil, fmt.Errorf("order %s: %w", o.ID.Hex(), err)
	}
	o.CustomerEmail = string(email)
	return &o, nil
}

func sameOrder(o *Order, items map[bson.ObjectID]int64) error {
	if len(o.Lines) != len(items) {
		return ErrIdempotencyKeyReused
	}
	for _, l := range o.Lines {
		if items[l.ProductID] != l.Quantity {
			return ErrIdempotencyKeyReused
		}
	}
	return nil
}

// takeOrAdd applies delta to a product's stock, refusing to go below zero.
func (s *Store) takeOrAdd(ctx context.Context, id bson.ObjectID, delta int64) (*Product, error) {
	filter := bson.M{"_id": id}
	if delta < 0 {
		filter["stock"] = bson.M{"$gte": -delta}
	}
	var p Product
	err := s.products.FindOneAndUpdate(ctx, filter,
		bson.M{"$inc": bson.M{"stock": delta, "version": 1}, "$set": bson.M{"updated_at": s.now()}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		current, getErr := s.GetProduct(ctx, id)
		if getErr != nil {
			return nil, getErr
		}
		return nil, &InsufficientStockError{SKU: current.SKU, Requested: -delta, Available: current.Stock}
	}
	return &p, err
}

func (s *Store) recordMovement(ctx context.Context, productID bson.ObjectID, delta int64, reason string, orderID *bson.ObjectID) error {
	_, err := s.movements.InsertOne(ctx, StockMovement{
		ID: bson.NewObjectID(), ProductID: productID, Delta: delta, Reason: reason, OrderID: orderID, At: s.now(),
	})
	return err
}

// inTransaction runs fn in a transaction. The driver retries it on transient errors, such
// as a write conflict with a concurrent order, so fn must be safe to run more than once.
func (s *Store) inTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	session, err := s.client.StartSession()
	if err != nil {
		return err
	}
	defer session.EndSession(ctx)
	_, err = session.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		return nil, fn(ctx)
	})
	return err
}

// ListOrders returns the most recent orders, newest first, with emails decrypted.
func (s *Store) ListOrders(ctx context.Context, limit int64) ([]Order, error) {
	cur, err := s.orders.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: -1}}).SetLimit(limit))
	if err != nil {
		return nil, err
	}
	orders := []Order{}
	if err := cur.All(ctx, &orders); err != nil {
		return nil, err
	}
	for i := range orders {
		email, err := s.cipher.Decrypt(orders[i].EmailSealed, orders[i].ID[:])
		if err != nil {
			return nil, fmt.Errorf("order %s: %w", orders[i].ID.Hex(), err)
		}
		orders[i].CustomerEmail = string(email)
	}
	return orders, nil
}

// DeleteEverything empties the store. Only the public demo calls it, to start over.
func (s *Store) DeleteEverything(ctx context.Context) error {
	for _, c := range []*mongo.Collection{s.products, s.movements, s.orders} {
		if _, err := c.DeleteMany(ctx, bson.M{}); err != nil {
			return err
		}
	}
	return nil
}
