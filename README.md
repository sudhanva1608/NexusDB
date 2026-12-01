# NexusDB

NexusDB is a learning-oriented distributed key-value database and database
management studio. The project is being built in milestones, beginning with a
thread-safe in-memory state machine and proceeding toward durable storage,
query execution, networked replication, and a real web client.

> **Status:** Early development. The current milestones provide an in-memory
> key-value engine and a local persistent WAL-backed store. SQL, Raft,
> networking, and Studio are not yet implemented. This is not production-ready
> and makes no full ACID claim.

## Current milestone

The storage package provides `SET`, `GET`, `DELETE`, `EXISTS`, prefix scanning,
and count operations over a concurrency-safe index. `OpenPersistent` rebuilds
that index from a checksummed append-only WAL and syncs each mutation before
applying it in memory. See the [architecture docs](docs/architecture/overview.md)
and [learning guides](docs/learning/).

## Development

Requires Go 1.23 or newer.

```sh
go test ./...
go test -race ./...
```

The repository instructions are in [`AGENTS.md`](AGENTS.md), and the dated
implementation checkpoint is in [`DEVELOPMENT.md`](DEVELOPMENT.md).
