# NexusDB architecture

## Current scope

NexusDB is designed as a small, understandable distributed database. Current
milestones implement an in-memory key-value state machine, a local checksummed
write-ahead log, a limited SQL-like query pipeline, a local REST/CLI node, and
custom Raft leader election over TCP. Replicated log commitment and the Studio
client are still future work.

```mermaid
flowchart LR
  CLI[CLI] --> API[HTTP API]
  Studio[Studio UI] --> API
  API --> Query[Lexer, parser, planner, executor]
  Query --> Node[Database node]
  Node --> Raft[Raft consensus]
  Raft --> WAL[Write-ahead log]
  WAL --> State[State machine and index]
  Node <-->|Raft RPC| Peers[Peer nodes]
  Node --> Metrics[Metrics and events]
  API --> Metrics
```

## Planned boundaries

- `internal/storage` owns the in-memory key/value state machine and index.
- `internal/wal` encodes durable mutations and replays them during restart.
- `internal/lexer`, `internal/parser`, `internal/ast`, `internal/planner`, and
  `internal/executor` implement the current query processing pipeline.
- `internal/raft` owns elections and empty AppendEntries heartbeats; replicated
  log and commit decisions remain future work.
- `internal/transport` will carry peer RPCs between independent processes.
- `internal/api` will expose query and operational endpoints to clients.
- `frontend` will display data returned by the running API; it will not invent
  cluster state.

## Storage state machine and WAL

The initial store maps non-empty string keys to byte values. A single
`sync.RWMutex` protects the map. Writes and deletes hold the exclusive lock;
reads and scans hold a shared lock. Values are copied at the API boundary to
prevent callers from mutating state without synchronization. Prefix scans are
sorted for deterministic output. `internal/wal` frames each mutation as a
big-endian payload length, payload, and IEEE CRC-32 checksum. The payload
contains a monotonically increasing sequence, operation, key/value lengths,
key, and value. `PersistentStore` appends and syncs the entry before applying
the change to its in-memory map. Startup replays contiguous records and
truncates only an incomplete trailing frame. A complete record with invalid
structure or checksum causes an explicit corruption error. Compaction and
snapshots are future work.

## Current query language

The lexer tracks line and column positions, recognizes escaped single-quoted
strings and SQL-style `--` comments, and rejects unsupported characters.
The parser builds AST nodes for CREATE/DROP/SHOW/DESCRIBE, INSERT, SELECT,
UPDATE, and DELETE, including comparisons, AND/OR, ORDER BY, LIMIT, and
COUNT(*). The planner produces explicit operation and access-path metadata.
The executor persists JSON schema metadata and rows in the key-value store;
the primary key determines each row's storage key and is checked for
uniqueness. Reads and filtered mutations currently use full scans.

Multi-row UPDATE, DELETE, and DROP apply one key mutation at a time. They are
not atomic as a group; if an operation fails midway, earlier row changes may
remain applied. Individual persistent key mutations are synced through the
WAL. The SQL-like language is not full SQL and unsupported syntax is rejected.
The complete current grammar is documented in
[`query-language.md`](query-language.md).

## Current Raft election engine

Each `raft.Node` listens on its own TCP address and stores `currentTerm` and
`votedFor` in `raft.state` under that node's data directory. The node uses
`net/rpc` with Gob-encoded RequestVote and empty AppendEntries heartbeat RPCs.
Election timeouts are randomized within a configured range. A candidate
persists its new term and self-vote before requesting votes, and a voter
persists its grant before replying. A majority of the configured membership is
required to become leader. Higher-term messages cause a node to step down.

This milestone does not replicate log entries or route database writes through
the leader. A displayed Raft leader is therefore an election result only; it
does not yet imply write consistency or availability guarantees.

## Planned request path

```mermaid
sequenceDiagram
  participant C as Client
  participant A as API and query executor
  participant R as Raft leader
  participant F as Raft followers
  participant S as State machine
  C->>A: SQL-like query
  A->>R: validated command
  R->>F: append log entry
  F-->>R: durable acknowledgements
  R->>S: apply committed entry
  R-->>A: result and commit index
  A-->>C: structured response
```

This request path is planned. It becomes valid only after consensus and
storage milestones are implemented and tested.
