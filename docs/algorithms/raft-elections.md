# Raft elections, replicated writes, and read barriers

## Scope

`internal/raft` implements custom elections, TCP RequestVote and AppendEntries
RPCs, a durable command log, majority commit for individual key mutations,
follower suffix repair, recovery into the local WAL, and a majority-confirmed
leader read barrier. It does not implement snapshots, log compaction, dynamic
membership, RPC authentication, or TLS. It uses Go's standard `net/rpc`, not
an external Raft library.

## Election and log freshness

Election timeouts are randomized within a configured range. At timeout, a node
increments and persists its term and self-vote before requesting votes. Each
request includes the candidate's last log index and term. Voters persist a
granted vote and reject candidates whose logs are less up to date. A node
becomes leader only after a majority of the static configured membership votes
for it. A higher term causes immediate stepdown.

## Replication and commitment

The leader assigns each command a consecutive log index and its current term,
then durably saves the updated log before sending AppendEntries. Each request
includes the previous index and term, missing suffix entries, and the leader's
commit index. Followers reject a prefix mismatch with a conflict index, replace
only conflicting uncommitted suffixes, and save new entries before
acknowledging them. The leader backs up `nextIndex` and retries to catch a
follower up.

The leader counts its own durable copy and each peer's matched index. It commits
the highest current-term entry stored on a majority, persists the commit index,
then applies commands in order to its local persistent state machine. A later
AppendEntries carries the new commit index so followers apply the same
commands. A `noop` command advances the Raft log but does not modify application
data.

Each data command is one key `set` or `delete`. SQL statements that touch
multiple keys still commit each key independently, so a multi-row UPDATE,
DELETE, or DROP can partially apply. Writes sent to a follower fail with a
not-leader error and are not forwarded. A write that times out or loses quorum
may have an uncertain outcome: an uncommitted entry may later be committed by
a new majority.

## Linearizable leader reads

Before each SQL operation, the executor asks the replicated store for a
barrier. It also precedes writes because validation and multi-key updates
inspect local state. The Raft node appends a current-term no-op and waits until
it is committed through a majority and applied locally. The successful
majority response confirms this node is still the leader and that the local
state machine includes prior committed entries. Reads then execute against
that state; writes append data commands afterward. Operations on followers or
without quorum fail with not-leader or no-quorum. The protocol is conservative
and appends one no-op per SQL statement.

## Persistence and recovery

`<data-dir>/raft.state` stores `currentTerm`, `votedFor`, `commitIndex`, and
`lastApplied`. `<data-dir>/raft.log` stores the current JSON entry array. Both
are written through synced temporary files and atomic replacement. The full
JSON array is rewritten on append and suffix repair, and is intended for small
learning clusters. `PersistentStore` separately syncs applied commands to
`nexus.wal`. If the process stops after applying to the WAL but before saving
`lastApplied`, startup can safely reapply Set/Delete. On startup, committed
entries beyond `lastApplied` are replayed before the node starts listening.

## Membership and limits

Membership is static and supplied through `--peers`; each node must use the
same IDs and addresses. The node API listens on loopback by default. Raft RPC
has no authentication or TLS, so remote use is unsafe on untrusted networks.
There are no snapshots, log compaction, cluster-wide health checks, or
transactional multi-key SQL writes.

## Testing

`internal/raft` tests exercise voting and stale-log rejection, suffix repair,
single-node election, three-node election and failover, concurrent replicated
DDL, INSERT/UPDATE/DELETE application, majority loss, follower catch-up,
read-barrier quorum behavior, and recovery of committed data from each node's
WAL and Raft state.
