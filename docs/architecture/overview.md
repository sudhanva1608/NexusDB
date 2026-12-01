# NexusDB architecture

## Current scope

NexusDB is designed as a small, understandable distributed database. The first
two milestones implement a deterministic in-memory key-value state machine and
a local checksummed write-ahead log. The later distributed and client
components shown below are target architecture, not claims about current
functionality.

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
- `internal/lexer`, `internal/parser`, `internal/planner`, and
  `internal/executor` will form the explicit query processing pipeline.
- `internal/raft` will own elections, log replication, and commit decisions.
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
