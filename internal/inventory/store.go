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
	suppliers *mongo.Collection
	pos       *mongo.Collection
	counters  *mongo.Collection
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
		suppliers: db.Collection("suppliers"),
		pos:       db.Collection("purchase_orders"),
		counters:  db.Collection("counters"),
		cipher:    cipher,
		now:       func() time.Time { return time.Now().UTC().Truncate(time.Millisecond) },
	}
}

// At returns a copy of the store whose clock reads t. The demo uses it to write history.
func (s *Store) At(t time.Time) *Store {
	c := *s
	c.now = func() time.Time { return t.UTC().Truncate(time.Millisecond) }
	return &c
}

// Cipher is the field cipher, for code that writes orders in bulk (the demo).
func (s *Store) Cipher() *fieldcrypt.Cipher { return s.cipher }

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
	if _, err := s.orders.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "idempotency_key", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "status", Value: 1}, {Key: "_id", Value: -1}}},
		{Keys: bson.D{{Key: "created_at", Value: -1}}},
	}); err != nil {
		return fmt.Errorf("orders index: %w", err)
	}
	if _, err := s.pos.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "number", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "status", Value: 1}}},
	}); err != nil {
		return fmt.Errorf("purchase orders index: %w", err)
	}
	if _, err := s.suppliers.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "name", Value: 1}}, Options: options.Index().SetUnique(true),
	}); err != nil {
		return fmt.Errorf("suppliers index: %w", err)
	}
	return nil
}

// nextNumber hands out the next number in a named sequence, like SO-10001. It runs outside
// any transaction, so busy order traffic doesn't queue on one counter; a failed order can
// leave a gap, as in most order systems.
func (s *Store) nextNumber(ctx context.Context, name string, start int64) (int64, error) {
	var doc struct {
		Seq int64 `bson:"seq"`
	}
	err := s.counters.FindOneAndUpdate(ctx, bson.M{"_id": name},
		bson.A{bson.M{"$set": bson.M{"seq": bson.M{"$add": bson.A{bson.M{"$ifNull": bson.A{"$seq", start - 1}}, 1}}}}},
		options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After),
	).Decode(&doc)
	return doc.Seq, err
}

// SetCounter moves a sequence so the next number is after n. The demo uses it after bulk loads.
func (s *Store) SetCounter(ctx context.Context, name string, n int64) error {
	_, err := s.counters.UpdateOne(ctx, bson.M{"_id": name}, bson.M{"$set": bson.M{"seq": n}}, options.UpdateOne().SetUpsert(true))
	return err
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
	for field, v := range map[string]int64{"price_cents": in.PriceCents, "cost_cents": in.CostCents} {
		if v < 0 || v > MaxCents {
			return nil, &ValidationError{fmt.Sprintf("%s must be between 0 and %d", field, MaxCents)}
		}
	}
	for field, v := range map[string]int64{"stock": in.Stock, "reorder_point": in.ReorderPoint, "reorder_qty": in.ReorderQty} {
		if v < 0 || v > MaxUnits {
			return nil, &ValidationError{fmt.Sprintf("%s must be between 0 and %d", field, MaxUnits)}
		}
	}
	if in.SupplierID != nil {
		if _, err := s.GetSupplier(ctx, *in.SupplierID); err != nil {
			return nil, &ValidationError{"supplier_id is not a supplier"}
		}
	}

	now := s.now()
	p := &Product{
		ID: bson.NewObjectID(), SKU: in.SKU, Name: in.Name, Category: strings.TrimSpace(in.Category),
		PriceCents: in.PriceCents, CostCents: in.CostCents, Stock: in.Stock,
		ReorderPoint: in.ReorderPoint, ReorderQty: in.ReorderQty, SupplierID: in.SupplierID, Bin: strings.TrimSpace(in.Bin),
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		if _, err := s.products.InsertOne(ctx, p); err != nil {
			return err
		}
		if p.Stock > 0 {
			return s.recordMovement(ctx, p, MovementInitial, p.Stock, "initial stock", nil, nil)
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
	for field, v := range map[string]*int64{"price_cents": ch.PriceCents, "cost_cents": ch.CostCents, "reorder_point": ch.ReorderPoint, "reorder_qty": ch.ReorderQty} {
		if v == nil {
			continue
		}
		limit := MaxUnits
		if strings.HasSuffix(field, "_cents") {
			limit = MaxCents
		}
		if *v < 0 || *v > limit {
			return nil, &ValidationError{fmt.Sprintf("%s must be between 0 and %d", field, limit)}
		}
		set[field] = *v
	}
	if ch.Category != nil {
		set["category"] = strings.TrimSpace(*ch.Category)
	}
	if ch.Bin != nil {
		set["bin"] = strings.TrimSpace(*ch.Bin)
	}
	if ch.SupplierID != nil {
		if _, err := s.GetSupplier(ctx, *ch.SupplierID); err != nil {
			return nil, &ValidationError{"supplier_id is not a supplier"}
		}
		set["supplier_id"] = *ch.SupplierID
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
//
// With expectedVersion set, it only applies to the product as the caller read it. That makes
// a retry safe when the first answer got lost: the change can't be made twice.
func (s *Store) AdjustStock(ctx context.Context, id bson.ObjectID, delta int64, reason string, expectedVersion int64) (*Product, error) {
	reason = strings.TrimSpace(reason)
	if delta == 0 {
		return nil, &ValidationError{"delta can't be zero"}
	}
	if delta > MaxUnits || delta < -MaxUnits {
		return nil, &ValidationError{fmt.Sprintf("delta must be within %d", MaxUnits)}
	}
	if reason == "" {
		return nil, &ValidationError{"reason is required"}
	}

	var p Product
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		if expectedVersion != 0 {
			current, err := s.GetProduct(ctx, id)
			if err != nil {
				return err
			}
			if current.Version != expectedVersion {
				return ErrVersionClash
			}
		}
		updated, err := s.takeOrAdd(ctx, id, delta)
		if err != nil {
			return err
		}
		p = *updated
		return s.recordMovement(ctx, updated, MovementAdjustment, delta, reason, nil, nil)
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// CountStock records a stock count: whatever was counted on the shelf becomes the stock,
// and the difference goes into the history, so shrinkage is visible.
func (s *Store) CountStock(ctx context.Context, id bson.ObjectID, counted int64, note string) (*Product, int64, error) {
	if counted < 0 || counted > MaxUnits {
		return nil, 0, &ValidationError{fmt.Sprintf("counted must be between 0 and %d", MaxUnits)}
	}
	var p Product
	var diff int64
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		current, err := s.GetProduct(ctx, id)
		if err != nil {
			return err
		}
		diff = counted - current.Stock
		reason := "stock count"
		if note = strings.TrimSpace(note); note != "" {
			reason += ": " + note
		}
		// The version check makes a sale that lands mid-count retry the count, not get lost.
		var updated Product
		err = s.products.FindOneAndUpdate(ctx, bson.M{"_id": id, "version": current.Version},
			bson.M{"$set": bson.M{"stock": counted, "updated_at": s.now()}, "$inc": bson.M{"version": 1}},
			options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&updated)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrVersionClash
		}
		if err != nil {
			return err
		}
		p = updated
		return s.recordMovement(ctx, &updated, MovementCount, diff, reason, nil, nil)
	})
	if err != nil {
		return nil, 0, err
	}
	return &p, diff, nil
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
	return s.PlaceOrderVia(ctx, idempotencyKey, customerEmail, "web", items)
}

// PlaceOrderVia is PlaceOrder with the sales channel: web, shop or wholesale.
func (s *Store) PlaceOrderVia(ctx context.Context, idempotencyKey, customerEmail, channel string, items []OrderItem) (*Order, error) {
	if channel != "web" && channel != "shop" && channel != "wholesale" {
		return nil, &ValidationError{"channel must be web, shop or wholesale"}
	}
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
		if it.Quantity <= 0 || it.Quantity > MaxUnits {
			return nil, &ValidationError{fmt.Sprintf("each quantity must be between 1 and %d", MaxUnits)}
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
		return replay(existing, customerEmail, channel, merged)
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	n, err := s.nextNumber(ctx, "orders", 10001)
	if err != nil {
		return nil, err
	}
	now := s.now()
	order := &Order{
		ID: bson.NewObjectID(), Number: fmt.Sprintf("SO-%d", n), IdempotencyKey: idempotencyKey, Channel: channel,
		Status: OrderPlaced, StatusAt: map[string]time.Time{OrderPlaced: now}, CustomerEmail: customerEmail, CreatedAt: now,
	}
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
			order.Lines = append(order.Lines, OrderLine{
				ProductID: id, SKU: p.SKU, Name: p.Name, Quantity: merged[id], PriceCents: p.PriceCents, CostCents: p.CostCents,
			})
			order.TotalCents += p.PriceCents * merged[id]
			if err := s.recordMovement(ctx, p, MovementOrder, -merged[id], "order "+order.Number, &order.ID, nil); err != nil {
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
		return replay(existing, customerEmail, channel, merged)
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

// replay answers a request whose key was used before: with the order it placed, or, when the
// request isn't the same one, with an error and nothing about that order.
func replay(o *Order, email, channel string, items map[bson.ObjectID]int64) (*Order, error) {
	same := o.CustomerEmail == email && o.Channel == channel && len(o.Lines) == len(items)
	for _, l := range o.Lines {
		same = same && items[l.ProductID] == l.Quantity
	}
	if !same {
		return nil, ErrIdempotencyKeyReused
	}
	return o, nil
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

// recordMovement writes the audit record for a change; after is the product as it stands after it.
func (s *Store) recordMovement(ctx context.Context, after *Product, kind string, delta int64, reason string, orderID, poID *bson.ObjectID) error {
	_, err := s.movements.InsertOne(ctx, StockMovement{
		ID: bson.NewObjectID(), ProductID: after.ID, Kind: kind, Delta: delta, StockAfter: after.Stock, Reason: reason,
		OrderID: orderID, PurchaseOrderID: poID, By: actor(ctx), At: s.now(),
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
	return s.FindOrders(ctx, "", limit)
}

// FindOrders lists orders, newest first, optionally only those with one status.
func (s *Store) FindOrders(ctx context.Context, status string, limit int64) ([]Order, error) {
	filter := bson.M{}
	if status != "" {
		filter["status"] = status
	}
	cur, err := s.orders.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(limit))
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

// ResealEmails encrypts customers' emails again with the current key, after which the old key
// can be thrown away. It can be stopped and run again at any time.
func (s *Store) ResealEmails(ctx context.Context) (int, error) {
	cur, err := s.orders.Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"email_sealed": 1}))
	if err != nil {
		return 0, err
	}
	defer func() { _ = cur.Close(ctx) }()
	n := 0
	for cur.Next(ctx) {
		var o Order
		if err := cur.Decode(&o); err != nil {
			return n, err
		}
		if s.cipher.Current(o.EmailSealed) {
			continue
		}
		email, err := s.cipher.Decrypt(o.EmailSealed, o.ID[:])
		if err != nil {
			return n, fmt.Errorf("order %s: %w", o.ID.Hex(), err)
		}
		sealed, err := s.cipher.Encrypt(email, o.ID[:])
		if err != nil {
			return n, err
		}
		if _, err := s.orders.UpdateOne(ctx, bson.M{"_id": o.ID, "email_sealed": o.EmailSealed}, bson.M{"$set": bson.M{"email_sealed": sealed}}); err != nil {
			return n, err
		}
		n++
	}
	return n, cur.Err()
}

// DeleteEverything empties the store. Only the public demo calls it, to start over.
func (s *Store) DeleteEverything(ctx context.Context) error {
	for _, c := range []*mongo.Collection{s.products, s.movements, s.orders, s.suppliers, s.pos, s.counters} {
		if _, err := c.DeleteMany(ctx, bson.M{}); err != nil {
			return err
		}
	}
	return nil
}

// orderSteps lists the statuses an order may move to from each status.
var orderSteps = map[string][]string{
	OrderPlaced: {OrderPacked, OrderCancelled},
	OrderPacked: {OrderShipped, OrderCancelled},
}

// SetOrderStatus moves an order along: placed, packed, shipped. Cancelling an order that
// hasn't shipped puts its stock back, in the same transaction as the status change.
func (s *Store) SetOrderStatus(ctx context.Context, id bson.ObjectID, to string) (*Order, error) {
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		var o Order
		if err := s.orders.FindOne(ctx, bson.M{"_id": id}).Decode(&o); errors.Is(err, mongo.ErrNoDocuments) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if !slices.Contains(orderSteps[o.Status], to) {
			return ErrBadTransition
		}
		res, err := s.orders.UpdateOne(ctx, bson.M{"_id": id, "status": o.Status},
			bson.M{"$set": bson.M{"status": to, "status_at." + to: s.now()}})
		if err != nil {
			return err
		}
		if res.MatchedCount == 0 {
			return ErrBadTransition
		}
		if to != OrderCancelled {
			return nil
		}
		for _, l := range o.Lines {
			p, err := s.takeOrAdd(ctx, l.ProductID, l.Quantity)
			if err != nil {
				return err
			}
			if err := s.recordMovement(ctx, p, MovementCancel, l.Quantity, "order "+o.Number+" cancelled", &o.ID, nil); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetOrder(ctx, id)
}

// BulkLoad writes prepared records straight to the collections, in batches. It skips the
// rules above, so only the demo uses it, on an empty store, to load months of history fast.
func (s *Store) BulkLoad(ctx context.Context, suppliers []Supplier, products []Product, orders []Order, movements []StockMovement, pos []*PurchaseOrder) error {
	if err := insertAll(ctx, s.suppliers, suppliers); err != nil {
		return fmt.Errorf("suppliers: %w", err)
	}
	if err := insertAll(ctx, s.products, products); err != nil {
		return fmt.Errorf("products: %w", err)
	}
	if err := insertAll(ctx, s.orders, orders); err != nil {
		return fmt.Errorf("orders: %w", err)
	}
	if err := insertAll(ctx, s.movements, movements); err != nil {
		return fmt.Errorf("movements: %w", err)
	}
	if err := insertAll(ctx, s.pos, pos); err != nil {
		return fmt.Errorf("purchase orders: %w", err)
	}
	return nil
}

func insertAll[T any](ctx context.Context, c *mongo.Collection, docs []T) error {
	for start := 0; start < len(docs); start += 500 {
		batch := make([]any, 0, 500)
		for _, d := range docs[start:min(start+500, len(docs))] {
			batch = append(batch, d)
		}
		if _, err := c.InsertMany(ctx, batch); err != nil {
			return err
		}
	}
	return nil
}
