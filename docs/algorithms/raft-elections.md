# Raft elections, replicated writes, and read barriers

## Scope

`internal/raft` implements custom elections, TCP RequestVote and AppendEntries
RPCs, a durable command log, majority commit for individual key mutations,
follower suffix repair, recovery into the local WAL, and a majority-confirmed
leader read barrier. It does not implement dynamic
membership, RPC authentication, or TLS. It uses Go's standard `net/rpc`, not
an external Raft library.

## Election and log freshness

Election timeouts are randomized within a configured range. If a heartbeat or
granted vote has already requested a timer reset, the node discards the expired
timeout. Otherwise, it increments and persists its term and self-vote before
requesting votes. Each request includes the candidate's last log index and term.
Voters persist a granted vote and reject candidates whose logs are less up to
date. A node becomes leader only after a majority of the static configured
membership votes for it. A higher term causes immediate stepdown.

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
`lastApplied`. `<data-dir>/raft.log` stores CRC-framed entries following the latest snapshot.
Legacy JSON logs upgrade on the next save. The node verifies frame integrity and
the declared record count before replay. Each write replaces the retained log.
If the process stops after applying to the WAL but before saving
`lastApplied`, startup can safely reapply Set/Delete. On startup, committed
entries beyond `lastApplied` are replayed before the node starts listening.

A live node latches the first failure to persist state, log or snapshot data,
or to capture, restore or apply the state machine. It steps down, clears its
leader identity and refuses proposals, read barriers, votes and replication
acknowledgements until the process is restarted and durable state is reopened.
The original error remains in `/status` as `last_error`; the protocol trace
records one `storage.failed` event. Restoring filesystem access alone does not
resume that instance. Restart may replay a committed Set/Delete whose applied
checkpoint failed, so these operations must remain idempotent.

This deliberately favors safety over availability. A failed operation may
already be committed or applied; the error does not mean it was rolled back.
The Windows test holds a file handle that forbids replacement to verify this
behavior. It does not identify the source of the denied replacements in the
experiment matrix, and hardware power-loss durability remains unvalidated.

## Connection lifecycle

Each node reuses at most one outgoing consensus RPC connection per configured
peer address. Vote and AppendEntries calls on that connection are serialized;
the RPC timeout includes waiting for the connection and dialing. Shutdown
cancels dialing, closes open clients and interrupts in-flight calls. An error
discards the stream; the next independent call reconnects. The transport never
automatically retries an uncertain request. Monitoring RPCs retain their
separate, short-lived connections.

Inbound connections retain their configured count limit. A read deadline is
renewed at each request header, covering the whole header/body read without
extension for partial bytes; responses use a separate write deadline. Idle
connections expire. The first call after a remote idle close can fail and
discard the cached client before a subsequent call reconnects.

The laboratory proxy delays each client-to-server stream chunk, including on
reused connections. Partition and shutdown close both sides of active links.
It models stream disruption, not exact packet or per-RPC latency.

## Membership and limits

Membership is static and supplied through `--peers`; each node must use the
same IDs and addresses. The node API listens on loopback by default. Raft RPC
has no authentication or TLS, so remote use is unsafe on untrusted networks.
There are no cluster-wide health checks or
transactional multi-key SQL writes.

## Testing

`internal/raft` tests exercise voting and stale-log rejection, suffix repair,
single-node election, three-node election and failover, concurrent replicated
DDL, INSERT/UPDATE/DELETE application, majority loss, follower catch-up,
read-barrier quorum behavior, and recovery of committed data from each node's
WAL and Raft state.
Failure tests also cover election/vote persistence, leader and follower log and
commit saves, applied checkpoints, snapshot publication stages, concurrent
requests after a fault, and reopening after the obstruction is removed.
