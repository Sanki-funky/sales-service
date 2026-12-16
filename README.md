# sales-service

Šank sales recording, cancellations and transactional outbox.

## Running

The service needs PostgreSQL. Start one in Docker, then apply the migrations and run the service:

```sh
docker run -d --name sales-db -p 5434:5432 \
  -e POSTGRES_USER=sales -e POSTGRES_PASSWORD=sales -e POSTGRES_DB=sales_db \
  postgres:19-alpine
docker run -d --name sales-nats -p 4222:4222 nats:2-alpine -js
go run ./cmd/api migrate
go run ./cmd/api
```

The second container is NATS with JetStream (`-js`). Sales publishes a `sales.completed` event for
every sale there; see [api/events](api/events/README.md).

The container uses port `5434` on your machine, so it doesn't clash with a Postgres you may have
installed (`5432`) or with catalog-service's container (`5433`). The default `DATABASE_URL` points
at it. Stop it with `docker stop sales-db` and start it again with `docker start sales-db`; the
data stays until you `docker rm` it.

The server listens on port `8082` and logs JSON to stdout. Stop it with Ctrl+C: it finishes in-flight requests before exiting. A second Ctrl+C stops it immediately.

It also starts while the database is down: `/health/ready` then answers `503` with the database
error, and turns `200` as soon as the database is back.

NATS isn't a readiness check on purpose: while NATS is down, sales are still recorded and their
events wait in the outbox table. A background relay publishes them once NATS is back.

`POST /sales` asks catalog-service (`CATALOG_URL`) for each product's price and recipe version, so
catalog must run too. While it's down or slow (over `CATALOG_TIMEOUT`), sales answer `503` and
nothing is recorded.

## Configuration

Settings come from environment variables. Every one is optional and has a working default, so the service starts with none set. An invalid value stops the service at startup with an error naming the variable.

| Variable           | Default | Meaning                                                 |
| ------------------ | ------- | ------------------------------------------------------- |
| `PORT`             | `8082`  | HTTP port for the API, health checks and metrics        |
| `LOG_LEVEL`        | `info`  | Minimum log level: `debug`, `info`, `warn` or `error`   |
| `SHUTDOWN_TIMEOUT` | `10s`   | How long in-flight requests get to finish after SIGTERM |
| `DATABASE_URL`     | `postgres://sales:sales@localhost:5434/sales_db?sslmode=disable` | PostgreSQL connection URL. It holds the password, so it's never logged. |
| `NATS_URL`         | `nats://localhost:4222` | NATS server with JetStream for the events. Never logged, as it may hold credentials. |
| `CATALOG_URL`      | `http://localhost:8080` | catalog-service's base URL, for each product's price and recipe version |
| `CATALOG_TIMEOUT`  | `2s`    | How long one sale waits for catalog before answering `503` |

[.env.example](.env.example) lists them. For example:

```sh
PORT=9090 LOG_LEVEL=debug go run ./cmd/api
```

To add a setting, add a field to `Config` in [internal/config/config.go](internal/config/config.go) and one `read(...)` line in `FromLookup` (`readSecret(...)` if the value holds a password), then document it here and in `.env.example`.

## Logs

The service writes JSON lines to stdout, so they show up wherever you run it:

```sh
cd sales-service
LOG_LEVEL=debug go run ./cmd/api
```

Raw JSON is hard to read, so pipe it through `jq` to get pretty, colored output:

```sh
LOG_LEVEL=debug go run ./cmd/api | jq
```

To see only errors:

```sh
go run ./cmd/api | jq 'select(.level == "ERROR")'
```

## Endpoints

| Endpoint            | Purpose                                                                                                                                                                   |
| ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /health/live`  | `200` with an empty body while the process can answer HTTP. Never checks dependencies. Kubernetes liveness probe.                                                         |
| `GET /health/ready` | `200 {"status":"ok"}` when the service can take traffic. `503` with the failing checks, or `{"status":"shutting down"}` once shutdown starts. Kubernetes readiness probe. |
| `GET /metrics`      | Prometheus metrics: `http_requests_total` and `http_request_duration_seconds` per route, plus Go runtime and process metrics.                                             |
| `POST /sales`       | Records a sale. See [api/openapi.yaml](api/openapi.yaml). |
| `GET /sales`        | The newest sales first; `?locationId=` and `?limit=` (1–100, default 50). |

```sh
curl -i http://localhost:8082/health/live
curl -i http://localhost:8082/health/ready
curl http://localhost:8082/metrics
```

Every request is logged with its method, path, route, status and duration. Health and metrics requests are logged at `debug` level so probes don't flood the logs.

## Layout

```text
cmd/api/                    main: config, logger, wiring, signal handling, the migrate command
internal/config/            environment variables -> Config
internal/domain/            Sale, its lines and the sales.completed event, with their rules
internal/usecase/           recording and listing sales, the outbox relay, and the interfaces they need
internal/tenant/            the current request's tenant, carried in its context
internal/adapters/postgres/ connection pool, migrations, sale repository and outbox
internal/adapters/catalog/  REST client for catalog-service: prices and recipe versions
internal/adapters/nats/     NATS connection and the JetStream publisher
internal/adapters/events/   domain events -> the JSON in api/events
internal/web/httpapi/       routes, tenant header, problem responses, sale handlers, health, metrics, server lifecycle
migrations/                 SQL schema changes, embedded in the binary (see its README)
api/                        contracts: openapi.yaml for REST, events/ for the NATS events
```

This is the onion structure from the platform [development guide](https://github.com/Sanki-funky/platform/blob/main/docs/development.md).

### How a sale flows

1. `POST /sales` → the handler decodes the body and calls `usecase.Sales.Create`.
2. The use case checks the input, then asks `Catalog` for each product's current price and recipe
   version, and builds the `domain.Sale` and its `domain.SaleCompleted` event. The
   `catalog.Client` does that over REST: `GET /products` for the prices, then
   `GET /products/{id}/recipe` for each product, forwarding `X-Tenant-ID`.
3. `postgres.SaleRepository.Create` saves the sale, its lines and the event (in `outbox`) in **one
   transaction**: either all exist or none does.
4. `usecase.Relay` runs in the background. Every second it takes unpublished outbox rows and sends
   them to JetStream with `Nats-Msg-Id` = the event id, then marks them as published.
5. Inventory reads `sales.completed` from the `SALES` stream and deducts the ingredients.

Requests to the business endpoints carry the tenant in the `X-Tenant-ID` header (a UUID) until
Keycloak is in place. Errors use the problem details format (RFC 9457):
`{"title": "Bad Request", "status": 400, "detail": "..."}`.

## Tests

```sh
go test ./...
```

The database tests in `internal/adapters/postgres` need a real Postgres and are skipped without one.
With the container from [Running](#running) started:

```sh
TEST_DATABASE_URL=postgres://sales:sales@localhost:5434/sales_db?sslmode=disable go test ./...
```

Each test creates its own empty database on that server and drops it at the end, so the data in
`sales_db` is never touched.
