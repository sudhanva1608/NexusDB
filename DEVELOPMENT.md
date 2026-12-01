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
