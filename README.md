# Stockroom (gin-inventory-api)

An inventory system in **Go**, built on [Gin](https://gin-gonic.com) and **MongoDB**: stock, sales orders, suppliers, purchase orders and receiving, stock counts and reports. It keeps stock right when many orders arrive at once, writes every change to an audit history in the same transaction, and encrypts customer emails at rest.

> Portfolio project, built with AI-assisted engineering. I designed it, reviewed every file and can walk through any part of it.

[![CI](https://github.com/csjony/gin-inventory-api/actions/workflows/ci.yml/badge.svg)](https://github.com/csjony/gin-inventory-api/actions/workflows/ci.yml)

## Demo

**[Open the live app](https://stockroom-demo-9arw.onrender.com/)**: no sign-in. It runs on a free server that sleeps when idle, so the first visit can take about a minute. The shop is made up and resets when the server restarts.

**[See it working](https://csjony.github.io/gin-inventory-api/)**: screenshots taken by CI from the running app.

![Overview](https://csjony.github.io/gin-inventory-api/shots/overview.png)

The demo is **Northbeam Coffee**, a made-up roaster with 24 products, 5 suppliers and 90 days of history: about 1,400 orders from its online shop, café counter and wholesale customers, deliveries that arrive on time or a day late, and monthly stock counts that find a broken mug or two. Today, a late kettle delivery has left them sold out, a tea delivery came in short, and a draft order for mugs hasn't been sent.

The web app (plain JavaScript, embedded in the binary with `go:embed`) has:

| Page | What it shows |
| --- | --- |
| **Overview** | Sales and gross margin for 30 days against the 30 before, stock value at cost and retail, sales by channel, best sellers, and what needs attention |
| **Stock** | Every product against its reorder point, how many days it lasts at the current pace, what's on order; a drawer with 60 days of stock rebuilt from the history, adjustments, counts and edits |
| **Orders** | To pack, to ship, shipped and cancelled; pack and ship in bulk; cancelling puts the stock back |
| **Purchasing** | Reorder suggestions grouped by supplier, purchase orders from draft to received, booking in part deliveries |
| **Suppliers** | Delivery times, open orders, and how often each supplier was on time |
| **Concurrency lab** | 30 orders for the last 3 grinders at once, and the same order sent twice with one Idempotency-Key |

## What it shows

- **Stock that can't go negative.** Every removal is a conditional update that only matches while enough stock is left, so two buyers can't both take the last unit. A test fires 40 orders at a product with 10 in stock and checks that exactly 10 succeed.
- **All-or-nothing changes.** An order with several lines, a cancellation that restocks, and a delivery booked in each run in one MongoDB multi-document transaction. Lines are locked in a fixed order so concurrent orders don't deadlock.
- **Order fulfilment as a state machine.** Placed, packed, shipped or cancelled; moves that skip a step, or cancel twice, are refused, so stock is never put back twice.
- **Purchasing.** Purchase orders go from draft to ordered (with an expected date from the supplier's delivery time) to partly or fully received. A line can't receive more than was ordered. Reorder suggestions count what's already on the way, in whole reorder quantities.
- **Audit history.** Every stock change writes a movement with its kind, reason, the level after it, and the order or purchase order behind it. A product's 60-day chart is rebuilt from these records.
- **Stock counts.** A count sets the stock to what's on the shelf and records the difference, guarded by the product's version so a sale mid-count retries instead of getting lost.
- **Reports with aggregation pipelines.** Units sold and units on order per product, sales per day, margin from the cost copied onto each order line, stock value by category.
- **Idempotent orders.** `POST /v1/orders` needs an `Idempotency-Key`; a retry returns the original order, and reusing a key for a different order is refused.
- **Safe concurrent edits.** Product and purchase order updates carry the version the client read; a stale version gets a 409.
- **Encryption at rest.** Customer emails are encrypted with AES-256-GCM before they reach MongoDB, with the order id as associated data, so a value copied onto another order won't decrypt.
- **Operations.** Structured JSON logs with request ids, `/healthz` that pings the database, graceful shutdown, Sentry for panics and server errors, and a distroless non-root Docker image.

## Architecture

```mermaid
flowchart LR
  UI[Web app<br/>embedded, plain JS] --> API
  C[API clients] --> API
  subgraph Service["Go service"]
    API[Gin router<br/>request ids · logs · errors] --> INV
    INV[inventory.Store<br/>rules · transactions · reports]
    INV --> FC[fieldcrypt<br/>AES-256-GCM]
  end
  INV --> M[(MongoDB replica set<br/>products · orders · stock_movements<br/>suppliers · purchase_orders · counters)]
  API -. panics, 5xx .-> S[Sentry]
```

**Placing an order:** the next order number comes from a counter (outside the transaction, so busy traffic doesn't queue on one document). Then, in one transaction, each product's stock is taken with `{_id, stock: {$gte: qty}}` and `$inc`, a movement is written for each line, and the order is inserted. If any line is short, nothing is taken and the client gets a 409 with the SKU and what's available. A duplicate idempotency key, even from a racing request, returns the order that won.

## API

| Method | Path | What it does |
|---|---|---|
| POST | `/v1/products` | Create a product (`sku`, `name`, `price_cents`, `cost_cents`, `stock`, `category`, `reorder_point`, `reorder_qty`, `supplier_id`, `bin`) |
| GET | `/v1/products?limit=&after=` | List products, paged by id |
| GET, PATCH | `/v1/products/{id}` | One product; change it by sending the `version` you read |
| POST | `/v1/products/{id}/stock` | Add or remove stock (`delta`, `reason`) |
| POST | `/v1/products/{id}/count` | Record a stock count (`counted`, `note`) |
| GET | `/v1/products/{id}/movements` | Latest stock changes |
| GET | `/v1/products/{id}/history?days=` | Daily stock, sales and deliveries |
| GET | `/v1/stock` | Every product with units sold in 30 days, days left, units on order and status |
| POST | `/v1/orders` | Place an order (`customer_email`, `channel`, `items`), with an `Idempotency-Key` header |
| GET | `/v1/orders?status=&limit=` | Orders, newest first |
| GET | `/v1/orders/{id}` | One order |
| POST | `/v1/orders/{id}/status` | `packed`, `shipped` or `cancelled` |
| GET, POST | `/v1/suppliers` | Suppliers |
| GET, POST | `/v1/purchase-orders` | Purchase orders (`?open=1`); create with `supplier_id`, `lines`, and `submit` to send at once |
| POST | `/v1/purchase-orders/{id}/submit`, `/receive`, `/cancel` | Send, book in (all, or `lines` by product id), cancel |
| GET | `/v1/reorder-suggestions` | What to reorder, grouped by supplier |
| GET | `/v1/dashboard` | The overview figures |
| GET | `/healthz` | Database reachable? |

Errors are JSON: `400` for bad input, `404`, and `409` for duplicates, version clashes, impossible status changes and missing stock (with `sku`, `requested` and `available`).

```bash
curl -s localhost:8080/v1/orders -H 'Idempotency-Key: 7f3c' \
  -d '{"customer_email":"ana@example.com","channel":"web","items":[{"product_id":"<id>","quantity":1}]}'
```

## Run it

```bash
make mongo                                   # one-node replica set in Docker
export FIELD_ENCRYPTION_KEY=$(openssl rand -base64 32)
INVENTORY_DEMO=true make run                 # http://localhost:8080, with the demo shop
make test
```

Or everything in Docker:

```bash
FIELD_ENCRYPTION_KEY=$(openssl rand -base64 32) docker compose up --build
```

Settings are in `.env.example`. With `INVENTORY_DEMO=true` the server empties its database and loads the demo shop at every start. Hosted, it runs against a free MongoDB Atlas cluster, which is a replica set and so supports the transactions.

## Layout

```
cmd/server/            startup, config, graceful shutdown, Sentry
internal/api/          Gin routes, request ids, access logs, error mapping
internal/inventory/    products, stock and orders (store.go), suppliers and purchasing, reports
internal/fieldcrypt/   AES-256-GCM field encryption
internal/demo/         the demo shop: 90 days simulated in memory, then written in bulk
internal/web/          the browser app, embedded in the binary
internal/testmongo/    a fresh database per test
```

## Tests

Store and HTTP tests run against a real MongoDB replica set, each in a throwaway database, with Go's race detector on: concurrent orders never oversell, orders take all or nothing, idempotent retries, encryption at rest, optimistic updates, purchase orders received in parts (and never over), cancelling restocks once, stock counts, reorder suggestions that count what's on order, history and dashboard figures, and the HTTP flows. The demo's 90-day simulation has its own test without a database: replaying every product's movements in time order must give its stock, never below zero.

## What I'd add next

- Several warehouses, with transfers between them
- Lot numbers and best-before dates for the coffee
- A webhook when a product falls to its reorder point
- Sign-in, with roles for the shop floor and purchasing
