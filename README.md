# gin-inventory-api

An inventory and orders API in Go, built on [Gin](https://gin-gonic.com) and MongoDB. It keeps stock correct when many orders arrive at once, encrypts customer emails at rest with AES-256-GCM, and reports errors to Sentry.

> Portfolio project, built with AI-assisted engineering.

## Demo

**[Open the live app](https://stockroom-demo-9arw.onrender.com/)**: runs on a free server that sleeps when idle, so the first visit can take about a minute. The data is made up and resets when it restarts.

**[See it working](https://csjony.github.io/gin-inventory-api/)**: screenshots taken by CI from the running server.

![30 orders for the last 3 kettles](https://csjony.github.io/gin-inventory-api/shots/rush.png)

The server also serves **Stockroom**, a small web app at `/` (plain JavaScript, embedded in the binary with `go:embed`): products and stock, a restock button, an order form, the stock history of each product, recent orders, and a rush test that sends 30 orders for the last few kettles at the same moment.

With `INVENTORY_DEMO=true` the server empties its database and loads a made-up coffee shop at every start. Hosted, it runs against a free MongoDB Atlas cluster, which is a replica set and so supports the transactions.

## What it shows

- **Stock that can't go negative.** Every removal is a conditional update that only matches while enough stock is left, so two buyers can't both take the last unit. A test fires 40 orders at a product with 10 in stock and checks that exactly 10 succeed.
- **All-or-nothing orders.** An order with several lines runs in a MongoDB multi-document transaction: either every line gets its stock, or none does. Lines are locked in a fixed order so concurrent orders don't deadlock.
- **Idempotent orders.** `POST /v1/orders` needs an `Idempotency-Key` header. Retrying with the same key returns the original order instead of taking stock twice; reusing a key for a different order is refused.
- **Audit trail.** Every stock change writes a movement record in the same transaction, with its reason and order.
- **Safe concurrent edits.** Product updates carry the version the client read; a stale version gets a 409 instead of silently overwriting someone else's change.
- **Encryption at rest.** Customer emails on orders are encrypted with AES-256-GCM before they reach MongoDB, with a fresh nonce each time and the order id as associated data, so a value copied onto another order won't decrypt.
- **Operations.** Structured JSON logs with request ids, a `/healthz` that pings the database, graceful shutdown, Sentry for panics and server errors (off when `SENTRY_DSN` is empty), and a distroless non-root Docker image.
- **Tests on a real database.** Store and HTTP tests run against a MongoDB replica set, each in a throwaway database, with Go's race detector on.

## API

| Method | Path | What it does |
|---|---|---|
| POST | `/v1/products` | Create a product (`sku`, `name`, `price_cents`, `stock`) |
| GET | `/v1/products?limit=&after=` | List products; pass `next` from the last page as `after` |
| GET | `/v1/products/{id}` | One product |
| PATCH | `/v1/products/{id}` | Change `name` or `price_cents`; send the `version` you read |
| POST | `/v1/products/{id}/stock` | Add or remove stock (`delta`, `reason`) |
| GET | `/v1/products/{id}/movements` | Latest stock changes |
| POST | `/v1/orders` | Place an order (`customer_email`, `items`), with an `Idempotency-Key` header |
| GET | `/v1/orders` | The 50 most recent orders |
| GET | `/v1/orders/{id}` | One order |
| GET | `/healthz` | Database reachable? |

Errors are JSON: `400` for bad input, `404`, `409` for duplicates, version clashes and missing stock (with `sku`, `requested` and `available`).

```bash
curl -s localhost:8080/v1/products -d '{"sku":"KB-1","name":"Keyboard","price_cents":4500,"stock":3}'
curl -s localhost:8080/v1/orders -H 'Idempotency-Key: 7f3c' \
  -d '{"customer_email":"ana@example.com","items":[{"product_id":"<id>","quantity":1}]}'
```

## Run it

```bash
make mongo                                   # one-node replica set in Docker
export FIELD_ENCRYPTION_KEY=$(openssl rand -base64 32)
make run
make test
```

Or everything in Docker:

```bash
FIELD_ENCRYPTION_KEY=$(openssl rand -base64 32) docker compose up --build
```

Settings are in `.env.example`.

## Layout

```
cmd/server/            startup, config, graceful shutdown, Sentry
internal/api/          Gin routes, request ids, access logs, error mapping
internal/inventory/    products, stock, orders and the rules that keep them right
internal/fieldcrypt/   AES-256-GCM field encryption
internal/demo/         the made-up shop for the public demo
internal/web/          the browser app, embedded in the binary
internal/testmongo/    a fresh database per test
```
