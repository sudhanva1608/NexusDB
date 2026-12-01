# NexusDB

NexusDB is a learning-oriented distributed key-value database and database
management studio. The project is being built in milestones, beginning with a
thread-safe in-memory state machine and proceeding toward durable storage,
query execution, networked replication, and a real web client.

> **Status:** Early development. The current milestones provide an in-memory
> key-value engine, local persistent WAL, and a small SQL-like query engine.
> Distributed consensus, inter-node networking, and Studio are not yet
> implemented. REST and CLI clients are available for a standalone node. This
> is not production-ready and makes no full ACID claim.

## Current milestone

The storage package provides `SET`, `GET`, `DELETE`, `EXISTS`, prefix scanning,
and count operations over a concurrency-safe index. `OpenPersistent` rebuilds
that index from a checksummed append-only WAL and syncs each mutation before
applying it in memory. The query engine supports basic table DDL and row
operations; reads use full scans, and multi-row mutations are sequential rather
than transactional. See the [architecture docs](docs/architecture/overview.md)
and [learning guides](docs/learning/).

## Development

Requires Go 1.23 or newer.

```sh
go test ./...
go test -race ./...
```

Start a local node and CLI with:

```sh
go run ./cmd/nexusdb -id node1 -listen 127.0.0.1:8080 -data-dir ./data/node1
go run ./cmd/nexus-cli -url http://127.0.0.1:8080
```

See [`docs/api/rest.md`](docs/api/rest.md) for endpoints and security limits.

The repository instructions are in [`AGENTS.md`](AGENTS.md), and the dated
implementation checkpoint is in [`DEVELOPMENT.md`](DEVELOPMENT.md).
