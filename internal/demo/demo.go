// Package demo loads a made-up coffee roaster's shop for the public demo: 90 days of
// orders, deliveries and stock counts, simulated day by day and written in bulk. The
// server only calls it with INVENTORY_DEMO=true, and every start tells the same story.
package demo

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/csjony/gin-inventory-api/internal/inventory"
)

const days = 90

type supplierSeed struct {
	name, email string
	lead        int
}

var suppliers = []supplierSeed{
	{"Highland Green Imports", "orders@highland-green.example", 10},
	{"Brewline Equipment", "trade@brewline.example", 7},
	{"Kilnworks Ceramics", "studio@kilnworks.example", 14},
	{"Leaf & Co Tea Traders", "wholesale@leafandco.example", 6},
	{"Paperfold Packaging", "sales@paperfold.example", 4},
}

type productSeed struct {
	sku, name, category, bin string
	price, cost              int64
	reorderPoint, reorderQty int64
	supplier                 int
	// weight is how often it sells, relative to the others.
	weight float64
}

var products = []productSeed{
	{"BEANS-ETH-250", "Ethiopia Guji, 250 g", "Coffee beans", "A-01", 1450, 520, 40, 120, 0, 9},
	{"BEANS-COL-250", "Colombia Huila, 250 g", "Coffee beans", "A-02", 1350, 480, 40, 120, 0, 8},
	{"BEANS-KEN-250", "Kenya Nyeri AA, 250 g", "Coffee beans", "A-03", 1650, 640, 30, 90, 0, 6},
	{"BEANS-BRA-1K", "Brazil Cerrado, 1 kg", "Coffee beans", "A-04", 3600, 1450, 20, 60, 0, 5},
	{"BEANS-DECAF-250", "Decaf Peru, 250 g", "Coffee beans", "A-05", 1400, 540, 15, 48, 0, 3},
	{"BEANS-ESP-1K", "House espresso blend, 1 kg", "Coffee beans", "A-06", 3200, 1250, 30, 80, 0, 7},
	{"GRINDER-HAND", "Hand grinder, steel burrs", "Brewing gear", "B-01", 8900, 4100, 4, 10, 1, 1.2},
	{"KETTLE-GOOSE", "Gooseneck kettle", "Brewing gear", "B-02", 5400, 2500, 5, 12, 1, 1.6},
	{"POUR-OVER-V60", "Pour-over dripper", "Brewing gear", "B-03", 2400, 900, 8, 24, 1, 2.4},
	{"FRENCH-PRESS", "French press, 8 cup", "Brewing gear", "B-04", 3900, 1600, 6, 16, 1, 1.5},
	{"AEROPRESS-KIT", "Travel press kit", "Brewing gear", "B-05", 4200, 2100, 6, 18, 1, 1.8},
	{"SCALE-BREW", "Brewing scale with timer", "Brewing gear", "B-06", 3400, 1500, 5, 12, 1, 1.1},
	{"MUG-STONE-01", "Stoneware mug, sand", "Mugs & cups", "C-01", 1800, 620, 12, 36, 2, 2.6},
	{"MUG-STONE-02", "Stoneware mug, slate", "Mugs & cups", "C-02", 1800, 620, 12, 36, 2, 2.2},
	{"CUP-CORTADO", "Cortado glass, set of 2", "Mugs & cups", "C-03", 2200, 800, 8, 24, 2, 1.3},
	{"TUMBLER-STEEL", "Insulated tumbler", "Mugs & cups", "C-04", 2900, 1100, 8, 24, 2, 1.7},
	{"TEA-SENCHA-100", "Sencha green tea, 100 g", "Tea", "D-01", 1200, 430, 15, 40, 3, 2.4},
	{"TEA-ASSAM-100", "Assam breakfast tea, 100 g", "Tea", "D-02", 1050, 380, 15, 40, 3, 2.2},
	{"TEA-CHAI-100", "Masala chai, 100 g", "Tea", "D-03", 1150, 410, 12, 36, 3, 1.8},
	{"TEA-CHAMOMILE", "Chamomile flowers, 50 g", "Tea", "D-04", 950, 330, 10, 30, 3, 1.1},
	{"FILTER-100", "Paper filters, pack of 100", "Cafe supplies", "E-01", 650, 190, 40, 150, 4, 4.5},
	{"CUPS-TOGO-50", "Takeaway cups, 50", "Cafe supplies", "E-02", 1250, 520, 20, 60, 4, 1.4},
	{"CLEAN-TABS", "Machine cleaning tablets", "Cafe supplies", "E-03", 1450, 600, 10, 30, 4, 1.2},
	{"GIFT-BOX", "Coffee gift box", "Cafe supplies", "E-04", 4900, 2200, 5, 15, 0, 0.9},
}

var firstNames = []string{"maya", "sam", "lena", "tom", "aisha", "jonas", "clara", "hugo", "iris", "dev", "grace", "oskar", "nora", "felix", "emma", "lucas", "zara", "ben", "mila", "arjun", "sofia", "elias", "hana", "noah", "ruth", "ivan", "kofi", "ines", "paul", "yara"}
var lastNames = []string{"brooks", "okafor", "fischer", "garcia", "rahman", "berg", "jensen", "martin", "novak", "patel", "liu", "lind", "haddad", "wagner", "rossi", "moreau"}
var cafes = []string{"orders@little-owl-cafe.example", "buying@corner-bakery.example", "hello@tram-stop-coffee.example", "kitchen@riverside-deli.example"}

// sim is the shop as the simulation goes: stock, open purchase orders and what to write.
type sim struct {
	rng       *rand.Rand
	products  []inventory.Product
	suppliers []inventory.Supplier
	inbound   map[int]int64 // product index to units on order
	pos       []*inventory.PurchaseOrder
	orders    []inventory.Order
	movements []inventory.StockMovement
	orderNo   int64
	poNo      int64
	// late is how many days after its expected date a purchase order arrives;
	// manual ones are left for the story in the last days and never arrive by themselves.
	late   map[bson.ObjectID]int
	manual map[bson.ObjectID]bool
	// cancels are orders a customer cancels a few hours after placing them.
	cancels []cancel
	cipher  encrypter
	now     time.Time
}

type event struct {
	at  time.Time
	run func(at time.Time) error
}

type cancel struct {
	at    time.Time
	order int
}

func (s *sim) flushCancels(until time.Time) {
	slices.SortFunc(s.cancels, func(a, b cancel) int { return a.at.Compare(b.at) })
	for len(s.cancels) > 0 && !s.cancels[0].at.After(until) {
		c := s.cancels[0]
		s.cancels = s.cancels[1:]
		o := &s.orders[c.order]
		o.Status = inventory.OrderCancelled
		o.StatusAt = map[string]time.Time{inventory.OrderPlaced: o.CreatedAt, inventory.OrderCancelled: c.at}
		for _, l := range o.Lines {
			s.move(s.index(l.SKU), inventory.MovementCancel, l.Quantity, "order "+o.Number+" cancelled", c.at, &o.ID, nil)
		}
	}
}

func (s *sim) move(i int, kind string, delta int64, reason string, at time.Time, orderID, poID *bson.ObjectID) {
	s.products[i].Stock += delta
	s.movements = append(s.movements, inventory.StockMovement{
		ID: bson.NewObjectIDFromTimestamp(at), ProductID: s.products[i].ID, Kind: kind, Delta: delta,
		StockAfter: s.products[i].Stock, Reason: reason, OrderID: orderID, PurchaseOrderID: poID, At: at,
	})
}

func (s *sim) index(sku string) int {
	return slices.IndexFunc(s.products, func(p inventory.Product) bool { return p.SKU == sku })
}

// Seed empties the store and loads the demo shop, as it stands at now.
func Seed(ctx context.Context, store *inventory.Store) error {
	return SeedAt(ctx, store, time.Now().UTC())
}

func SeedAt(ctx context.Context, store *inventory.Store, now time.Time) error {
	s, err := simulate(now, store.Cipher())
	if err != nil {
		return err
	}
	if err := store.DeleteEverything(ctx); err != nil {
		return err
	}
	if err := store.EnsureIndexes(ctx); err != nil {
		return err
	}
	if err := store.BulkLoad(ctx, s.suppliers, s.products, s.orders, s.movements, s.pos); err != nil {
		return err
	}
	if err := store.SetCounter(ctx, "orders", 10000+s.orderNo); err != nil {
		return err
	}
	return store.SetCounter(ctx, "purchase_orders", 1000+s.poNo)
}

type encrypter interface {
	Encrypt(plaintext, context []byte) ([]byte, error)
}

// simulate plays the shop's last 90 days, day by day, in memory.
//
// It runs twice: a first pass measures how fast each product sells, and the second sets
// each reorder point to cover the supplier's delivery time plus a few days, the way a
// manager would tune them.
func simulate(now time.Time, cipher encrypter) (*sim, error) {
	first, err := simulateWith(now, cipher, nil)
	if err != nil {
		return nil, err
	}
	levels := map[string][2]int64{}
	for i, p := range first.products {
		sold := int64(0)
		for _, m := range first.movements {
			if m.ProductID == p.ID && m.Kind == inventory.MovementOrder {
				sold -= m.Delta
			}
		}
		perDay := float64(sold) / days
		lead := float64(suppliers[products[i].supplier].lead)
		rp := int64(perDay*(lead+3)) + 2
		rq := max(products[i].reorderQty, roundUp(int64(perDay*21), 6))
		levels[p.SKU] = [2]int64{rp, rq}
	}
	return simulateWith(now, cipher, levels)
}

func roundUp(n, step int64) int64 { return (n + step - 1) / step * step }

func simulateWith(now time.Time, cipher encrypter, levels map[string][2]int64) (*sim, error) {
	now = now.UTC().Truncate(time.Millisecond)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))
	s := &sim{rng: rand.New(rand.NewPCG(2026, 12)), inbound: map[int]int64{}, late: map[bson.ObjectID]int{}, manual: map[bson.ObjectID]bool{}, cipher: cipher, now: now}

	for i, sup := range suppliers {
		created := start.AddDate(0, -6, i)
		s.suppliers = append(s.suppliers, inventory.Supplier{
			ID: bson.NewObjectIDFromTimestamp(created), Name: sup.name, Email: sup.email, LeadTimeDays: int64(sup.lead), CreatedAt: created,
		})
	}
	for i, p := range products {
		if l, ok := levels[p.sku]; ok {
			p.reorderPoint, p.reorderQty = l[0], l[1]
		}
		created := start.AddDate(0, -3, i)
		sid := s.suppliers[p.supplier].ID
		s.products = append(s.products, inventory.Product{
			ID: bson.NewObjectIDFromTimestamp(created), SKU: p.sku, Name: p.name, Category: p.category, Bin: p.bin,
			PriceCents: p.price, CostCents: p.cost, ReorderPoint: p.reorderPoint, ReorderQty: p.reorderQty,
			SupplierID: &sid, Version: 1, CreatedAt: created, UpdatedAt: created,
		})
		s.move(i, inventory.MovementInitial, p.reorderPoint+p.reorderQty, "opening stock", start.Add(7*time.Hour), nil, nil)
	}

	for d := range days {
		day := start.AddDate(0, 0, d)
		// Each day's events run in time order, so every movement's stock_after is what the
		// shelf held at that moment.
		var events []event
		if d%30 == 14 {
			events = append(events, event{day.Add(7 * time.Hour), func(at time.Time) error { s.stockCount(at); return nil }})
		}
		for _, po := range s.duePOs(day) {
			events = append(events, event{day.Add(time.Duration(9*3600+s.rng.IntN(3*3600)) * time.Second), func(at time.Time) error {
				s.receive(po, at, nil)
				return nil
			}})
		}
		events = append(events, s.story(d, day)...)
		// More orders on Saturdays, fewer on Sundays, and slow growth over the quarter.
		base := 13.0
		switch day.Weekday() {
		case time.Saturday:
			base = 19
		case time.Sunday:
			base = 8
		}
		n := int(base*(1+float64(d)/150)) + s.rng.IntN(6) - 2
		for range n {
			at := day.Add(time.Duration(8*3600+s.rng.IntN(13*3600)) * time.Second)
			if at.Before(now) {
				events = append(events, event{at, func(at time.Time) error { return s.order(at, now, cipher) }})
			}
		}
		slices.SortStableFunc(events, func(a, b event) int { return a.at.Compare(b.at) })
		for _, e := range events {
			if e.at.After(now) {
				continue // not happened yet: a delivery due later today stays on order
			}
			s.flushCancels(e.at)
			if err := e.run(e.at); err != nil {
				return nil, err
			}
		}
		s.flushCancels(day.AddDate(0, 0, 1))
		// The manager reorders every evening, except in the last two days.
		if d < days-2 {
			s.reorder(d, day.Add(18*time.Hour))
		}
	}
	s.draftForMugs(now)
	for i := range s.products {
		s.products[i].UpdatedAt = now
	}
	return s, nil
}

func (s *sim) pick() int {
	total := 0.0
	for _, p := range products {
		total += p.weight
	}
	r := s.rng.Float64() * total
	for i, p := range products {
		if r -= p.weight; r < 0 {
			return i
		}
	}
	return len(products) - 1
}

func (s *sim) order(at, now time.Time, cipher encrypter) error {
	channel, email := "web", ""
	switch r := s.rng.Float64(); {
	case r < 0.1:
		channel, email = "wholesale", cafes[s.rng.IntN(len(cafes))]
	case r < 0.35:
		channel = "shop"
	}
	if email == "" {
		email = fmt.Sprintf("%s.%s@example.com", firstNames[s.rng.IntN(len(firstNames))], lastNames[s.rng.IntN(len(lastNames))])
	}
	lines := 1 + s.rng.IntN(3)
	if channel == "wholesale" {
		lines += 1
	}
	o := inventory.Order{ID: bson.NewObjectIDFromTimestamp(at), Channel: channel, CreatedAt: at}
	used := map[int]bool{}
	for range lines {
		i := s.pick()
		if used[i] {
			continue
		}
		used[i] = true
		qty := int64(1)
		if s.rng.Float64() < 0.25 {
			qty = 2
		}
		if channel == "wholesale" && s.products[i].Category == "Coffee beans" {
			qty = int64(6 + s.rng.IntN(7))
		}
		if s.products[i].Stock < qty {
			continue // sold out: the sale is lost
		}
		p := s.products[i]
		o.Lines = append(o.Lines, inventory.OrderLine{ProductID: p.ID, SKU: p.SKU, Name: p.Name, Quantity: qty, PriceCents: p.PriceCents, CostCents: p.CostCents})
		o.TotalCents += qty * p.PriceCents
	}
	if len(o.Lines) == 0 {
		return nil
	}
	s.orderNo++
	o.Number = fmt.Sprintf("SO-%d", 10000+s.orderNo)
	o.IdempotencyKey = fmt.Sprintf("demo-%d", s.orderNo)
	sealed, err := cipher.Encrypt([]byte(email), o.ID[:])
	if err != nil {
		return err
	}
	o.EmailSealed = sealed
	for _, l := range o.Lines {
		s.move(s.index(l.SKU), inventory.MovementOrder, -l.Quantity, "order "+o.Number, at, &o.ID, nil)
	}

	// Older orders have shipped; the last day and a half is still being packed.
	age := now.Sub(at)
	o.Status, o.StatusAt = inventory.OrderPlaced, map[string]time.Time{inventory.OrderPlaced: at}
	// Orders are packed in two runs (afternoon for the morning's orders, next morning for
	// the rest) and the courier collects at half past five.
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	packed := day.Add(15*time.Hour + time.Duration(s.rng.IntN(120))*time.Minute)
	if at.Hour() >= 13 {
		packed = day.AddDate(0, 0, 1).Add(9*time.Hour + time.Duration(s.rng.IntN(120))*time.Minute)
	}
	shipped := time.Date(packed.Year(), packed.Month(), packed.Day(), 17, 30, 0, 0, time.UTC)
	cancelAt := at.Add(time.Duration(1+s.rng.IntN(4)) * time.Hour)
	switch {
	case s.rng.Float64() < 0.02 && age > 6*time.Hour && cancelAt.Before(now):
		s.cancels = append(s.cancels, cancel{cancelAt, len(s.orders)})
	case shipped.Before(now):
		o.Status = inventory.OrderShipped
		o.StatusAt[inventory.OrderPacked], o.StatusAt[inventory.OrderShipped] = packed, shipped
	case packed.Before(now):
		o.Status = inventory.OrderPacked
		o.StatusAt[inventory.OrderPacked] = packed
	}
	s.orders = append(s.orders, o)
	return nil
}

// reorder sends each supplier a purchase order for whatever is at its reorder point.
func (s *sim) reorder(d int, at time.Time) {
	bySupplier := map[int][]inventory.POLine{}
	for i, p := range s.products {
		if p.SKU == "KETTLE-GOOSE" && d >= days-45 {
			continue // its next order is the late one in story, so the kettles sell out
		}
		if p.Stock+s.inbound[i] > p.ReorderPoint {
			continue
		}
		bySupplier[products[i].supplier] = append(bySupplier[products[i].supplier],
			inventory.POLine{ProductID: p.ID, SKU: p.SKU, Name: p.Name, Quantity: p.ReorderQty, CostCents: p.CostCents})
	}
	for si := range suppliers {
		if lines := bySupplier[si]; len(lines) > 0 {
			s.newPO(si, lines, at)
		}
	}
}

func (s *sim) newPO(si int, lines []inventory.POLine, at time.Time) *inventory.PurchaseOrder {
	s.poNo++
	expected := at.AddDate(0, 0, suppliers[si].lead)
	ordered := at
	po := &inventory.PurchaseOrder{
		ID: bson.NewObjectIDFromTimestamp(at), Number: fmt.Sprintf("PO-%d", 1000+s.poNo), SupplierID: s.suppliers[si].ID,
		SupplierName: s.suppliers[si].Name, Status: inventory.POOrdered, Lines: lines, CreatedAt: at,
		OrderedAt: &ordered, ExpectedAt: &expected, Version: 2,
	}
	for _, l := range lines {
		po.TotalCents += l.Quantity * l.CostCents
		s.inbound[s.index(l.SKU)] += l.Quantity
	}
	// Most deliveries come on time; some a day or two late.
	if s.rng.Float64() < 0.2 {
		s.late[po.ID] = 1 + s.rng.IntN(2)
	}
	s.pos = append(s.pos, po)
	return po
}

// receive books in units of a purchase order's lines (all that's outstanding when qty is nil).
func (s *sim) receive(po *inventory.PurchaseOrder, at time.Time, qty map[string]int64) {
	for li, l := range po.Lines {
		q := l.Quantity - l.Received
		if qty != nil {
			q = qty[l.SKU]
		}
		if q <= 0 {
			continue
		}
		i := s.index(l.SKU)
		s.move(i, inventory.MovementReceipt, q, "received on "+po.Number, at, nil, &po.ID)
		po.Lines[li].Received += q
		s.inbound[i] -= q
	}
	po.Status, po.Version = inventory.POReceived, po.Version+1
	for _, l := range po.Lines {
		if l.Received < l.Quantity {
			po.Status = inventory.POPartiallyReceived
		}
	}
	if po.Status == inventory.POReceived {
		po.ReceivedAt = &at
	}
}

// duePOs lists the purchase orders that arrive on day.
func (s *sim) duePOs(day time.Time) []*inventory.PurchaseOrder {
	var due []*inventory.PurchaseOrder
	for _, po := range s.pos {
		if po.Status != inventory.POOrdered || s.manual[po.ID] {
			continue
		}
		if !po.ExpectedAt.AddDate(0, 0, s.late[po.ID]).After(day.Add(24 * time.Hour)) {
			due = append(due, po)
		}
	}
	return due
}

// stockCount is the monthly count: a few products turn out a unit or two short.
func (s *sim) stockCount(at time.Time) {
	for _, sku := range []string{"MUG-STONE-01", "CUP-CORTADO", "FILTER-100", "TEA-SENCHA-100"} {
		i := s.index(sku)
		diff := -int64(s.rng.IntN(3))
		reason := "stock count"
		if sku == "MUG-STONE-01" || sku == "CUP-CORTADO" {
			reason = "stock count: breakage"
		}
		if diff != 0 && s.products[i].Stock+diff >= 0 {
			s.move(i, inventory.MovementCount, diff, reason, at, nil, nil)
		}
	}
}

// story sets up what a manager finds today: a late kettle delivery that left them sold
// out, and a tea delivery that came in short.
func (s *sim) story(d int, day time.Time) []event {
	switch d {
	case days - 13:
		return []event{{day.Add(17 * time.Hour), func(at time.Time) error {
			k := s.products[s.index("KETTLE-GOOSE")]
			po := s.newPO(1, []inventory.POLine{{ProductID: k.ID, SKU: k.SKU, Name: k.Name, Quantity: 12, CostCents: k.CostCents}}, at)
			po.Note = "Supplier says the shipment left the factory late."
			s.manual[po.ID] = true
			return nil
		}}}
	case days - 8:
		return []event{{day.Add(10 * time.Hour), func(at time.Time) error {
			var tea []inventory.POLine
			for _, sku := range []string{"TEA-SENCHA-100", "TEA-ASSAM-100", "TEA-CHAI-100"} {
				p := s.products[s.index(sku)]
				tea = append(tea, inventory.POLine{ProductID: p.ID, SKU: p.SKU, Name: p.Name, Quantity: 40, CostCents: p.CostCents})
			}
			po := s.newPO(3, tea, at)
			po.Note = "Chai is back-ordered; Assam came in short."
			s.manual[po.ID] = true
			return nil
		}}}
	case days - 2:
		return []event{{day.Add(10 * time.Hour), func(at time.Time) error {
			for _, po := range s.pos {
				if s.manual[po.ID] && po.SupplierID == s.suppliers[3].ID {
					s.receive(po, at, map[string]int64{"TEA-SENCHA-100": 40, "TEA-ASSAM-100": 24})
				}
			}
			return nil
		}}, {day.Add(15 * time.Hour), func(at time.Time) error {
			// A café's big order takes two coffees below their reorder point after the last
			// reorder run, so the manager has something to reorder today.
			return s.bigWholesaleOrder(at)
		}}}
	}
	return nil
}

func (s *sim) bigWholesaleOrder(at time.Time) error {
	o := inventory.Order{ID: bson.NewObjectIDFromTimestamp(at), Channel: "wholesale", CreatedAt: at}
	for _, sku := range []string{"BEANS-KEN-250", "BEANS-DECAF-250", "FILTER-100", "CLEAN-TABS", "TEA-SENCHA-100", "CUPS-TOGO-50", "GIFT-BOX", "CUP-CORTADO"} {
		i := s.index(sku)
		p := s.products[i]
		qty := p.Stock - p.ReorderPoint + 3
		if s.inbound[i] > 0 || qty <= 0 || qty >= p.Stock || len(o.Lines) == 2 {
			continue
		}
		o.Lines = append(o.Lines, inventory.OrderLine{ProductID: p.ID, SKU: p.SKU, Name: p.Name, Quantity: qty, PriceCents: p.PriceCents, CostCents: p.CostCents})
		o.TotalCents += qty * p.PriceCents
	}
	if len(o.Lines) == 0 {
		return nil
	}
	s.orderNo++
	o.Number = fmt.Sprintf("SO-%d", 10000+s.orderNo)
	o.IdempotencyKey = fmt.Sprintf("demo-%d", s.orderNo)
	sealed, err := s.cipher.Encrypt([]byte(cafes[0]), o.ID[:])
	if err != nil {
		return err
	}
	o.EmailSealed = sealed
	o.Status, o.StatusAt = inventory.OrderPacked, map[string]time.Time{inventory.OrderPlaced: at, inventory.OrderPacked: at.Add(30 * time.Minute)}
	if at.Add(30 * time.Minute).After(s.now) {
		o.Status, o.StatusAt = inventory.OrderPlaced, map[string]time.Time{inventory.OrderPlaced: at}
	}
	for _, l := range o.Lines {
		s.move(s.index(l.SKU), inventory.MovementOrder, -l.Quantity, "order "+o.Number, at, &o.ID, nil)
	}
	s.orders = append(s.orders, o)
	return nil
}

// draftForMugs leaves a purchase order that hasn't been sent yet.
func (s *sim) draftForMugs(now time.Time) {
	var mugs []inventory.POLine
	for _, sku := range []string{"MUG-STONE-01", "MUG-STONE-02", "TUMBLER-STEEL"} {
		p := s.products[s.index(sku)]
		mugs = append(mugs, inventory.POLine{ProductID: p.ID, SKU: p.SKU, Name: p.Name, Quantity: 24, CostCents: p.CostCents})
	}
	draft := s.newPO(2, mugs, now.Add(-3*time.Hour))
	for _, l := range mugs {
		s.inbound[s.index(l.SKU)] -= l.Quantity // a draft isn't on its way yet
	}
	draft.Status, draft.OrderedAt, draft.ExpectedAt, draft.Version = inventory.PODraft, nil, nil, 1
	draft.Note = "Spring glaze colours. Check with the studio first."
}
