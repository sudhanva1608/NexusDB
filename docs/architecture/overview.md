# NexusDB architecture

## Current scope

NexusDB is designed as a small, understandable distributed database. Current
milestones implement an in-memory key-value state machine, a local checksummed
write-ahead log, a limited SQL-like query pipeline, a local REST/CLI node, and
custom Raft elections with majority-committed per-key mutations over TCP. An
early Studio client is available. Leader reads require a quorum. Nodes compact applied entries into snapshots.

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
- `internal/raft` owns elections, durable command-log replication, and
  majority-commit decisions. Snapshot installation supports lagging peers.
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
structure or checksum causes an explicit corruption error. Snapshots compact the WAL to the current live keys.

## Current query language

The lexer tracks line and column positions, recognizes escaped single-quoted
strings and SQL-style `--` comments, and rejects unsupported characters.
The parser builds AST nodes for CREATE/DROP/SHOW/DESCRIBE, INSERT, SELECT,
UPDATE, and DELETE, including comparisons, AND/OR, ORDER BY, LIMIT, and
COUNT(*). The planner produces explicit operation and access-path metadata.
The executor persists JSON schema metadata and rows in the key-value store;
the primary key determines each row's storage key and is checked for
uniqueness. SELECT, UPDATE and DELETE can use direct lookup for an equality
predicate on an INT, TEXT or BOOLEAN primary key, including equality inside
an AND expression. The executor still validates and evaluates the complete
predicate. FLOAT primary keys and predicates without a usable equality use
full scans; there is no cost-based optimizer or secondary index.

Multi-row UPDATE, DELETE, and DROP apply one key mutation at a time. They are
not atomic as a group; if an operation fails midway, earlier row changes may
remain applied. Individual persistent key mutations are synced through the
WAL. The SQL-like language is not full SQL and unsupported syntax is rejected.
The complete current grammar is documented in
[`query-language.md`](query-language.md).

## Current Raft replication engine

Each `raft.Node` listens on its own TCP address and stores term, vote, commit
index, and applied index in `raft.state`; its uncompacted command log is stored
in `raft.log`. Both files are atomically replaced after syncing a temporary
file. The current log format rewrites the retained framed log for each append or
suffix repair, so it is intended for learning and small datasets, not high
write volume. A candidate includes its last log index and term in RequestVote;
voters reject candidates with stale logs.

The leader appends each primitive key `set` or `delete` to its local log before
sending AppendEntries. Followers check the previous index and term, repair
conflicting uncommitted suffixes, persist incoming entries, and only then
acknowledge them. The leader advances commit index after a majority has stored
an entry from its current term, persists that index, and applies committed
commands to the local persistent WAL. Followers apply entries up through the
leader's reported commit index. On startup, committed commands that were not
marked applied are replayed; Set and Delete are idempotent in the current
state machine.

The storage adapter routes SQL executor key mutations through the proposer and
all SQL statements through a linearizable barrier. The barrier commits a no-op
in the current term through a majority before the executor inspects local
state; this also protects write validation and multi-key update scans. Reads
on a follower fail rather than return a potentially stale value, and operations
without quorum are unavailable. Writes submitted to a follower fail with a
not-leader error; there is no forwarding. If quorum is lost, the client can
receive an error while its uncommitted command remains in the log; that
command may be committed later. Multi-key UPDATE, DELETE, and DROP remain
sequential and are not atomic as a group. Raft RPC uses plain TCP.

## Current mutation path

```mermaid
sequenceDiagram
  participant C as Client
  participant A as API and query executor
  participant R as Raft leader
  participant F as Raft followers
  participant S as State machine
  C->>A: SQL-like query
  A->>R: key mutation from SQL executor
  R->>F: append log entry
  F-->>R: durable acknowledgements
  R->>S: apply after majority commit
  R-->>A: mutation result
  A-->>C: structured response
```

One SQL statement may issue several independently committed key mutations.
This path therefore provides per-key majority commitment and linearizable
leader reads, not SQL transaction atomicity.
