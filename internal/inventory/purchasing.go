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
)

func (s *Store) CreateSupplier(ctx context.Context, name, email string, leadTimeDays int64) (*Supplier, error) {
	name, email = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(email))
	if name == "" || len(name) > 120 {
		return nil, &ValidationError{"name is required (up to 120 characters)"}
	}
	if email != "" && !strings.Contains(email, "@") {
		return nil, &ValidationError{"email must be an email address"}
	}
	if leadTimeDays < 0 || leadTimeDays > 180 {
		return nil, &ValidationError{"lead_time_days must be between 0 and 180"}
	}
	sup := &Supplier{ID: bson.NewObjectID(), Name: name, Email: email, LeadTimeDays: leadTimeDays, CreatedAt: s.now()}
	if _, err := s.suppliers.InsertOne(ctx, sup); mongo.IsDuplicateKeyError(err) {
		return nil, &ValidationError{"a supplier with this name already exists"}
	} else if err != nil {
		return nil, err
	}
	return sup, nil
}

func (s *Store) GetSupplier(ctx context.Context, id bson.ObjectID) (*Supplier, error) {
	var sup Supplier
	err := s.suppliers.FindOne(ctx, bson.M{"_id": id}).Decode(&sup)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &sup, err
}

func (s *Store) ListSuppliers(ctx context.Context) ([]Supplier, error) {
	cur, err := s.suppliers.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "name", Value: 1}}))
	if err != nil {
		return nil, err
	}
	out := []Supplier{}
	return out, cur.All(ctx, &out)
}

// CreatePurchaseOrder drafts an order to a supplier at today's unit costs. Nothing changes
// in stock until it's received.
func (s *Store) CreatePurchaseOrder(ctx context.Context, supplierID bson.ObjectID, items []POItem, note string) (*PurchaseOrder, error) {
	sup, err := s.GetSupplier(ctx, supplierID)
	if errors.Is(err, ErrNotFound) {
		return nil, &ValidationError{"supplier_id is not a supplier"}
	} else if err != nil {
		return nil, err
	}
	if len(items) == 0 || len(items) > 100 {
		return nil, &ValidationError{"a purchase order needs between 1 and 100 lines"}
	}
	merged := map[bson.ObjectID]int64{}
	order := []bson.ObjectID{}
	for _, it := range items {
		if it.Quantity <= 0 || it.Quantity > 100000 {
			return nil, &ValidationError{"each quantity must be between 1 and 100000"}
		}
		if _, seen := merged[it.ProductID]; !seen {
			order = append(order, it.ProductID)
		}
		merged[it.ProductID] += it.Quantity
	}
	n, err := s.nextNumber(ctx, "purchase_orders", 1001)
	if err != nil {
		return nil, err
	}
	po := &PurchaseOrder{
		ID: bson.NewObjectID(), Number: fmt.Sprintf("PO-%d", n), SupplierID: sup.ID, SupplierName: sup.Name,
		Status: PODraft, Note: strings.TrimSpace(note), CreatedAt: s.now(), Version: 1,
	}
	for _, id := range order {
		p, err := s.GetProduct(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return nil, &ValidationError{"product " + id.Hex() + " doesn't exist"}
		} else if err != nil {
			return nil, err
		}
		po.Lines = append(po.Lines, POLine{ProductID: id, SKU: p.SKU, Name: p.Name, Quantity: merged[id], CostCents: p.CostCents})
		po.TotalCents += p.CostCents * merged[id]
	}
	if _, err := s.pos.InsertOne(ctx, po); err != nil {
		return nil, err
	}
	return po, nil
}

func (s *Store) GetPurchaseOrder(ctx context.Context, id bson.ObjectID) (*PurchaseOrder, error) {
	var po PurchaseOrder
	err := s.pos.FindOne(ctx, bson.M{"_id": id}).Decode(&po)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return &po, err
}

// ListPurchaseOrders returns purchase orders, newest first; open ones only when open is true.
func (s *Store) ListPurchaseOrders(ctx context.Context, open bool, limit int64) ([]PurchaseOrder, error) {
	filter := bson.M{}
	if open {
		filter["status"] = bson.M{"$in": bson.A{PODraft, POOrdered, POPartiallyReceived}}
	}
	cur, err := s.pos.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(limit))
	if err != nil {
		return nil, err
	}
	out := []PurchaseOrder{}
	return out, cur.All(ctx, &out)
}

// SubmitPurchaseOrder sends a draft to the supplier and sets when it should arrive.
func (s *Store) SubmitPurchaseOrder(ctx context.Context, id bson.ObjectID) (*PurchaseOrder, error) {
	po, err := s.GetPurchaseOrder(ctx, id)
	if err != nil {
		return nil, err
	}
	if po.Status != PODraft {
		return nil, ErrBadTransition
	}
	lead := int64(7)
	if sup, err := s.GetSupplier(ctx, po.SupplierID); err == nil {
		lead = sup.LeadTimeDays
	}
	now := s.now()
	expected := now.AddDate(0, 0, int(lead))
	return s.updatePO(ctx, po, bson.M{"status": POOrdered, "ordered_at": now, "expected_at": expected})
}

// CancelPurchaseOrder cancels an order that nothing has been received against yet.
func (s *Store) CancelPurchaseOrder(ctx context.Context, id bson.ObjectID) (*PurchaseOrder, error) {
	po, err := s.GetPurchaseOrder(ctx, id)
	if err != nil {
		return nil, err
	}
	if po.Status != PODraft && po.Status != POOrdered {
		return nil, ErrBadTransition
	}
	return s.updatePO(ctx, po, bson.M{"status": POCancelled})
}

func (s *Store) updatePO(ctx context.Context, po *PurchaseOrder, set bson.M) (*PurchaseOrder, error) {
	var out PurchaseOrder
	err := s.pos.FindOneAndUpdate(ctx, bson.M{"_id": po.ID, "version": po.Version},
		bson.M{"$set": set, "$inc": bson.M{"version": 1}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrVersionClash
	}
	return &out, err
}

// ReceivePurchaseOrder books in what arrived. With nothing listed, it receives everything
// still outstanding. Stock, the movement records and the order's status change in one
// transaction, and a line can't receive more than was ordered. With expectedVersion set, a
// part delivery whose answer got lost can be sent again without booking it in twice.
func (s *Store) ReceivePurchaseOrder(ctx context.Context, id bson.ObjectID, received map[bson.ObjectID]int64, expectedVersion int64) (*PurchaseOrder, error) {
	var out *PurchaseOrder
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		po, err := s.GetPurchaseOrder(ctx, id)
		if err != nil {
			return err
		}
		if expectedVersion != 0 && po.Version != expectedVersion {
			return ErrVersionClash
		}
		if po.Status != POOrdered && po.Status != POPartiallyReceived {
			return ErrBadTransition
		}
		qty := map[bson.ObjectID]int64{}
		if len(received) == 0 {
			for _, l := range po.Lines {
				qty[l.ProductID] = l.Quantity - l.Received
			}
		} else {
			for pid, q := range received {
				i := slices.IndexFunc(po.Lines, func(l POLine) bool { return l.ProductID == pid })
				if i < 0 {
					return &ValidationError{"product " + pid.Hex() + " isn't on this purchase order"}
				}
				if q < 0 || q > po.Lines[i].Quantity-po.Lines[i].Received {
					return &ValidationError{fmt.Sprintf("%s: can receive up to %d", po.Lines[i].SKU, po.Lines[i].Quantity-po.Lines[i].Received)}
				}
				qty[pid] = q
			}
		}
		total := int64(0)
		for i, l := range po.Lines {
			q := qty[l.ProductID]
			if q == 0 {
				continue
			}
			total += q
			p, err := s.takeOrAdd(ctx, l.ProductID, q)
			if err != nil {
				return err
			}
			if err := s.recordMovement(ctx, p, MovementReceipt, q, "received on "+po.Number, nil, &po.ID); err != nil {
				return err
			}
			po.Lines[i].Received += q
		}
		if total == 0 {
			return &ValidationError{"nothing to receive"}
		}
		status := POReceived
		for _, l := range po.Lines {
			if l.Received < l.Quantity {
				status = POPartiallyReceived
			}
		}
		set := bson.M{"lines": po.Lines, "status": status}
		if status == POReceived {
			set["received_at"] = s.now()
		}
		out, err = s.updatePO(ctx, po, set)
		return err
	})
	return out, err
}

// ReorderLine is one product that has fallen to its reorder point, counting what's on the way.
type ReorderLine struct {
	Product  Product `json:"product"`
	Inbound  int64   `json:"inbound"`
	Suggest  int64   `json:"suggest"`
	Sold30d  int64   `json:"sold_30d"`
	DaysLeft float64 `json:"days_left"`
}

// ReorderGroup is what one supplier should be sent.
type ReorderGroup struct {
	Supplier   *Supplier     `json:"supplier"`
	Lines      []ReorderLine `json:"lines"`
	TotalCents int64         `json:"total_cents"`
}

// ReorderSuggestions finds products whose stock plus what's already on order is at or below
// their reorder point, and groups them by supplier, ready to become purchase orders.
func (s *Store) ReorderSuggestions(ctx context.Context) ([]ReorderGroup, error) {
	levels, err := s.StockLevels(ctx)
	if err != nil {
		return nil, err
	}
	suppliers, err := s.ListSuppliers(ctx)
	if err != nil {
		return nil, err
	}
	bySupplier := map[bson.ObjectID]*ReorderGroup{}
	var noSupplier ReorderGroup
	groups := []*ReorderGroup{}
	for i := range suppliers {
		g := &ReorderGroup{Supplier: &suppliers[i], Lines: []ReorderLine{}}
		bySupplier[suppliers[i].ID] = g
		groups = append(groups, g)
	}
	for _, l := range levels {
		p := l.Product
		if p.ReorderPoint == 0 || p.Stock+l.Inbound > p.ReorderPoint {
			continue
		}
		// Order enough to get back above the reorder point, in whole reorder quantities.
		need := p.ReorderPoint - p.Stock - l.Inbound + 1
		batch := max(p.ReorderQty, 1)
		suggest := ((need + batch - 1) / batch) * batch
		line := ReorderLine{Product: p, Inbound: l.Inbound, Suggest: suggest, Sold30d: l.Sold30d, DaysLeft: l.DaysLeft}
		g := &noSupplier
		if p.SupplierID != nil && bySupplier[*p.SupplierID] != nil {
			g = bySupplier[*p.SupplierID]
		}
		g.Lines = append(g.Lines, line)
		g.TotalCents += suggest * p.CostCents
	}
	out := []ReorderGroup{}
	for _, g := range groups {
		if len(g.Lines) > 0 {
			out = append(out, *g)
		}
	}
	if len(noSupplier.Lines) > 0 {
		out = append(out, noSupplier)
	}
	return out, nil
}

// expectedOverdue says whether an ordered purchase order is past its expected date.
func expectedOverdue(po PurchaseOrder, now time.Time) bool {
	return (po.Status == POOrdered || po.Status == POPartiallyReceived) && po.ExpectedAt != nil && po.ExpectedAt.Before(now)
}
