# Milestone 6: replicated log and majority commitment

## Goal

Route each persistent key mutation through the custom Raft implementation. The
leader acknowledges a mutation only after a majority has durably stored its
log entry and the committed command has been applied to the leader's WAL.

## Follow one mutation

The SQL executor still performs individual `Set` and `Delete` calls. In a
cluster, `storage.ReplicatedStore` turns each call into a Raft command:

1. The leader appends `{index, term, operation, key, value}` to `raft.log` and
   syncs the file replacement.
2. It sends AppendEntries to configured peers. A follower checks the prefix,
   repairs uncommitted conflicts, saves the entries, then acknowledges them.
3. After acknowledgements from a majority, the leader saves `commitIndex` and
   applies commands in index order to its `PersistentStore` WAL.
4. Later AppendEntries messages carry the commit index so followers apply the
   same commands to their own WALs.

If the leader cannot reach a majority, it returns an error and leaves the
uncommitted entry in its log. That operation may later be committed, so callers
must treat a lost-quorum error as an uncertain outcome. A follower rejects
writes with a not-leader error; forwarding is not implemented.

## Try a three-node cluster

Run these commands in three terminals from the repository root. Each node needs
its own HTTP port, Raft port, and data directory. Start a browser client only
against the node you want to inspect; its status is local to that process.

```sh
go run ./cmd/nexusdb -id n1 -listen 127.0.0.1:8081 -raft-listen 127.0.0.1:9081 -peers n2=127.0.0.1:9082,n3=127.0.0.1:9083 -data-dir ./data/n1
go run ./cmd/nexusdb -id n2 -listen 127.0.0.1:8082 -raft-listen 127.0.0.1:9082 -peers n1=127.0.0.1:9081,n3=127.0.0.1:9083 -data-dir ./data/n2
go run ./cmd/nexusdb -id n3 -listen 127.0.0.1:8083 -raft-listen 127.0.0.1:9083 -peers n1=127.0.0.1:9081,n2=127.0.0.1:9082 -data-dir ./data/n3
```

After an election, send a `CREATE TABLE` or `INSERT` to the elected leader's
HTTP API. `GET /status` reports that node's `raft_commit_index` and
`raft_last_applied` plus `raft_last_log_index`. Follower reads may take a
heartbeat to reflect the new commit index. The CLI does not yet discover the
leader, so use the leader's HTTP endpoint directly.

## Read consistency

Every SQL statement executes a Raft barrier before the executor inspects local
state. The barrier commits a current-term no-op through a majority. This
confirms the leader still has quorum and that prior committed commands have
been applied locally. This also protects write validation and update scans.
Followers reject statements rather than return stale data. A lost quorum makes
operations unavailable. The current implementation appends one no-op per SQL
statement.

## Limits

- Commit is per key mutation. Multi-row UPDATE, DELETE, and DROP are not atomic;
  an error can leave earlier mutations committed.
- SQL operations require the current leader and a quorum; follower requests are
  unavailable.
- The log is kept in a JSON file and rewritten on append or suffix repair. It
  has no snapshot or compaction and is intended for small learning clusters.
- Membership is static. Nodes must use identical peer membership.
- The RPC protocol has no authentication or TLS. Keep it on loopback or a
  trusted network.
