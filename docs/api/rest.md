# NexusDB REST API (current local node)

The node serves HTTP on `127.0.0.1:8080` by default. Requests and responses
use JSON unless an endpoint is identified as Prometheus text. Query bodies are
limited to 1 MiB. Each query request contains exactly one SQL-like statement.

## Endpoints

| Method and path | Purpose |
| --- | --- |
| `GET /health` | Process health (`{"status":"ok"}`) |
| `POST /query` | Execute one SQL-like statement |
| `GET /schema` | List tables from persisted schema metadata |
| `GET /schema/{table}` | Describe a table's persisted columns |
| `GET /status` | Node identifier, state, address, data directory, and current standalone consensus status |
| `GET /history` | Bounded recent query history (up to 500 requests) |
| `GET /events` | Bounded recent query completion/error events |
| `GET /metrics` | Prometheus text counters for query count, errors, and cumulative execution time |

Example request:

```http
POST /query
Content-Type: application/json

{"query":"SELECT * FROM students WHERE id = 101"}
```

Successful query responses use the executor result shape:

```json
{"columns":["id","name"],"rows":[[101,"Rahul"]],"rows_affected":0}
```

Errors return a JSON `error` string and an HTTP 4xx status. Syntax, schema, and
constraint failures use HTTP 400. Unsupported methods use HTTP 405. The API
records query text in bounded local history, so queries may include sensitive
literal values; this prototype has no authentication or role system.

## Local startup

```sh
go run ./cmd/nexusdb -id node1 -listen 127.0.0.1:8080 -data-dir ./data/node1
```

In another terminal:

```sh
go run ./cmd/nexus-cli -url http://127.0.0.1:8080
```

The CLI submits one statement at a time, terminated by a semicolon. It also
supports `\help`, `\tables`, `\status`, `\history`, and `\quit`.

## Exposure and limits

The node rejects non-loopback listen addresses unless `--allow-remote` is
passed. That flag does not add authentication or TLS; do not expose the
prototype to an untrusted network. Browser CORS is disabled unless origins are
explicitly configured with `--cors-origins`.

The engine accepts requests concurrently at the HTTP layer, but one `Executor`
serializes query execution in-process. Metrics cover queries only; CPU, memory,
disk, Raft, replication, and cluster-wide statistics are not yet available.
