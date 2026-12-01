# NexusDB

NexusDB is a learning-oriented distributed key-value database and database
management studio. The project is being built in milestones, beginning with a
thread-safe in-memory state machine and proceeding toward durable storage,
query execution, networked replication, and a real web client.

> **Status:** Early development. The current milestones provide an in-memory
> key-value engine, local persistent WAL, a small SQL-like query engine, and
> custom Raft leader elections with per-key replicated log commitment. An early
> NexusDB Studio web preview is available for the node API. Linearizable reads,
> are served through a majority-confirmed leader read barrier. Snapshots and log
> compaction are not implemented. This is not production-ready and makes no
> full ACID claim.

## Current milestone

The storage package provides `SET`, `GET`, `DELETE`, `EXISTS`, prefix scanning,
and count operations over a concurrency-safe index. `OpenPersistent` rebuilds
that index from a checksummed append-only WAL and syncs each mutation before
applying it in memory. The query engine supports basic table DDL and row
operations; reads use full scans, and multi-row mutations are sequential rather
than transactional. In a multi-node configuration, each key mutation submitted
to the elected leader is appended to its Raft log, acknowledged by a majority,
and then applied to the local WAL; followers apply committed entries as the
leader advances the commit index. Read-only SQL is served by the leader after a
majority-confirmed read barrier; followers reject reads and writes.
See the [architecture docs](docs/architecture/overview.md), [Raft guide](docs/algorithms/raft-elections.md),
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

### NexusDB Studio preview

The React Studio preview includes a live node overview, SQL editor and results,
read-only table browsing, local Raft election state, query counters, recent
query events, and API/theme settings. It only displays fields provided by the
current node API; it does not imply replicated data or cluster-wide health.

Start the node with the Vite development origin allowed, then run the frontend
in a second terminal:

```sh
go run ./cmd/nexusdb -id node1 -listen 127.0.0.1:8080 -data-dir ./data/node1 -cors-origins http://127.0.0.1:5173
cd frontend
npm install
npm run dev
```

Open `http://127.0.0.1:5173`. The frontend requires Node.js 20.19+ or 22.12+.
The default API URL is `http://127.0.0.1:8080` and can be changed in Settings.
See [`frontend/README.md`](frontend/README.md) for frontend-specific notes.

See [`docs/api/rest.md`](docs/api/rest.md) for endpoints and security limits.
For a three-node election demo, see [`docs/algorithms/raft-elections.md`](docs/algorithms/raft-elections.md).

The repository instructions are in [`AGENTS.md`](AGENTS.md), and the dated
implementation checkpoint is in [`DEVELOPMENT.md`](DEVELOPMENT.md).
