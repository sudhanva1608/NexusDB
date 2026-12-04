# NexusDB REST API (current local node)

The node serves HTTP on `127.0.0.1:8080` and Raft RPC on `127.0.0.1:9081` by default. Requests and responses
use JSON unless an endpoint is identified as Prometheus text. Query bodies are
limited to 1 MiB. Each query request contains exactly one SQL-like statement.

## Endpoints

| Method and path | Purpose |
| --- | --- |
| `GET /health` | Process health (`{"status":"ok"}`) |
| `GET /ready` | Local participation readiness; HTTP 503 during startup/elections or a local fault; does not confirm quorum |
| `POST /query` | Execute one SQL-like statement |
| `POST /kv` | Execute a native key-value command |
| `POST /records` | Browse, insert, update or delete a relational record |
| `GET /cluster` | Sample reachability, role, term and log indexes from configured members |
| `GET /cluster/stream` | Stream current membership samples as server-sent events |
| `GET /raft?node=n2` | Inspect one configured member's role, protocol events, election history and retained log metadata |
| `GET /schema` | List tables from persisted schema metadata |
| `GET /schema/{table}` | Describe a table's persisted columns |
| `GET /status` | Node identifier, state, address, data directory, local Raft role, term, vote, leader, peer count, commit index, applied index, and last log index |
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

In a replicated deployment, successful SQL responses also include a
`consensus` object with the serving leader's `node`, `term`, `commit_index`
and `applied_index`. These indexes describe the leader's log prefix sampled
after execution in the statement's leadership term. The indexes can cover
additional entries and do not measure follower catch-up.

Errors return a JSON `error` string. Syntax, schema, and constraint failures
use HTTP 400; writes rejected on a non-leader use HTTP 409; writes that cannot
reach a quorum use HTTP 503. A returned Raft storage fault also uses HTTP 503
and requires restarting the affected process after addressing the underlying
error. The node steps down; subsequent SQL requests can return HTTP 409 from
the leadership check. Inspect `/status` for the retained `last_error`.
Neither response establishes that a failed write was rolled back.
Unsupported methods use HTTP 405. The API records
query text in bounded local history, so queries may include sensitive literal
values; this prototype has no authentication or role system.

## Raft inspection

Omit `node` to inspect the serving node. A configured peer ID selects that
member over Raft RPC. Unknown IDs return HTTP 400. An unreachable configured
member returns HTTP 503. Each reply samples one member under its state lock.

- `events` contains the newest 256 recorded protocol events, newest first.
  Each event has a process-local sequence number, wall-clock time, type,
  local term, role and log index. Peer and count depend on the event type.
  Heartbeats are sampled at most once per second per node.
- `elections` retains 32 campaign and follower transitions independently of
  the protocol window. A win can include elapsed campaign time in nanoseconds.
- `entries` contains metadata for up to 64 newest retained entries, including
  index, term, operation and value length. The reply omits keys and values.
  `snapshot_index` identifies the compacted boundary.
- `peer_failures` retains one record per configured peer with the last failed
  vote/append RPC method, error (bounded to 512 bytes), timestamp and cumulative
  count. Success does not erase historical evidence. It resets on process restart.

Both event windows reset at process startup. Sequence numbers order events
on the sampled process. Comparing wall clocks across nodes requires clock
synchronization. Diagnostics are local observations and require no quorum.

## Table records

Send one JSON object per request to `/records`, or `/api/records` through
Studio. Examples below assume a table with `id INT PRIMARY KEY` and `note TEXT`.

```jsonl
{"table":"notes","operation":"insert","fields":{"id":"9007199254740993","note":"First draft"}}
{"table":"notes","operation":"list","limit":10,"search":"draft"}
```

A page contains column definitions and rows with an opaque `id`, content
`version` and `fields`. Values use string or JSON null throughout the wire
format so clients can preserve 64-bit integers, empty strings and nulls.
The server validates field values against the stored column types.

Pass the page's optional `next` as `after` to continue in storage-key order.
Page size defaults to 25 and supports 1–100. Search matches a case-insensitive
substring of any displayed field across the table. Each page takes a fresh
majority read barrier. Concurrent changes can affect subsequent pages.

To update a row, send `operation: "update"`, its table, its returned `id`
and `version`, and a `fields` object with the changed non-primary columns.
To delete it, send `operation: "delete"` with the same table, ID and version.
A changed or missing row returns HTTP 409. Successful mutations return
`rows_affected: 1`. Writes use the same replicated state machine as SQL.

## Native key-value requests

Send one JSON object per request through the gateway at `/api/kv` or directly
to a node at `/kv`. For example, each line below is a separate request body.

```jsonl
{"operation":"SET","key":"demo/greeting","value":"hello NexusDB"}
{"operation":"GET","key":"demo/greeting"}
{"operation":"EXISTS","key":"demo/greeting"}
{"operation":"KEYS","key":"demo/","limit":20}
{"operation":"DELETE","key":"demo/greeting"}
```

`SET` replaces the value and accepts an empty string. Keys can contain up to
1024 UTF-8 bytes, and the value can contain up to 256 KiB. SQL metadata and
native keys occupy separate prefixes in the durable state machine.
`GET` returns columns `key` and `value`, with zero rows for an absent key.
`DELETE` reports zero or one affected row. `EXISTS` returns one Boolean.

For `KEYS`, pass the prefix in `key`, or pass an empty string to browse all
native keys. Results are lexically ordered, with a default limit of 100 and
a maximum of 1000. Use the last returned key as the exclusive `after` cursor
on the next request. Each page observes the state at its own read barrier.
Scanning currently sorts the matching keys in memory before slicing a page.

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

`GET /status` reports each node's local view. A write request sent to a
non-leader returns an error; the API does not redirect or forward it. The leader
waits for durable log storage on a majority before applying each individual
key mutation to its local WAL. Followers apply committed entries when they
receive an updated commit index. If quorum is lost, an error may have an
uncertain outcome: an entry left in the log can be committed later. Read-only
SQL is served by the leader after a current-term entry is committed and a
majority responds to the read barrier; follower reads return HTTP 409. If the
barrier cannot reach a majority, the request returns HTTP 503. Multi-key SQL
statements remain sequential and are not atomic as a group.

The CLI submits one statement at a time, terminated by a semicolon. It also
supports `\help`, `\tables`, `\status`, `\history`, and `\quit`.

## Exposure and limits

The node rejects non-loopback listen addresses unless `--allow-remote` is
passed. That flag does not add authentication or TLS; do not expose the
prototype to an untrusted network. Browser CORS is disabled unless origins are
explicitly configured with `--cors-origins`.

For the local Studio development server, allow its origin explicitly:

```sh
go run ./cmd/nexusdb -id node1 -listen 127.0.0.1:8080 -data-dir ./data/node1 -cors-origins http://127.0.0.1:5173
```

The Studio preview consumes `/status`, `/schema`, `/history`, `/events`, and
`/performance` for display and sends SQL-like statements to `POST /query`. Those
endpoints describe one local node. Commit index reports local Raft progress;
inspect the other configured members through `GET /cluster`. Its response
contains the observer ID, sample time, reachable count, majority size, and
one entry per member. Each reachable member reports its own term, role and
indexes. Reachability is relative to the observer at the time of its probe.
`GET /cluster/stream` emits the same payload as a named `cluster` SSE event,
immediately and then every two seconds. Each node admits eight streams.

The engine accepts requests concurrently at the HTTP layer, but one `Executor`
serializes query execution in-process. Performance measurements cover SQL, native key requests and relational explorer operations once they reach the executor.

### Performance measurements

`GET /performance?seconds=60` also accepts 300 and 900 seconds. The observer samples its own process and queries each configured peer concurrently. Each member returns its ID, Raft status, recent protocol events and resource measurements. An unreachable member has a null sample. The cluster view spans independent sample times.

The workload window contains five-second UTC buckets with completed request counts, SQL counts, reads, writes and errors. SQL overlaps the read and write categories. The denominator excludes time before startup and includes only the observed portion of the current bucket. Mean latency uses measured execution time. P50, P95 and P99 are histogram upper bounds in milliseconds. An empty distribution has null percentiles.

Resources include Go heap object bytes, bytes of the four database files, indexed key count (including SQL metadata), startup recovery duration and the most recent retained election win on the node. CPU uses the change in process CPU time over wall time between samplings at least one second apart. One saturated core is 100%. A missing CPU baseline or unavailable measurement yields null.

`GET /metrics` preserves process-lifetime query counters and exposes local heap, stored keys, database file bytes, startup recovery seconds, sampled CPU percent and latency percentile upper bounds over the one-minute window. Unavailable gauges are omitted. Scrapes read local state and do not generate workload events.

### Per-member logs

`GET /logs?node=n2` returns up to 500 client request outcomes plus the retained Raft event and election rings, deduplicated by protocol sequence. Omitting the node selects the serving member. Unknown IDs return 400 and unreachable peers return 503. Events include a source, sequence, timestamp, level and type. API entries record supported operation names, HTTP status and elapsed time. Responses omit SQL text, keys and stored values. Histories reset on restart.
