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

## 2026-12-01 — Studio preview design foundation

### Objective

Create an initial browser-based NexusDB Studio for the endpoints that exist in
the current node API, while keeping displayed state tied to real API responses.

### Completed

- Added a Vite + React + TypeScript frontend with a compact database-tool layout,
  dark and light themes, and responsive screen navigation.
- Added live Overview, SQL Query Workspace, read-only Data Explorer, local
  Raft state, API-backed query metrics, recent events, and connection settings.
- Wired status, schema, history, events, and Prometheus counters to the current
  REST API. Query execution uses `POST /query`; results can be viewed as a table
  or JSON and exported as CSV.
- Added frontend startup and scope documentation, including the explicit CORS
  origin required by the local Vite server.
- Updated README status to identify Studio as an early preview rather than a
  complete cluster management product.

### Validation

- `npm install` completed; npm audit reported 0 vulnerabilities.
- `npm run build` passed with TypeScript checking and Vite 8.4.0 production
  bundling (1577 modules transformed).
- The available Node.js runtime is v24.14.0; Vite's installed package declares
  support for Node.js `^20.19.0 || >=22.12.0`.
- Go backend tests were not rerun for this frontend-only checkpoint.

### Limits and decisions

- This is an early preview. The screens only report data exposed by one local
  node; peer count and election role do not establish replication or cluster
  health. Replicated logs and quorum writes remain unimplemented.
- CPU, memory, disk, latency distributions, and cluster-wide metrics are not
  available from the current API and are intentionally not fabricated.
- The API has no authentication. Keep the node and Studio preview on loopback.
- Opened the Vite app in the browser and visually inspected its disconnected
  state; the Node API was not running, so connected-state workflows were not
  manually exercised.

### Next step

Continue the staged database roadmap by implementing replicated log entries,
quorum commitment, and follower catch-up; then expand Studio against those
verified API capabilities.

## 2026-12-01 — Milestone 6: replicated log and quorum writes

### Objective

Replicate individual persistent key mutations through the repository's custom
Raft engine, apply them only after majority commitment, and recover committed
state after process restarts.

### Completed

- Added a durable per-node command log with conflict suffix repair and synced
  atomic replacement. Added commit and applied indexes to persistent Raft state.
- Added log-aware RequestVote checks, AppendEntries prefix matching, follower
  catch-up, current-term majority commitment, and ordered state-machine apply.
- Added `storage.ReplicatedStore` and routed the query executor's Set/Delete
  operations through the leader proposer in the node command.
- Added local `/status` fields for commit, applied, and last log indexes, and
  HTTP 409/503 responses for non-leader and no-quorum write errors.
- Updated the Studio consensus view, architecture and REST docs, and added the
  milestone learning guide.

### Validation

- `go fmt ./...` completed successfully.
- `go test ./...` passed, including concurrent replicated DDL, SQL
  INSERT/UPDATE/DELETE, no-quorum non-application, follower restart/catch-up,
  and committed-data recovery on all three node WALs.
- `go test -count=5 ./internal/raft` passed.
- `go vet ./...` passed.
- `go test -race ./...` could not build `runtime/cgo`: `cc1.exe: sorry,
  unimplemented: 64-bit mode not compiled in`.
- Frontend production build was re-run after updating the consensus screen.

### Limits and decisions

- A log entry is one key Set or Delete. Multi-key SQL statements remain
  sequential and can partially commit; they are not transactions.
- Writes sent to a follower fail instead of being forwarded. Reads use local
  state and can be stale; linearizable reads are not implemented.
- After a lost-quorum error, an uncommitted entry can remain in the leader's
  log and may be committed later, so the outcome can be uncertain.
- `raft.log` is an uncompacted JSON array rewritten atomically on append or
  conflict repair. Snapshots, log compaction, and disk growth controls remain
  outstanding.
- Static membership is required. Raft RPC has no authentication or TLS.

### Next step

Implement a majority-confirmed read barrier, then design snapshots and log
compaction before scaling the replicated log beyond small learning clusters.

## 2026-12-01 — Milestone 7: linearizable leader reads

### Objective

Prevent stale reads from followers and from an isolated former leader by
requiring a majority-confirmed current-term barrier before the executor reads
local state for a SQL statement.

### Completed

- Added a `noop` Raft command that advances the log without changing database
  state. The leader commits it through a majority and applies the log prefix.
- Added `Node.ReadBarrier` and exposed it through the replicated storage
  adapter. The SQL executor invokes it once before each SQL statement,
  including write validation that inspects local state.
- SQL requests on followers fail with HTTP 409; barriers without quorum fail
  with HTTP 503. The Studio Raft panel reports the current commit/apply
  indexes.
- Updated Raft, architecture, REST, and learning documentation.

### Validation

- `go fmt ./...` completed successfully.
- `go test ./...` passed, including barrier count/error propagation,
  leader-only reads, read-barrier quorum loss and recovery, and `/schema`
  HTTP 409/503 mapping.
- `go vet ./...` passed.
- `go test -count=5 ./internal/raft` passed after increasing the integration
  test's election timing margins to avoid scheduler-induced election churn.
- `npm run build` passed; `npm audit` reported 0 vulnerabilities.
- `go test -race ./...` remains unavailable because the Windows C compiler
  cannot build `runtime/cgo` in 64-bit mode.

### Limits and decisions

- This conservative barrier appends one no-op per SQL statement; workloads
  incur replicated log and disk overhead before every query or mutation.
- Reads on followers are unavailable even if their local commit index is
  current. There is no lease or follower ReadIndex optimization.
- Multi-key SQL mutations remain non-transactional. Snapshots and log
  compaction are still required to control storage growth.

### Next step

Design and implement checksummed Raft log framing and snapshot/compaction with
restart recovery, install-snapshot catch-up, and bounded disk use.

## 2026-12-01 — Original roadmap milestone 7, snapshots and recovery

The previous checkpoint called consistent reads milestone 7. In the original
brief those reads finish milestone 6. Subsequent checkpoints use the brief's numbering.

Added CRC-framed Raft records with legacy JSON recovery, checksummed snapshots,
Raft and state-machine WAL compaction, interrupted installation recovery, and
snapshot transfer to peers missing the retained prefix. The default interval
is 128 applied entries. Snapshot capture blocks application and currently
requires memory proportional to live data. Uncommitted entries can grow while
quorum is unavailable. The crash model covers process restarts.

`go test -count=3 ./internal/raft` passed, including late follower installation,
restart, damage to every byte of a framed log, and legacy migration. The native
Windows race build still fails in runtime/cgo because cc1 lacks 64-bit support.
The next milestone is Compose deployment and cluster monitoring APIs.

## 2026-12-02 — Milestone 8 deployment and initial milestone 9 validation

Built three-node and five-node Compose deployments with separate volumes,
loopback HTTP ports and an internal Raft network. Added a Studio gateway,
per-member RPC status, bounded SSE monitoring and interactive topology.
Bundled Monaco with Studio so opening the editor works without Internet access.
Full membership samples represent one observer's reachability. SQL history
and cumulative query metrics still describe the serving node.

- `docker compose up -d --build` and `docker compose -f deployments/compose.five.yml up -d --build` passed. Both gateways reported every configured member reachable, one leader, and majority sizes of two and three respectively.
- `docker compose exec -T n1 /bin/nexus-cli -url http://studio:5174/api -query "SHOW TABLES"` returned the table listing.
- `npm run build` passed. In `frontend`, `npm run test:e2e` with `PLAYWRIGHT_CHANNEL=msedge` passed once against each Studio origin, including selected-node details, SQL results and error handling.
- `.tools/go/bin/go.exe test ./...` passed on Windows. `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .` executed `go test -race ./...` on Linux and passed.

Studio still needs native key/value browsing, editable table records, richer
editor controls, Raft history, performance measurements and both laboratories.
Subsequent milestones cover failure experiments, benchmarks, release testing
and demo materials.

## 2026-12-02 — Milestone 9, native key-value explorer

Studio now browses native keys by prefix and cursor, loads individual values,
commits replacements, and asks for confirmation before deletion. The CLI and
`POST /kv` support SET, GET, EXISTS, DELETE and KEYS. Native text values share
the replicated WAL and snapshots with SQL in their own namespace. History
records the operation and key. SQL and native commands now bind the read
barrier, subsequent proposals and successful results to one leadership term.

- `.tools/go/bin/go.exe test -count=1 ./...` and `.tools/go/bin/go.exe vet ./...` passed on Windows. Coverage includes native reads and writes with no quorum, expired-term proposals, concurrent requests, SQL namespace isolation, reopening the WAL and foreign-origin browser writes.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .` passed, including `go test -race ./...` on Linux.
- `npm run test:e2e` passed both browser tests on the three-node origin and on the five-node origin with `STUDIO_URL=http://127.0.0.1:5175`. The tests exposed a textarea label that changed after typing and a topology test selector that matched several nodes when n5 was leader. Both were corrected.
- Piped all five native CLI commands into `docker compose exec -T n1 /bin/nexus-cli -url http://studio:5174/api`. GET returned the written text, the prefix scan returned its key, and EXISTS changed from true to false after deletion.

Each cursor page requires a fresh majority barrier and sorts all matching keys
in memory. Studio's relational table preview still needs record editing and
pagination. The fault lab, benchmarks, expanded telemetry and release materials
remain outstanding.

## 2026-12-02 — Milestone 9, relational record editing and pagination

Replaced the first-100-rows preview with a cursor-paged table explorer.
Studio shows column types and primary keys, searches across the table and
creates, edits and deletes records through the replicated executor. A content
version prevents overwriting an intervening edit with different stored bytes.
The form preserves SQL NULL, empty text and 64-bit integer values.

- `.tools/go/bin/go.exe test -count=1 ./...` and `.tools/go/bin/go.exe vet ./...` passed. Tests exercise concurrent conflicting updates, durable reopen, typing and primary-key validation, loss of quorum and continuation after the cursor row is deleted.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .` ran `go test -race ./...` on Linux and passed.
- `docker compose up -d --build` and `docker compose -f deployments/compose.five.yml up -d --build` passed. In `frontend`, `npm run test:e2e` passed all three tests against each deployment using the Studio origins on ports 5174 and 5175. The relational test uses a unique temporary table and drops it after verifying pagination, search, insert, SQL/editor conflict, update and confirmed deletion.

Cursor pages reflect independent majority reads. Sorting storage keys and
scanning to find search matches can cost time proportional to table size.
Milestone 9 continues with the SQL editor controls and the observability views.

## 2026-12-02 — Milestone 9, SQL workspace

Studio now formats the NexusDB SQL dialect, completes supported keywords
and schema names, and opens a historical query in a new tab. Each tab owns
its pending execution and result. Expanding a table leaves the draft intact.
The separator supports pointer and keyboard input. The editor follows the
theme and saves font, wrapping and line-number preferences. Successful SQL
responses report the serving leader's committed and applied prefix in the
statement's term. History remains bounded to the serving node.

- `.tools/go/bin/go.exe test -count=1 ./...` and `.tools/go/bin/go.exe vet ./...` passed on Windows.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .` ran and passed `go test -race ./...` on Linux.
- `npm run build` passed. After rebuilding both Compose deployments, `npm run test:e2e` passed all seven tests on port 5174 and with `STUDIO_URL=http://127.0.0.1:5175`. Coverage includes autocomplete against a real temporary table, formatting quoted text, executing a selection, a delayed response after switching tabs, persisted settings and resizing via mouse and keyboard.

Outstanding milestone 9 work includes cluster-wide overview and performance
measurements, Raft event and retained-log inspection, and the laboratory interfaces.

## 2026-12-02 — Milestone 9, Raft consensus inspector

Studio can inspect a configured node's election history, votes, sampled
heartbeats, append acknowledgements, commit progress and log repairs. The
selected member supplies one coherent status and log sample. Election
transitions have a separate 32-event buffer. The protocol ring holds 256
events and inspection returns metadata for up to 64 retained entries.
Event histories reset on process restart.

An initial Windows integration run observed a no-quorum response during
concurrent replicated SQL. Inspection found that a successful snapshot
installation could finish a proposal's replication round before sending the
remaining suffix. A deterministic TCP regression now exercises that exact
case without a background leader heartbeat. Replication continues through
the suffix, permits one timeout retry of the same entry, and skips redundant
heartbeat workers while a peer RPC is in progress. The initial timeout's
exact cause was not established.

- `.tools/go/bin/go.exe test -count=3 ./internal/raft`, `.tools/go/bin/go.exe test -count=1 ./...` and `.tools/go/bin/go.exe vet ./...` passed on Windows.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .` ran `go test -race ./...` and passed on Linux.
- `docker compose up -d --build` and `docker compose -f deployments/compose.five.yml up -d --build` passed. In `frontend`, `npm run test:e2e` passed all eight tests on each Studio origin, including selecting a follower, filtering protocol events and inspecting its retained log.

The next monitoring work is the cluster overview and performance dashboard.
Fault and benchmark laboratories, experimental evaluation and release
validation also remain open.

## 2026-12-03 — Milestone 9, cluster overview and performance

Studio now probes configured members and displays live workload, observed leadership, database file sizes, heap and process CPU samples. A fixed-size in-memory ring measures completed SQL, native and table explorer operations. Histogram estimates, a member selector, time ranges and CSV export use real node samples. The overview reports storage on the observed leader to avoid counting replicas multiple times. See [the telemetry learning guide](docs/learning/telemetry.md) for units and sampling limits.

The initial four-worker browser suite failed five tests during a concurrent build and three on its first isolated rerun. The UI observed unreachable members and the gateway returned a leadership rejection. The node executable previously used a 100 ms peer deadline and a 250–450 ms election timer. It now exposes configurable heartbeat (150 ms), peer RPC (600 ms) and election bounds (1.5–3 s) to tolerate scheduling delays on local Docker Desktop. Longer timeouts increase detection time. This validation does not establish availability under arbitrary load.

- `.tools/go/bin/go.exe test -count=1 ./...` and `.tools/go/bin/go.exe vet ./...` passed on Windows.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .` passed the Linux race suite.
- In frontend, `npm run build` passed. The chart library loads on demand.
- `docker compose up -d --build` and `docker compose -f deployments/compose.five.yml up -d --build` succeeded. With PLAYWRIGHT_CHANNEL=msedge, `npm run test:e2e` passed all nine tests on port 5174 (13.1 s) and with STUDIO_URL=http://127.0.0.1:5175 (14.2 s).

Next work includes per-member log filtering, the topology graph, fault and benchmark laboratories, experimental comparison and release validation.

## 2026-12-03 — Milestone 9, topology graph and member logs

React Flow now draws leader-to-follower links from matching-term observations on the live topology stream. The member log combines a bounded 500-request metadata ring with the existing protocol and election rings. The viewer filters by member, severity, local timestamps and text, expands structured details and exports the filtered selection as newline-delimited JSON. The supervisor can optionally signal node shutdown by closing stdin in preparation for isolated process experiments.

- `.tools/go/bin/go.exe test -count=1 ./...` and `.tools/go/bin/go.exe vet ./...` passed. The ring test writes concurrently and inspects a real RPC peer before and after shutdown.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .` passed the Linux race suite for the logs and graph checkpoint.
- `npm run build` succeeded. Both Compose builds succeeded. With PLAYWRIGHT_CHANNEL=msedge, `npm run test:e2e` passed 10 tests on port 5174 and 10 with STUDIO_URL=http://127.0.0.1:5175. The browser exercised graph edges, node selection, time and severity filters and file contents. An initial five-node run experienced a majority timeout and intermittent sample failures. An isolated rerun passed with the same five workers. Availability under desktop scheduling or I/O contention remains a limitation.

## 2026-12-03 — Milestones 9–10, isolated laboratory validation

Resumed from clean commit `031e0bb`; no running prior lab process or preserved
lab test result was available. The existing controller and laboratory pages
were therefore validated again. Added a dedicated Playwright configuration
which refuses to reuse existing services, exercises all node/network controls,
cancels confirmation without changing state, runs both leader scenarios and
checks the downloaded benchmark JSON. Fixed the scenario select's accessible
label after that test exposed its inclusion of the option text. Added actual
TCP delay/drop/restore checks, controller request and busy-action boundary
tests, failure-time process diagnostics, and controller/learning documentation.

Validation (commands were invoked through the required `rtk proxy` wrapper):

- `.tools/go/bin/go.exe test -v -count=1 -timeout=150s ./internal/lab ./cmd/nexus-controller`
  passed: the real-process integration test took 11.19 s. The first attempt
  could not access the Go build cache; the approved retry executed the tests.
- In `frontend`, `npm.cmd run build` passed. Vite reported two dependency
  module-directive warnings, with no build failure.
- In `frontend`, `PLAYWRIGHT_CHANNEL=msedge npm.cmd run test:lab` (Windows:
  `cmd /c "set PLAYWRIGHT_CHANNEL=msedge&& npm.cmd run test:lab"`) passed,
  1 test, 23.8 s total. An initial harness launch needed Windows absolute
  executable paths. The first running test timed out on the scenario label;
  after fixing that label and rebuilding, all controls passed. The timed-out
  sandboxed runner was interrupted, and absence of its node/controller/gateway
  processes was checked before rerunning with browser/process permissions.
- `.tools/go/bin/go.exe test -count=1 ./internal/lab ./cmd/nexus-controller`
  passed after adding the TCP and controller boundary cases (9.316 s / 0.454 s).
- `.tools/go/bin/go.exe test -count=1 ./...` passed on its isolated rerun;
  lab 11.288 s, Raft 5.792 s. The earlier run overlapped Docker's race build
  and browser validation and failed at lab seed with HTTP 503/no quorum.
- `.tools/go/bin/go.exe vet ./...` passed, including the new experiment runner.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .`
  passed on the isolated rerun, executing `go test -race ./...`: lab 17.623 s,
  Raft 7.981 s. Its earlier concurrent run failed with lab request errors and
  Raft election/catch-up timeouts, with no data-race report. These failures
  remain recorded; neither assertions nor quorum requirements were weakened.

Docker Desktop was initially stopped and was started for Linux validation.
No existing containers were running after startup. Run resource-sensitive
validation and experiments sequentially on this desktop. The exact cause of
the concurrent failures is not established; they are consistent with the
previously documented scheduling/I/O availability limitation.

Next: run the reproducible experiment matrix and plot actual results; finish
the milestone 11 correctness/security review, primary-key lookup optimization,
fuzz/history tests and CI; then validate release instructions, screenshots and
deliverables. Milestones 10–12 are not yet complete. A bounded experiment runner
and plotting source have been added (`cmd/nexus-experiment`, `experiments`).
The runner built successfully and passed `go vet`; it preserves each trial
before writing a final manifest/CSV and records the binary hash and build
revision. Execution and plot validation are pending; no experiment numbers
are claimed yet.

## 2026-12-04 — Experiment matrix, checkpoints and measured results

Executed the 84-trial matrix against the node built from clean revision
`42d56df92e8f36a0fb88216d745fe8d8e7488697`: three repetitions of 28
configurations, one/three/five local processes, snapshot intervals 0/128,
200 requested operations, 64-byte values and a 30-second submission deadline.
The [report, raw manifest, CSV, host details and PNG/SVG plots](experiments/results/2026-12-04-windows/measurements.md)
are preserved in the repository. The node binary hash is recorded in the
manifest. This was a native Windows run on one Ryzen 5 5600H host and SSD,
with database files under OneDrive Documents. Docker was stopped and no
builds or browser tests overlapped the measured run.

All 84 trials were attempted; 65 produced reports and 19 failed during seed
setup. The runner exited 1 with `completed_with_errors`, as intended. Reported
workloads submitted 12,933 requests with 722 failures: 656 in workloads
without injected faults and 66 in recovery workloads. Two reports submitted
163 and 170 operations before the submission deadline. All six reported
recovery trials verified the committed marker and served workload requests
on a replacement leader. No five-node recovery report with snapshots enabled
was produced: all three attempts failed during setup. Missing reports are
not zero-throughput samples. Charts now include request-failure rates, run
status and reported/expected counts; latency excludes failed requests and
empty latency distributions are omitted.

An app-server restart interrupted this session's first run after 19 saved
reports. It exposed the runner's lack of an early manifest. Added a synced
temporary-file manifest checkpoint before starting processes, before each
trial and after every outcome. It preserves provenance, planned count,
active trial and completion status. An abrupt interruption leaves `running`
with no finish time, explicitly incomplete. Tests cover reopening the saved
metadata, progress replacement, replacement errors and temporary-file cleanup.
The interrupted files remain under `results/experiment-3768731875`; they were
not pooled with the final run (`results/experiment-1887837848`). A pre-existing
matrix from revision `c63dec3` was also kept separate. The full matrix used a
hidden background runner outside the sandbox after the interruption.

Validation (all shell commands were invoked through `rtk proxy`):

- `.tools/go/bin/go.exe build -o bin/ ./cmd/nexusdb ./cmd/nexus-experiment`
  passed after retrying with Go-cache access. After adding checkpoints,
  `.tools/go/bin/go.exe build -o bin/nexus-experiment.exe ./cmd/nexus-experiment`
  passed; the node executable was unchanged for the measured matrix.
- `.tools/go/bin/gofmt.exe -w cmd/nexus-experiment/main.go cmd/nexus-experiment/main_test.go`
  completed; `.tools/go/bin/go.exe test -count=1 ./cmd/nexus-experiment`
  passed (0.387 s).
- `.tools/go/bin/go.exe test -count=1 ./...` passed; lab 17.694 s,
  Raft 7.550 s. `.tools/go/bin/go.exe vet ./...` passed.
- `bin/nexus-experiment.exe -node ./bin/nexusdb.exe -output results -repeats 3 -operations 200 -seconds 30`
  completed all attempts, exiting 1 for the 19 recorded setup failures.
  The measured run lasted from 04:45:57 to 05:00:06 UTC. No experiment or
  database node processes remained afterward.
- `.tools/go/bin/go.exe test -race ./...` failed to build `runtime/cgo`:
  `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in`.
- After the matrix, started Docker Desktop and ran
  `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .`.
  It passed `go test -race ./...` on Linux, including the new checkpoint tests;
  lab 36.841 s, Raft 8.551 s. No data race was reported.
- `docker build -f experiments/Dockerfile.plots -t nexusdb-local:plots .`
  and `docker run --rm -v "${PWD}:/workspace" nexusdb-local:plots experiments/results/2026-12-04-windows/manifest.json`
  passed with matplotlib 3.9.4. PNG layout was inspected. A separate manifest
  check verified unique trial labels, all 84 outcomes, request accounting,
  throughput arithmetic, recovery markers and replacement-leader successes.

The previous commit already implemented primary-key lookup, parser limits
and bounded inbound Raft connections. The full tests above exercised those
existing changes; README and architecture wording now reflect INT/TEXT/BOOLEAN
primary-key equality lookup, including AND predicates, while FLOAT and other
predicates retain scans. This checkpoint does not claim the remaining security
review, history testing, fuzz campaigns or CI work is complete.

Open issues and next work:

- Four setup failures and several request failures reported denied Windows
  replacement of `raft.state` or `raft.log`. The issue occurred both inside
  and outside the sandbox. The filesystem is under OneDrive, but sync activity,
  antivirus or another cause has not been established. Investigate durable
  replacement failure behavior before claiming reliability.
- Fifteen setup failures reported no majority commitment (14 with five nodes,
  one with three). Five-node request failure rates and elapsed times varied
  substantially across repetitions. The current data does not establish the
  cause; capture peer RPC errors and add a focused five-node reproduction.
- The benchmark is a bounded shared-host microbenchmark, with a fixed order,
  small working set and some missing reports. It does not isolate snapshot
  overhead or establish independent-machine capacity or power-loss guarantees.
- Continue milestone 11 correctness/security review, fuzz/history tests and CI,
  then release instructions and demo deliverables. Milestones 10–12 remain
  incomplete; the experiment report is evidence of open failures, not a
  successful release qualification.

## 2026-12-04 — Milestone 11, storage-failure participation guard

Continued the correctness review from the experiment checkpoint, preserving
the recorded results and earlier working-tree changes. Found that failed
term/state persistence could leave a node participating with volatile state.
For example, after a failed higher-term state replacement, a subsequent
same-term heartbeat could succeed without making that term durable. Apply
and applied-checkpoint failures also lacked a consistent restart boundary.

Added a shared first-failure latch for live-node state/log saves, state-machine
application, snapshot capture and publication/restore. The affected node steps
down, clears its leader identity, stops campaigning and rejects proposals,
barriers, votes and AppendEntries until reopened. Late replication replies
cannot advance a faulted node's state. Status retains the first error and the
bounded protocol log records one error-level `storage.failed` event. Returned
storage faults map to HTTP 503; the existing statement leadership check can
return HTTP 409 on subsequent requests after stepdown. README, Raft and REST
documentation describe this behavior and uncertain write outcomes.

Tests cover failed election/vote/term publication, leader/follower log and
commit saves, apply failures after a durable side effect, failed applied
checkpoints, snapshot stages, concurrent requests after the filesystem
obstruction is removed, and reopening/replay. A Windows-specific test opens
`raft.state` without delete sharing, verifies the real replacement denial,
and verifies that a later heartbeat cannot acknowledge the volatile term.
This is a controlled failure reproduction; it does not identify the process
or filesystem condition responsible for the matrix's denied replacements.

Validation (commands invoked through `rtk proxy`, sequentially for test suites):

- `.tools/go/bin/go.exe test -count=1 ./internal/raft ./internal/api` passed
  (Raft 6.357 s, API 0.994 s). The initial sandbox attempt could not access the
  Go build cache; validation used approved cache access. The first compiling
  attempt exposed a Windows syscall constant absent from this Go version;
  the test now declares its numeric error code locally.
- `.tools/go/bin/go.exe test -count=1 ./...` passed (lab 17.514 s,
  Raft 6.724 s), including the Windows handle-denial test.
- `.tools/go/bin/go.exe vet ./...` passed.
- `.tools/go/bin/go.exe test -race ./...` failed to build `runtime/cgo`:
  `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in`.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .`
  ran `go test -race ./...` successfully on Linux (lab 25.581 s, Raft 9.328 s).
  No data race was reported. The Windows-only handle test is excluded on Linux;
  the portable failure/concurrency/recovery tests ran with race instrumentation.
- `gofmt` verification of the touched Go files and `git diff --check` passed.

This change makes detected storage failures stop participation; it does not
improve Windows replacement availability or qualify the release. The node
requires a process restart after addressing the underlying error, and a failed
write may already be committed or applied. Power-loss behavior remains
unvalidated. Next: retain peer RPC failure details and reproduce the five-node
quorum failures, then continue the remaining security review, history/fuzz
testing, CI and release validation. Milestones 10–12 remain incomplete.

## 2026-12-05 — Five-node failure reproduction and retained diagnostics

Continued from clean revision `3aa71e1`. That revision already contained bounded
peer RPC failure records, a five-node release workload, register-history and
framed-log fuzz tests, security-review documentation and CI configuration.
Their presence does not establish a passing hosted CI run or release readiness.

Repeated the existing five-node workload three times, sequentially. The first
two repetitions passed both snapshot settings (0 and 128). In the third,
snapshot-disabled execution submitted all 200 requests but recorded 15 failures;
snapshot-enabled execution failed during seed setup. The command exited 1.
The failed leader retained `AppendEntries` dial errors for every peer:
`connectex: Only one usage of each socket address (protocol/network address/port)
is normally permitted.` Each of its four peer records counted 17 failures.
The subsequent seed failure also retained socket-allocation errors, including
failed RequestVote calls. A post-run `netstat -an -p tcp` returned 15,861 output
lines, predominantly loopback TIME_WAIT entries; a later TIME_WAIT count was
3,515. No competing test suite, build or benchmark ran during this reproduction.

This is direct evidence of transport allocation failures during a reproduced
quorum failure. `rpcCall` opens a new TCP connection for every request and the
laboratory proxy opens another forwarding connection. The evidence supports
investigating connection churn and ephemeral-port pressure. It does not prove
the cause of every failure in the original matrix or explain Windows durable
file replacement denials. The first successful repetition also retained three
AppendEntries timeouts, demonstrating that retained errors alone are not a
current health verdict.

Added `-nodes 1|3|5` filtering to the experiment runner (0/default preserves the
full matrix), with correct expected-trial counts. Each attempted trial now
preserves a separate diagnostics JSON file before recording the outcome. The
sample is collected before cluster shutdown, with its own five-second context
even after workload cancellation. Samples retain bounded member status, protocol
history and peer error details; unavailable samples retain their errors. File
write failure stops the runner with an incomplete manifest. Abrupt termination
can still prevent capture. Diagnostics are outside the workload timing window
and are not a simultaneous cluster snapshot.

Tests exercise real-process successful and canceled trials, evidence reopening,
overwrite rejection, supported cluster filters and expected counts. The runner
does not retry failed workload requests or change consensus/quorum requirements.

Validation (all commands through `rtk proxy`):

- `.tools/go/bin/go.exe test -v -count=3 -timeout=600s ./internal/lab -run '^TestFiveNodeReleaseWorkload$'`
  failed as described above (95.685 s). Its initial sandbox attempt was denied
  access to the Go cache; the approved run produced the reproduction evidence.
- `.tools/go/bin/go.exe test -v -count=1 -timeout=120s ./cmd/nexus-experiment`
  passed (4.743 s).
- `.tools/go/bin/go.exe test -count=1 -p 1 -timeout=420s ./...` passed,
  including lab (50.568 s), Raft (10.348 s) and runner (4.284 s).
- `.tools/go/bin/go.exe vet ./...` passed.
- `.tools/go/bin/go.exe build -o bin/ ./cmd/nexusdb ./cmd/nexus-experiment`
  passed.
- `bin/nexus-experiment.exe -node ./bin/nexusdb.exe -output results -nodes 5 -repeats 1 -operations 200 -seconds 30`
  attempted all 10 trials and exited 1 with five setup/readiness failures.
  All five snapshot-disabled trials produced reports (1,000 total requests;
  four failures in the leader-crash workload, whose marker was verified).
  The subsequent snapshot-enabled trials produced four seed quorum errors
  and one readiness deadline error. All 10 diagnostic files contain five
  member records. The first failed seed sample retains socket-allocation
  errors to all four leader peers. A contemporaneous TIME_WAIT count was
  15,959. Fixed trial order means this is not evidence that snapshots caused
  the failures. The run lasted 03:42:01–03:44:03 UTC and used a binary built
  from the modified working tree, with its hash recorded in the manifest.
  [Diagnostic excerpts and provenance](experiments/results/2026-12-05-five-node/diagnostics-summary.json)
  and [the full first failed seed sample](experiments/results/2026-12-05-five-node/r1-n5-s128-read-heavy-diagnostics.json)
  are preserved. Full originals remain under `results/experiment-3552445687`.
  No experiment/node processes remained after completion. Docker Desktop
  was started before this run for subsequent Linux validation; this run is
  diagnostic evidence, not a controlled performance comparison.
- `.tools/go/bin/go.exe test -race -p 1 -timeout=420s ./...` failed to build
  `runtime/cgo`: `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in`.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .`
  passed, executing `go test -race -p 1 -timeout=420s ./...` on Linux;
  runner 14.647 s, lab 63.504 s, Raft 11.985 s. No data race was reported.
  This suite ran after the native experiment, without overlapping workloads.
- `.tools/go/bin/gofmt.exe -l cmd/nexus-experiment/main.go cmd/nexus-experiment/main_test.go`
  produced no output; `git diff --check` passed.

Next: investigate bounded connection reuse with deadline, shutdown, reconnect
and fault-injection semantics preserved; repeat the five-node workload and the
matrix after any transport change. File replacement availability and broader
release qualification remain open. No consensus transport change is claimed in
this checkpoint, and milestones 10–12 remain incomplete.

## 2026-12-05 — Bounded consensus connection reuse

Preserved the preceding experiment changes and evidence. Implemented one
serialized reusable outgoing consensus connection per peer address. Its timeout
includes queueing and dialing; shutdown cancels dials and closes active calls.
Transport errors discard the client without automatic replay; the next call
reconnects. Monitoring calls remain separate short-lived connections. Inbound
Gob RPC now renews its read deadline at each request boundary and uses separate
response-write deadlines, retaining connection count and idle bounds.

Updated laboratory links so delay applies to client-to-server stream chunks on
existing connections, and partition/shutdown closes both stream endpoints.
Documented this stream-level model and the possible first-call error after a
remote idle timeout. Tests cover concurrent connection reuse, request/queue
timeouts, no transport retry, server errors, idle reconnection, shutdown and
delay/partition/restore on established links. Existing suites cover replicated
mutations, persistence/recovery and failure behavior.

Validation (all commands invoked through `rtk proxy`):

- `.tools/go/bin/go.exe test -count=1 -p 1 ./internal/raft ./internal/lab`
  passed (11.485 s / 53.788 s). The initial sandbox attempt could not access
  the Go cache; the approved retry completed.
- `.tools/go/bin/go.exe test -count=1 -p 1 -timeout=420s ./...` passed,
  including the added established-link test (lab 50.583 s, Raft 11.209 s).
- `.tools/go/bin/go.exe vet ./...` passed.
- `.tools/go/bin/go.exe test -v -count=3 -timeout=600s ./internal/lab -run '^TestFiveNodeReleaseWorkload$'`
  passed (97.700 s): six workloads across snapshot settings 0/128, 1,200
  requests without failure and six verified leader-crash recovery checks.
  All six post-workload samples had empty peer failure lists.
- `.tools/go/bin/go.exe build -o bin/ ./cmd/nexusdb ./cmd/nexus-experiment`
  passed.
- `bin/nexus-experiment.exe -node ./bin/nexusdb.exe -output results -nodes 5 -repeats 1 -operations 200 -seconds 30`
  exited 0: all ten reports, no setup failures, 2,000 requests and eight
  failures confined to the two injected leader crashes. Both committed markers
  and replacement-leader service were verified. Four retained peer timeout
  records occurred in one ordinary workload; no retained socket-allocation
  errors occurred. See the [report and retained evidence](experiments/results/2026-12-05-connection-reuse/measurements.md).
  The matrix ran before Docker startup, without overlapping builds/tests.
- `.tools/go/bin/go.exe test -race -p 1 -timeout=420s ./...` failed to build
  `runtime/cgo`: `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in`.

- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .`
  executed `go test -race -p 1 -timeout=420s ./...` successfully on Linux
  (runner 15.720 s, lab 68.370 s, Raft 13.447 s). No data race was reported.
  Docker Desktop was started after the native matrix; race validation did not
  overlap measured workloads.
- `.tools/go/bin/gofmt.exe -l internal/raft/node.go internal/raft/transport.go internal/raft/transport_test.go internal/lab/link.go internal/lab/link_test.go`
  produced no output; `git diff --check` passed. Preserved manifest/CSV copies
  matched their originals, with ten reports and ten five-member diagnostics.
  No native experiment or database processes remained after validation.

Next: repeat the full 84-trial matrix, investigate Windows file
replacement availability and finish release qualification. This focused run
does not establish production readiness; milestones 10–12 remain incomplete.

## 2026-12-06 — Full matrix rerun after connection reuse

Continued from clean revision `fbf65da`. Rebuilt the node and experiment runner
and repeated all 84 trials using unchanged engine and workload code. The full
run exited 1 with 73 reports and 11 setup/readiness failures. Of 14,063 submitted
requests, 137 failed: 93 in ordinary workloads and 44 in injected leader crashes.
All 11 reported crash trials verified their committed marker and successful
requests on a different leader; the remaining crash trial failed during setup.
Reported workloads left 537 planned requests unsubmitted. Missing reports and
unsubmitted requests are not counted as successful or failed workload requests.

Preserved the manifest, CSV, host inventory, PNG/SVG figures, all 84 bounded
diagnostic summaries and full samples for setup failures and observed storage
faults in [the report directory](experiments/results/2026-12-06-full-rerun/measurements.md).
Original evidence is under `results/experiment-2907669693`. The run lasted
07:32:45–07:51:56 UTC. No builds or tests overlapped it; Docker Desktop was
started afterward. Background host activity was not controlled.

An initial sandboxed attempt (`results/experiment-425483771`) was interrupted
after file replacement denials, preserving its incomplete manifest and evidence.
The full rerun used the same binaries with approved execution outside the
sandbox and also reproduced replacement denials. Its diagnostics retain 30
member storage faults across 23 trials, including some with no failed requests.
Six setup errors directly report replacement denial; three report quorum
failure, and two report readiness/HTTP timeouts. Two quorum-error samples have
multiple faulted members; the other retains peer read timeouts. No retained
peer error contains the earlier socket-address allocation message. These samples
do not establish every failure's cause or exclude errors between observations.

Validation (all shell commands through `rtk proxy`):

- `.tools/go/bin/go.exe build -o bin/ ./cmd/nexusdb ./cmd/nexus-experiment`
  passed after an approved retry for Go-cache access.
- `bin/nexus-experiment.exe -node ./bin/nexusdb.exe -output results -repeats 3 -operations 200 -seconds 30`
  attempted all 84 trials and exited 1 as described above. No native experiment
  or node processes remained afterward.
- Evidence checks passed for unique labels, all 84 outcomes and diagnostic
  member counts, saved-report equality, request accounting, throughput arithmetic,
  marker verification and replacement-leader successes. Copied manifest/CSV
  files matched originals byte for byte.
- `.tools/go/bin/go.exe test -count=1 -p 1 -timeout=420s ./...` passed
  (runner 4.149 s, lab 43.622 s, Raft 9.568 s).
- `.tools/go/bin/go.exe vet ./...` passed.
- `.tools/go/bin/go.exe test -race -p 1 -timeout=420s ./...` failed to build
  `runtime/cgo`: `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in`.
- `docker build -f experiments/Dockerfile.plots -t nexusdb-local:plots .`
  and `docker run --rm -v "${PWD}:/workspace" nexusdb-local:plots experiments/results/2026-12-06-full-rerun/manifest.json`
  passed, rendering 73 reports with matplotlib 3.9.4. PNG layout was inspected.

- `docker build --no-cache --target race -f deployments/Dockerfile -t nexusdb-local:race .`
  passed, freshly executing `go test -race -p 1 -timeout=420s ./...` on Linux
  (runner 12.242 s, lab 43.761 s, Raft 11.550 s). No data race was reported.
  The Windows-only replacement-handle test ran in the native suite, not Linux.
- `git diff --check` passed.

The full rerun is now recorded, but Windows replacement availability and release
qualification remain unresolved. Next: identify the process/filesystem conditions
behind replacement denials, using controlled handle tracing and an isolated data
location comparison, then characterize remaining timeout failures. Do not weaken
the storage-failure participation guard or quorum rules to hide these failures.
This checkpoint changes evidence and documentation only; milestones 10–12 remain
incomplete and no production or power-loss guarantee is claimed.

## 2026-12-07 — Election timer reset and Windows data location

Fixed an election timing bug. A ready timeout could win the election loop's
select even when an AppendEntries heartbeat or a granted vote had queued a
reset. The timeout handler now checks for the reset under the node mutex before
changing the term or persisting a self-vote. The regression test delivers a
same-term heartbeat immediately before dispatching the timeout and checks the
leader identity, in-memory term, and persisted term and vote.

Before testing the change, compared `./data/location-check` under the OneDrive
workspace with a fresh directory under the Windows sandbox's local temp root.
Both runs used the same binaries from clean revision `078e92b` and ran
sequentially, workspace first. The command was
`bin/nexus-experiment.exe -node ./bin/nexusdb.exe -output ./results -data <directory> -nodes 5 -repeats 1 -operations 200 -seconds 30`.

| Data location | Reports | Requests | Ordinary failures | Injected-crash failures | Members with retained replacement denials |
| --- | ---: | ---: | ---: | ---: | ---: |
| OneDrive workspace | 10/10 | 2,000 | 4 | 8 | 2 |
| Local temp | 10/10 | 2,000 | 0 | 8 | 0 |

Each run verified its two crash recovery markers. The workspace run retained
`raft.state` replacement denials in the snapshot-disabled concurrent trial and
the snapshot-enabled read-heavy trial. The local originals are
`results/experiment-2770801731` and `results/experiment-3911461290`, respectively.
This single sequential comparison does not identify the process holding a file,
isolate all differences between the directories, or measure the timer fix.

Validation (commands invoked through `rtk proxy`):

- `.tools/go/bin/go.exe test -overlay=<baseline-overlay> -run '^TestElectionTimeoutHonorsPendingHeartbeat$' -count=1 ./internal/raft`
  failed as expected with the pre-fix `node.go` from `078e92b`. The follower
  became a candidate in term 3 despite the pending term-2 heartbeat reset.
- `.tools/go/bin/go.exe test -run '^Test(ElectionTimeoutHonorsPendingHeartbeat|ConcurrentRegisterHistoryAcrossLeaderRestart|QuorumCommitCatchupPersistenceAndConcurrentCommands)$' -count=10 -timeout=180s ./internal/raft`
  passed (39.439 s).
- `.tools/go/bin/go.exe test -count=1 -p 1 -timeout=420s ./...` passed
  on Windows (runner 4.835 s, lab 49.941 s, Raft 10.687 s).
- `.tools/go/bin/go.exe vet ./...` passed.
- `.tools/go/bin/go.exe test -race -p 1 -timeout=420s ./...` failed to build
  `runtime/cgo` on Windows. The local MinGW GCC executable could not launch
  because Windows reported `Illegal System DLL Relocation`.
- `docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .`
  ran `go test -race -p 1 -timeout=420s ./...` on Linux. The Raft package passed
  (10.717 s). The full run failed in `TestFiveNodeReleaseWorkload/0` with seven
  failed requests out of 200 and retained peer RPC timeouts. No data race was
  reported. The release workload builds its node processes without `-race`.
- In a container built with `docker build --target source -f deployments/Dockerfile -t nexusdb-local:source .`,
  `go test -race -count=1 -timeout=240s -run '^TestFiveNodeReleaseWorkload$/^0$' ./internal/lab`
  passed in isolation with the patch (24.935 s) and again after restoring the
  baseline `node.go` inside the disposable container (16.865 s). The isolated
  runs did not reproduce the full-suite failure or establish its cause.

Windows replacement availability and release qualification remain open. Next,
repeat the directory comparison in reversed order and trace the failed rename
operations to identify their owners. Qualify sustained availability separately
on the target Linux filesystem, including the five-node workload that timed out
in the full race suite.

## 2026-12-07 — Reversed Windows comparison and benchmark failure counts

Repeated the same five-node comparison with the Windows local temp directory
first and the OneDrive workspace second. Both runs used the same clean `078e92b`
node binary as the preceding comparison. The command was
`bin/nexus-experiment.exe -node ./bin/nexusdb.exe -output ./results -data <directory> -nodes 5 -repeats 1 -operations 200 -seconds 30`.

| Data location | Reports | Reported requests | Ordinary failures in reports | Injected-crash failures in reports | Members with retained replacement denials |
| --- | ---: | ---: | ---: | ---: | ---: |
| Local temp | 10/10 | 2,000 | 0 | 8 | 0 |
| OneDrive workspace | 9/10 | 1,800 | 0 | 4 | 7 |

Both runs retained diagnostics for all ten trials. The local temp run verified
two crash recovery markers. The workspace verified one marker. Its other crash
trial timed out waiting for the restarted member to catch up, so it has no report.
That trial also retained a `raft.state` replacement denial on the member. The
local originals are `results/experiment-3743464932` and
`results/experiment-2086488110`, respectively. The reversed order reproduced the
location difference without identifying what held the files. Windows denied the
bounded `logman` kernel file-event session with and without sandbox escalation
and reported that it required an administrator. No trace was captured.

Benchmark JSON now includes `failure_counts` when requests fail, with counts by
HTTP status and separate categories for timeouts, cancellation, transport and
other errors. Linux release workload failures print the same breakdown. The
benchmark still retains the total and last error and uses the same timeouts,
request handling and recovery criteria.

Validation (commands invoked through `rtk proxy`):

- `.tools/go/bin/go.exe test -count=10 -run '^TestBenchmarkCountsRequestFailures$' ./internal/lab`
  passed (1.283 s), with two HTTP 503 responses and one timeout per repetition.
- `.tools/go/bin/go.exe test -count=1 -p 1 -timeout=420s ./...` passed on Windows
  (runner 5.141 s, lab 49.611 s, Raft 10.906 s).
- `.tools/go/bin/go.exe vet ./...` and `git diff --check` passed.
- `docker build --target source -f deployments/Dockerfile -t nexusdb-local:source .`
  and `docker run --rm -v /tmp nexusdb-local:source go test -race -count=1 -p 1 -timeout=420s ./...`
  passed on Linux, including the five-node release workload (lab 49.390 s,
  Raft 18.043 s). This run used an anonymous Docker-managed volume for `/tmp`.
  The earlier Linux timeout did not recur in this run. Its cause remains open.
