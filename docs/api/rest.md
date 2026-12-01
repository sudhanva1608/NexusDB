# NexusDB REST API (current local node)

The node serves HTTP on `127.0.0.1:8080` and Raft RPC on `127.0.0.1:9081` by default. Requests and responses
use JSON unless an endpoint is identified as Prometheus text. Query bodies are
limited to 1 MiB. Each query request contains exactly one SQL-like statement.

## Endpoints

| Method and path | Purpose |
| --- | --- |
| `GET /health` | Process health (`{"status":"ok"}`) |
| `POST /query` | Execute one SQL-like statement |
| `GET /schema` | List tables from persisted schema metadata |
| `GET /schema/{table}` | Describe a table's persisted columns |
| `GET /status` | Node identifier, state, address, data directory, and live local Raft role, term, vote, leader, and peer count |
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

To run three independent local nodes, use a separate HTTP port, Raft port, and
data directory per process. Configure each node with the other two Raft
addresses, for example:

```sh
go run ./cmd/nexusdb -id n1 -listen 127.0.0.1:8081 -raft-listen 127.0.0.1:9081 -peers n2=127.0.0.1:9082,n3=127.0.0.1:9083 -data-dir ./data/n1
go run ./cmd/nexusdb -id n2 -listen 127.0.0.1:8082 -raft-listen 127.0.0.1:9082 -peers n1=127.0.0.1:9081,n3=127.0.0.1:9083 -data-dir ./data/n2
go run ./cmd/nexusdb -id n3 -listen 127.0.0.1:8083 -raft-listen 127.0.0.1:9083 -peers n1=127.0.0.1:9081,n2=127.0.0.1:9082 -data-dir ./data/n3
```

`GET /status` reports each node's local view. In this milestone elections only
select a leader; query writes are still applied locally and are not replicated.

The CLI submits one statement at a time, terminated by a semicolon. It also
supports `\help`, `\tables`, `\status`, `\history`, and `\quit`.

## Exposure and limits

The node rejects non-loopback listen addresses unless `--allow-remote` is
passed. That flag does not add authentication or TLS; do not expose the
prototype to an untrusted network. Browser CORS is disabled unless origins are
explicitly configured with `--cors-origins`.

The engine accepts requests concurrently at the HTTP layer, but one `Executor`
serializes query execution in-process. Metrics cover query counts, errors, and
duration only. Raft election state is available through `/status`; CPU, memory,
disk, replication, and cluster-wide metrics are not yet available.
