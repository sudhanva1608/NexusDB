# Development checkpoint

## 2026-12-01 — Milestone 1: repository and in-memory engine

### Objective

Establish the initial Go monorepo, document its target architecture, and
implement a concurrency-safe in-memory key-value store.

### Completed

- Added the Go module and initial repository guidance.
- Documented current scope and target component boundaries with Mermaid
  architecture and request-path diagrams.
- Implemented `SET`, `GET`, `DELETE`, `EXISTS`, sorted prefix scans, key count,
  input validation, and byte-slice copy isolation.
- Added unit and concurrent access tests and a learning guide.

### Validation

- The repository began empty except for `.git`.
- Go was unavailable on PATH. A temporary Go 1.23.12 toolchain was downloaded
  inside the workspace for validation and removed afterward.
- `go fmt ./...` completed successfully.
- `go test ./...` passed (`internal/storage`).
- `go vet ./...` passed.
- `go test -race ./...` could not build because the available `cc1.exe` reports
  that 64-bit compilation is not supported. Race detection remains unverified.
- Docker CLI is installed, but the Docker Desktop Linux engine is not running.

### Decisions and limitations

- Use a Go map with `sync.RWMutex` for the first milestone; optimize only with
  measurements.
- Prefix scans return lexical order to make results deterministic.
- No Go toolchain was added to the repository or machine-wide PATH.
- Persistence, checksums, WAL recovery, SQL, network transport, Raft, API, and
  frontend are not implemented. No durability, distributed consistency, or
  production-readiness guarantees are made.

### Next step

Implement the lexer/parser/AST pipeline and a minimal query execution layer over
the key-value store.

## 2026-12-01 — Milestone 2: WAL and persistent storage

### Objective

Persist local mutations before applying them to the in-memory index and recover
state from a checksummed log after restart.

### Completed

- Added a bounded binary WAL frame with big-endian lengths, operation, sequence,
  key/value bytes, and IEEE CRC-32.
- Synced every append before applying it to the index; poison the log after
  append or sync I/O failures.
- Replay validates checksums, operations, lengths, and contiguous sequence
  numbers. Incomplete trailing frames are truncated; complete corruption is
  reported.
- Added `OpenPersistent`, which replays the log into the key-value store.
- Added WAL format documentation and a second learning guide.

### Validation

- `go fmt ./...` completed successfully.
- `go test ./...` passed for `internal/storage` and `internal/wal`.
- `go vet ./...` passed.
- `go test -race ./...` remains blocked by the available Windows C compiler,
  which cannot compile 64-bit code.

### Limitations

- No snapshots or log compaction; the WAL grows without bound.
- Hardware power-loss behavior has not been experimentally validated.
- This is single-process local persistence. Distributed consensus is not yet
  implemented.

### Next step

Implement the documented lexer/parser/AST pipeline and a minimal query
execution layer.

## 2026-12-01 — Milestone 3: SQL-like query pipeline

### Objective

Translate a documented subset of SQL-like statements into schema-validated
operations over the persistent key-value store.

### Completed

- Added a location-aware lexer with strings, escaped quotes, comments, numeric
  values, operators, and reserved words.
- Added AST nodes and a parser for CREATE/DROP/SHOW/DESCRIBE, INSERT, SELECT,
  UPDATE, DELETE, WHERE comparisons with AND/OR, ORDER BY, LIMIT, and COUNT(*).
- Added an explicit planner that records statement operation and access path.
- Added an executor that persists table metadata and rows in the existing
  storage engine, validates types and primary-key uniqueness, and serializes
  operations within one executor instance.
- Added parser, lexer, planner, query lifecycle, validation, and concurrency
  tests, plus a learning guide.

### Validation

- `go fmt ./...` completed successfully.
- `go test ./...` passed for AST, executor, lexer, parser, planner, storage, and
  WAL packages.
- `go vet ./...` passed.
- `go test -race ./...` was attempted but could not compile `runtime/cgo` because
  the available Windows `cc1.exe` does not support 64-bit mode.

### Limits and decisions

- Unsupported SQL syntax is rejected; this is not full SQL compatibility.
- SELECT/UPDATE/DELETE use table scans. A primary key defines the row storage
  key, but query planning does not yet use direct key lookup.
- Multi-row UPDATE, DELETE, and DROP are sequential and not atomic as a group.
  Earlier changes can remain if a later storage call fails.
- The executor mutex protects only one process and one executor instance. Raft
  and multi-process concurrency control are not implemented.
- The separate planner currently emits full-scan paths; it is not a cost-based
  optimizer.

### Next step

Implement the database node process, client protocol, REST API, and CLI so
queries can reach a running engine over a real network connection.

## 2026-12-01 — Milestone 4: node process, REST API, and CLI

### Objective

Expose the query engine to independent client processes over a bounded local
HTTP API and provide a usable command-line client.

### Completed

- Added the `nexusdb` node process with persistent storage, loopback-only
  defaults, signal handling, bounded HTTP timeouts, and graceful shutdown.
- Added REST endpoints for query execution, schema, health, local node status,
  bounded query history, events, and Prometheus-compatible query counters.
- Added request-size limits, strict request decoding, configurable CORS origins,
  and an explicit `--allow-remote` opt-in that does not imply authentication.
- Added the `nexus-cli` interactive and one-shot query modes, table output,
  status/table/history commands, and local command history.
- Added endpoint, oversized input, CORS, concurrency, CLI, and bind-address
  tests and REST/learning documentation.

### Validation

- `go fmt ./...` completed successfully.
- `go test ./...` passed for all command, API, query, storage, and WAL packages.
- `go vet ./...` passed.
- Started the node on `127.0.0.1:18080`, queried `/health`, created a table,
  inserted a row, and selected it through the separate CLI process. The node
  then stopped and the health endpoint refused the connection.
- `go test -race ./...` remains unavailable because the Windows C compiler
  fails while building `runtime/cgo` in 64-bit mode.

### Limits and decisions

- Query execution is serialized per executor instance even though HTTP accepts
  concurrent requests.
- The status endpoint reports a standalone node; Raft and peer status do not
  exist yet.
- Query history stores raw SQL text and has no authentication boundary. The
  server therefore binds loopback by default and is unsafe to expose remotely.
- Metrics cover query counts, errors, and cumulative duration only.

### Next step

Implement the custom Raft engine and node-to-node transport; then route writes
through majority commitment instead of applying them locally in the API.

## 2026-12-01 — Milestone 5: Raft elections and persistent state

### Objective

Implement custom Raft role transitions, randomized leader election, TCP vote
and heartbeat RPCs, and durable term/vote state.

### Completed

- Added follower, candidate, and leader roles with randomized election timeouts
  and periodic heartbeats.
- Added `RequestVote` and empty `AppendEntries` heartbeat RPCs over independent
  TCP listeners using Go's standard `net/rpc`.
- Added majority election, higher-term stepdown, static peer membership checks,
  and explicit timeout handling for RPC calls.
- Persisted current term and vote in each node's `raft.state` via synced
  temporary files and atomic replacement; corrupt state prevents startup.
- Connected live role, term, vote, leader, and peer count to `GET /status` and
  exposed CLI flags for Raft address and peers.
- Added deterministic vote/state tests and network election/failover tests for
  three independent Raft nodes.

### Validation

- `go fmt ./...` completed successfully.
- `go test ./...` passed for all packages, including three-node election and
  leader failover tests.
- `go test -count=5 ./internal/raft` passed to check election-test stability.
- `go vet ./...` passed.
- Built and launched three separate `nexusdb` processes; all reported one
  shared leader and term. The leader's term remained stable across heartbeats.
  After stopping it, the remaining nodes elected a replacement in a higher
  term. All smoke processes were stopped and temporary data was removed.
- Race instrumentation remains unavailable because the Windows C compiler
  cannot build `runtime/cgo` in 64-bit mode.

### Limits and decisions

- AppendEntries carries no log entries yet; Raft is used for election and
  heartbeat state only.
- Database writes are still applied locally and are not protected by a quorum.
- Membership is static and must be configured identically on every node.
- The custom TCP RPC protocol has no authentication or TLS; remote binding is
  opt-in and unsafe on untrusted networks.
- Power-loss durability of the state-file rename has not been tested on
  hardware; process-restart recovery is covered.

### Next step

Add the replicated Raft log, majority commitment, follower catch-up, and route
database mutations through the elected leader.
