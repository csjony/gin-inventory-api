package inventory

import (
	"context"
	"math"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// StockLevel is a product with what the reports know about it.
type StockLevel struct {
	Product Product `json:"product"`
	// Inbound is ordered from suppliers and not yet received.
	Inbound int64 `json:"inbound"`
	Sold30d int64 `json:"sold_30d"`
	// DaysLeft is how long the stock lasts at the last 30 days' pace; -1 when nothing sold.
	DaysLeft float64 `json:"days_left"`
	// Status is ok; reordered (at or below the reorder point, with enough on order);
	// low (at or below it, needing an order); or out.
	Status string `json:"status"`
}

func dayStart(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// unitsSold sums units per product over orders placed since from (cancelled ones don't count).
func (s *Store) unitsSold(ctx context.Context, from time.Time) (map[bson.ObjectID]int64, error) {
	cur, err := s.orders.Aggregate(ctx, bson.A{
		bson.M{"$match": bson.M{"created_at": bson.M{"$gte": from}, "status": bson.M{"$ne": OrderCancelled}}},
		bson.M{"$unwind": "$lines"},
		bson.M{"$group": bson.M{"_id": "$lines.product_id", "units": bson.M{"$sum": "$lines.quantity"}}},
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID    bson.ObjectID `bson:"_id"`
		Units int64         `bson:"units"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]int64{}
	for _, r := range rows {
		out[r.ID] = r.Units
	}
	return out, nil
}

// inboundUnits sums what's still to arrive per product on open purchase orders.
func (s *Store) inboundUnits(ctx context.Context) (map[bson.ObjectID]int64, error) {
	cur, err := s.pos.Aggregate(ctx, bson.A{
		bson.M{"$match": bson.M{"status": bson.M{"$in": bson.A{POOrdered, POPartiallyReceived}}}},
		bson.M{"$unwind": "$lines"},
		bson.M{"$group": bson.M{"_id": "$lines.product_id", "units": bson.M{"$sum": bson.M{"$subtract": bson.A{"$lines.quantity", "$lines.received"}}}}},
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID    bson.ObjectID `bson:"_id"`
		Units int64         `bson:"units"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]int64{}
	for _, r := range rows {
		out[r.ID] = r.Units
	}
	return out, nil
}

// StockLevels lists every product with its sales pace, what's on order and its status.
func (s *Store) StockLevels(ctx context.Context) ([]StockLevel, error) {
	cur, err := s.products.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "category", Value: 1}, {Key: "name", Value: 1}}).SetLimit(2000))
	if err != nil {
		return nil, err
	}
	products := []Product{}
	if err := cur.All(ctx, &products); err != nil {
		return nil, err
	}
	sold, err := s.unitsSold(ctx, s.now().AddDate(0, 0, -30))
	if err != nil {
		return nil, err
	}
	inbound, err := s.inboundUnits(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]StockLevel, 0, len(products))
	for _, p := range products {
		l := StockLevel{Product: p, Inbound: inbound[p.ID], Sold30d: sold[p.ID], DaysLeft: -1, Status: "ok"}
		if l.Sold30d > 0 {
			l.DaysLeft = math.Round(float64(p.Stock)/(float64(l.Sold30d)/30)*10) / 10
		}
		switch {
		case p.Stock == 0:
			l.Status = "out"
		case p.Stock <= p.ReorderPoint && p.Stock+l.Inbound > p.ReorderPoint:
			l.Status = "reordered"
		case p.Stock <= p.ReorderPoint:
			l.Status = "low"
		}
		out = append(out, l)
	}
	return out, nil
}

type DayPoint struct {
	Day          time.Time `json:"day"`
	RevenueCents int64     `json:"revenue_cents"`
	Orders       int64     `json:"orders"`
	Units        int64     `json:"units"`
}

type TopProduct struct {
	ProductID    bson.ObjectID `json:"product_id"`
	SKU          string        `json:"sku"`
	Name         string        `json:"name"`
	Units        int64         `json:"units"`
	RevenueCents int64         `json:"revenue_cents"`
}

type MovementWithProduct struct {
	StockMovement `bson:",inline"`
	SKU           string `json:"sku"`
	Name          string `json:"name"`
}

// Dashboard is the overview: stock value, sales, what needs doing and what's on the way.
type Dashboard struct {
	Products           int64                 `json:"products"`
	Units              int64                 `json:"units"`
	StockCostCents     int64                 `json:"stock_cost_cents"`
	StockRetailCents   int64                 `json:"stock_retail_cents"`
	LowStock           int64                 `json:"low_stock"`
	OutOfStock         int64                 `json:"out_of_stock"`
	ToPack             int64                 `json:"to_pack"`
	ToShip             int64                 `json:"to_ship"`
	Revenue30dCents    int64                 `json:"revenue_30d_cents"`
	RevenuePrev30Cents int64                 `json:"revenue_prev_30d_cents"`
	Orders30d          int64                 `json:"orders_30d"`
	Units30d           int64                 `json:"units_30d"`
	Margin30dCents     int64                 `json:"margin_30d_cents"`
	Days               []DayPoint            `json:"days"`
	Top                []TopProduct          `json:"top"`
	Channels           map[string]int64      `json:"channels"`
	CategoryValue      map[string]int64      `json:"category_value_cents"`
	OpenPOs            int64                 `json:"open_pos"`
	OpenPOCents        int64                 `json:"open_po_cents"`
	InboundUnits       int64                 `json:"inbound_units"`
	OverduePOs         int64                 `json:"overdue_pos"`
	NextArrival        *PurchaseOrder        `json:"next_arrival"`
	Recent             []MovementWithProduct `json:"recent"`
}

func (s *Store) Dashboard(ctx context.Context) (*Dashboard, error) {
	now := s.now()
	d := &Dashboard{Channels: map[string]int64{}, CategoryValue: map[string]int64{}, Top: []TopProduct{}}
	levels, err := s.StockLevels(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range levels {
		p := l.Product
		d.Products++
		d.Units += p.Stock
		d.StockCostCents += p.Stock * p.CostCents
		d.StockRetailCents += p.Stock * p.PriceCents
		d.CategoryValue[p.Category] += p.Stock * p.CostCents
		d.InboundUnits += l.Inbound
		switch l.Status {
		case "out":
			d.OutOfStock++
		case "low":
			d.LowStock++
		}
	}
	if d.ToPack, err = s.orders.CountDocuments(ctx, bson.M{"status": OrderPlaced}); err != nil {
		return nil, err
	}
	if d.ToShip, err = s.orders.CountDocuments(ctx, bson.M{"status": OrderPacked}); err != nil {
		return nil, err
	}

	// Sales: the last 30 days by day, and the 30 before for comparison.
	from := dayStart(now).AddDate(0, 0, -29)
	cur, err := s.orders.Find(ctx, bson.M{"created_at": bson.M{"$gte": from.AddDate(0, 0, -30)}, "status": bson.M{"$ne": OrderCancelled}},
		options.Find().SetProjection(bson.M{"lines": 1, "total_cents": 1, "created_at": 1, "channel": 1}))
	if err != nil {
		return nil, err
	}
	var orders []Order
	if err := cur.All(ctx, &orders); err != nil {
		return nil, err
	}
	byDay := map[time.Time]*DayPoint{}
	for i := range 30 {
		day := from.AddDate(0, 0, i)
		p := &DayPoint{Day: day}
		byDay[day] = p
		d.Days = append(d.Days, *p)
	}
	top := map[bson.ObjectID]*TopProduct{}
	for _, o := range orders {
		if o.CreatedAt.Before(from) {
			d.RevenuePrev30Cents += o.TotalCents
			continue
		}
		p := byDay[dayStart(o.CreatedAt)]
		if p == nil {
			continue
		}
		p.RevenueCents += o.TotalCents
		p.Orders++
		d.Revenue30dCents += o.TotalCents
		d.Orders30d++
		d.Channels[o.Channel] += o.TotalCents
		for _, l := range o.Lines {
			p.Units += l.Quantity
			d.Units30d += l.Quantity
			d.Margin30dCents += (l.PriceCents - l.CostCents) * l.Quantity
			t := top[l.ProductID]
			if t == nil {
				t = &TopProduct{ProductID: l.ProductID, SKU: l.SKU, Name: l.Name}
				top[l.ProductID] = t
			}
			t.Units += l.Quantity
			t.RevenueCents += l.Quantity * l.PriceCents
		}
	}
	for i := range d.Days {
		d.Days[i] = *byDay[d.Days[i].Day]
	}
	for _, t := range top {
		d.Top = append(d.Top, *t)
	}
	slices.SortFunc(d.Top, func(a, b TopProduct) int { return int(b.RevenueCents - a.RevenueCents) })
	if len(d.Top) > 6 {
		d.Top = d.Top[:6]
	}

	open, err := s.ListPurchaseOrders(ctx, true, 500)
	if err != nil {
		return nil, err
	}
	for i, po := range open {
		if po.Status == PODraft {
			continue
		}
		d.OpenPOs++
		for _, l := range po.Lines {
			d.OpenPOCents += (l.Quantity - l.Received) * l.CostCents
		}
		if expectedOverdue(po, now) {
			d.OverduePOs++
		}
		if po.ExpectedAt != nil && (d.NextArrival == nil || po.ExpectedAt.Before(*d.NextArrival.ExpectedAt)) {
			d.NextArrival = &open[i]
		}
	}

	if d.Recent, err = s.recentMovements(ctx, 10); err != nil {
		return nil, err
	}
	return d, nil
}

// recentMovements returns the latest stock changes across all products, with each product's name.
func (s *Store) recentMovements(ctx context.Context, limit int64) ([]MovementWithProduct, error) {
	cur, err := s.movements.Aggregate(ctx, bson.A{
		bson.M{"$sort": bson.D{{Key: "at", Value: -1}, {Key: "_id", Value: -1}}},
		bson.M{"$limit": limit},
		bson.M{"$lookup": bson.M{"from": "products", "localField": "product_id", "foreignField": "_id", "as": "p"}},
		bson.M{"$set": bson.M{"sku": bson.M{"$first": "$p.sku"}, "name": bson.M{"$first": "$p.name"}}},
		bson.M{"$project": bson.M{"p": 0}},
	})
	if err != nil {
		return nil, err
	}
	out := []MovementWithProduct{}
	return out, cur.All(ctx, &out)
}

// HistoryDay is one day of a product's stock: the level at the end of the day and what moved.
type HistoryDay struct {
	Day      time.Time `json:"day"`
	Stock    int64     `json:"stock"`
	Sold     int64     `json:"sold"`
	Received int64     `json:"received"`
}

// ProductHistory rebuilds a product's daily stock for the last days from its movements,
// walking back from today's stock.
func (s *Store) ProductHistory(ctx context.Context, id bson.ObjectID, days int) ([]HistoryDay, error) {
	p, err := s.GetProduct(ctx, id)
	if err != nil {
		return nil, err
	}
	from := dayStart(s.now()).AddDate(0, 0, -(days - 1))
	cur, err := s.movements.Find(ctx, bson.M{"product_id": id, "at": bson.M{"$gte": from}})
	if err != nil {
		return nil, err
	}
	var ms []StockMovement
	if err := cur.All(ctx, &ms); err != nil {
		return nil, err
	}
	out := make([]HistoryDay, days)
	index := map[time.Time]int{}
	for i := range days {
		out[i].Day = from.AddDate(0, 0, i)
		index[out[i].Day] = i
	}
	net := make([]int64, days)
	for _, m := range ms {
		i, ok := index[dayStart(m.At)]
		if !ok {
			continue
		}
		net[i] += m.Delta
		switch m.Kind {
		case MovementOrder:
			out[i].Sold -= m.Delta
		case MovementCancel:
			out[i].Sold -= m.Delta
		case MovementReceipt:
			out[i].Received += m.Delta
		}
	}
	level := p.Stock
	for i := days - 1; i >= 0; i-- {
		out[i].Stock = level
		level -= net[i]
	}
	return out, nil
}
