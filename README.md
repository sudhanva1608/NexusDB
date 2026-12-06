# NexusDB

NexusDB is a learning-oriented distributed key-value database and database
management studio. The project is being built in milestones, beginning with a
thread-safe in-memory state machine and proceeding toward durable storage,
query execution, networked replication, and a real web client.

> **Status:** Early development. The current milestones provide an in-memory
> key-value engine, local persistent WAL, a small SQL-like query engine, and
> custom Raft leader elections with per-key replicated log commitment. An early
> NexusDB Studio connects to the node API. SQL reads require a leader and a
> majority. Nodes checkpoint the state machine every 128 applied entries,
> compact the Raft log and database WAL, and transfer snapshots to lagging peers.
> This is an early development release.

## Current milestone

The storage package provides `SET`, `GET`, `DELETE`, `EXISTS`, prefix scanning,
and count operations over a concurrency-safe index. `OpenPersistent` rebuilds
that index from a checksummed append-only WAL and syncs each mutation before
applying it in memory. The query engine supports basic table DDL and row
operations. Equality predicates on INT, TEXT and BOOLEAN primary keys can use
direct lookup; other predicates use full scans. Multi-row mutations are
sequential rather than transactional. In a multi-node configuration, each key mutation submitted
to the elected leader is appended to its Raft log, acknowledged by a majority,
and then applied to the local WAL; followers apply committed entries as the
leader advances the commit index. Read-only SQL is served by the leader after a
majority-confirmed read barrier; followers reject reads and writes.
See the [architecture docs](docs/architecture/overview.md), [Raft guide](docs/algorithms/raft-elections.md),
and [learning guides](docs/learning/).

## Start a local cluster

For a private Linux server, follow the [deployment, backup and recovery guide](docs/deployment.md).
The supported deployment path uses Linux containers, Docker-managed volumes and
loopback access through an SSH tunnel. Public exposure and production database
qualification are outside this evaluation release.

From the repository root, start three database processes and Studio with Docker Compose.

```sh
docker compose up -d --build --wait --wait-timeout 120
docker compose exec -T n1 /bin/nexus-cli -url http://studio:5174/api -query "SHOW TABLES"
```

Open [Studio](http://127.0.0.1:5174). Its gateway exposes the REST API at
`http://127.0.0.1:5174/api`. The three direct node APIs listen on loopback
ports 8081–8083. Only the leader accepts SQL. Studio chooses a node before
forwarding each request and sends the request body once.

In **Data explorer → Native keys**, set a text value, find a key by prefix,
or inspect and delete a record. The interactive CLI shares the same namespace.

```sh
docker compose exec n1 /bin/nexus-cli -url http://studio:5174/api
```

```text
\set demo/greeting hello NexusDB
\get demo/greeting
\exists demo/greeting
\keys demo/
\delete demo/greeting
\quit
```

For five nodes, run `docker compose -f deployments/compose.five.yml up -d --build`
and open [five-node Studio](http://127.0.0.1:5175). Its direct ports are
8181–8185. The deployments have independent networks and named volumes.
Use `docker compose stop` or `docker compose -f deployments/compose.five.yml stop`
to stop the corresponding cluster and retain its data.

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

Studio shows the configured members, their observed leader and their recent workload. The Performance page charts throughput and reports latency percentiles, resource usage and replication lag. Select a member and a one-, five- or fifteen-minute window to inspect or export its measurements. Studio also includes a bundled SQL editor, native key and relational record explorers, a Raft inspector, topology, recent query events and connection settings.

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
See the [security review](docs/security-review.md) for the deployment boundary
and [release verifier](deployments/verify.mjs) for failover, restart and optional
backup-restore checks. CI configuration is in [the release checks workflow](.github/workflows/ci.yml).
For a three-node election demo, see [`docs/algorithms/raft-elections.md`](docs/algorithms/raft-elections.md).

The repository instructions are in [`AGENTS.md`](AGENTS.md), and the dated
implementation checkpoint is in [`DEVELOPMENT.md`](DEVELOPMENT.md).

The topology graph follows the leader reported by each reachable follower. In Logs & events, choose a member, filter by severity and time, inspect an event, or export the filtered rows as NDJSON.

### Isolated laboratories

Build and run the optional local controller to use Studio's fault and benchmark
pages. It creates its own one-, three- or five-node trial and preserves its data
when closed; it does not control the Compose deployment.

```sh
go build -o bin/ ./cmd/nexusdb ./cmd/nexus-controller
./bin/nexus-controller
```

The controller listens at `http://127.0.0.1:5180`. See the
[laboratory guide](docs/learning/laboratories.md) and
[controller API](docs/api/laboratory.md) for controls, test commands and the
meaning of measured results.

The [first documented experiment matrix](experiments/results/2026-12-04-windows/measurements.md)
includes raw data and plots for one, three and five local nodes. It recorded
19 setup failures in 84 attempted trials and 722 failed requests in the 65
reported workloads. Windows file-replacement and five-node quorum failures
remain open; release validation is not complete.

Raft storage and state-machine failures now stop the affected node from
participating until restart. The first error remains visible in `/status`.
See [failure and recovery behavior](docs/algorithms/raft-elections.md#persistence-and-recovery);
this safeguard does not resolve the experiment's underlying availability issues.

The experiment runner supports focused `-nodes 5` reruns and preserves member
diagnostics before trial shutdown, including setup failures. A repeated Windows
five-node check reproduced quorum failures alongside peer socket-address
allocation errors and a large TCP `TIME_WAIT` population. Consensus RPCs now
reuse bounded peer connections. Three repeated five-node correctness runs
passed, and a [focused ten-trial rerun](experiments/results/2026-12-05-connection-reuse/measurements.md)
completed without setup failures: 2,000 requests, with eight failures confined
to injected leader crashes. The [full 84-trial rerun](experiments/results/2026-12-06-full-rerun/measurements.md)
produced 73 reports and 11 setup/readiness failures, with 137 failed requests
out of 14,063 submitted (93 outside injected crashes). Diagnostics retained
Windows replacement denials on 30 member samples across 23 trials, including
trials with no request failures. File-replacement availability and release
qualification remain unresolved. See the [experiment instructions](experiments/README.md).
