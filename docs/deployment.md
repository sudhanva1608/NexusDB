# Private Linux deployment

This release targets a private evaluation deployment on one Linux Docker host,
with Docker-managed volumes and access through an SSH tunnel. Three processes
on one host exercise quorum behavior but do not survive a host or disk failure.
The API and Raft transport have no authentication or TLS. Keep every published
port on loopback; do not expose them through a public load balancer.

## Build and start

Install Docker Engine with the Compose plugin. Copy the repository to the
server, including `frontend/package-lock.json`, then run from its root:

```sh
docker compose config --quiet
docker compose up -d --build --wait --wait-timeout 120
docker compose ps
docker compose exec -T n1 /bin/nexus-cli -url http://studio:5174/api -query "SHOW TABLES"
```

Studio binds host port 5174 on loopback. From your workstation:

```sh
ssh -N -L 5174:127.0.0.1:5174 your-user@your-server
```

Open <http://127.0.0.1:5174>. Keep the tunnel open. The separate laboratory
controller is a development tool and is not included in this deployment.

For five members, substitute
`docker compose -f deployments/compose.five.yml` for `docker compose` and use
port 5175 for Studio. Its named volumes and host ports are independent of the
three-member deployment. Membership is static; do not use `--scale` or change
IDs/peer lists on an existing data set.

The images run as UID 65532 with read-only root filesystems, dropped capabilities,
no-new-privileges, and a process limit. Only `/data` is writable in nodes. The
cluster network is internal; Raft ports are not published. Named volumes avoid
the unresolved Windows file-replacement failures observed under OneDrive.
Do not mount a sync-managed Windows directory as database storage.

## Readiness and verification

`/health` reports that the HTTP process responds. `/ready` reports local
participation: a leader is known, the role is leader/follower, and no local
error is retained. It does **not** establish quorum availability. SQL and native
requests still perform a majority-confirmed barrier. Compose healthchecks use
`/ready`; Studio waits for node healthchecks before starting. Docker's restart
policy handles exited processes; an unhealthy but running node needs operator
attention. See [Compose startup ordering](https://docs.docker.com/compose/how-tos/startup-order).

With Node.js 24 on the verification machine, run:

```sh
node deployments/verify.mjs --backup-restore
# Or, against the five-member deployment:
node deployments/verify.mjs --five --backup-restore
```

This checks the running containers' private port bindings, non-root users,
read-only filesystems, dropped capabilities, internal networks and managed data
volumes, and records the exact image IDs. It creates uniquely named test records,
stops the leader, verifies new writes on the replacement leader, and restarts
the member. It then removes the majority while leaving the leader running,
checks that SQL and native reads return 409/503, restores the majority, stops
the full cluster, and verifies persistence.
The optional backup step restores into a separate project with fresh volumes.
It temporarily uses the same loopback ports while the original cluster is stopped.
Do this during a maintenance window. On success it removes only its own test
records from the original deployment. Failed checks preserve them for diagnosis.

Evidence and offline archives are written beneath `results/release-<id>/`.
The report records SHA-256 hashes and sizes for each archive; hashes are checked
again before restore. These hashes detect accidental changes, not authenticity
against an attacker who can also alter the report.
The stopped restore project and its volumes remain for inspection. Protect
these files as database contents, and move a copy to separate storage.

## Backup and restore

Back up **all members together while stopped**. Copy the entire per-member
directory: `nexus.wal`, `raft.state`, `raft.log`, `raft.snapshot` when present,
and any accompanying files. Do not copy a live WAL independently of Raft state.
Preserve each directory's original member ID and UID/GID 65532 ownership.

On a Linux shell, for the three-member deployment:

```sh
mkdir -m 700 backup
docker compose stop
for member in n1 n2 n3; do
  container=$(docker compose ps -a -q "$member")
  docker cp "$container:/data/." - > "backup/$member.tar" || exit 1
done
docker compose start
```

Restore into a **new project with empty volumes**, while the original deployment
is stopped to free its ports. Use the exact source/image version that created
the backup first. Example Linux shell commands:

```sh
docker compose stop
docker compose -p nexusdb-restored create --no-build
for member in n1 n2 n3; do
  container=$(docker compose -p nexusdb-restored ps -a -q "$member")
  docker cp -a - "$container:/data" < "backup/$member.tar" || exit 1
done
docker compose -p nexusdb-restored start
docker compose -p nexusdb-restored exec -T n1 /bin/nexus-cli -url http://studio:5174/api -query "SHOW TABLES"
```

Keep the original volumes until application data has been checked. A restore
rolls back writes after the backup. Do not combine member directories from
different backups, remove Raft files to force startup, or start two processes
against one data directory. Power-loss recovery and cross-version data-format
compatibility have not been qualified.

## Updates, shutdown and diagnosis

Before updating, stop writes, back up all members and retain the previous
image IDs/source version. Rebuild and restart the complete static deployment
during a maintenance window. Rolling upgrades between different protocol
versions are not supported. Rollback uses the old images **and their matching
offline backup** in fresh volumes; it is not a binary downgrade over newer data.

```sh
docker compose logs --tail=100
docker compose ps
docker compose stop
# Restart with the same volumes:
docker compose start
```

`docker compose down` retains named volumes. Do not add `--volumes` unless you
intend to delete the database. Monitor disk space: live data, snapshots and
uncommitted logs can grow. There is no storage quota or online backup API.

Inspect `/api/status` and `/api/raft?node=n1` through Studio. `last_error`
retains a local fault; `peer_failures` contains each peer's most recent RPC
error, timestamp, method and cumulative failure count. These are historical
observations, not proof that a peer is currently unavailable. When a storage
fault is reported, address the underlying filesystem issue and restart the
affected process. A failed write may already be committed; do not blindly
replay non-idempotent application operations.

## Release gates and limits

The release image uses Go 1.27.4, selected from the
[official supported release history](https://go.dev/doc/devel/release#go1.27.0).
The module retains Go 1.23 language compatibility for older development setups;
those older toolchains are not the deployment baseline. Rebuild for security
updates rather than assuming a previously built image updates itself.

```sh
docker build --target verify -f deployments/Dockerfile -t nexusdb-local:verify .
docker build --target race -f deployments/Dockerfile -t nexusdb-local:race .
cd frontend
npm ci
npm audit --audit-level=high
npm run test:e2e -- --workers=1
```

The verification target runs Go tests, vet and bounded parser/log fuzz campaigns.
The race target runs all Go tests with race instrumentation. Browser tests need
a running Compose deployment and an installed Playwright browser. CI repeats
these checks; adding the workflow does not mean a hosted run has already passed.
See `DEVELOPMENT.md` for the actual command results and remaining limits.

This is an evaluation release, not a production database qualification. Missing
authentication/TLS, dynamic membership, multi-key transactions, proven power-loss
durability and the unresolved historical availability failures remain release
constraints. Use expendable or separately backed-up data.
