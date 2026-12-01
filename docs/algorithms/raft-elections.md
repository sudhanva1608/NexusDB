# Raft election and heartbeat implementation

## Scope

`internal/raft` currently implements follower, candidate, and leader roles,
randomized elections, RequestVote RPCs, empty AppendEntries heartbeats, and
persistent `currentTerm`/`votedFor`. It does not yet implement the Raft log,
majority commitment, snapshots, or a linearizable read protocol. The role shown
by `/status` is not a claim that query writes are replicated.

## Election lifecycle

```mermaid
stateDiagram-v2
  [*] --> Follower
  Follower --> Candidate: election timeout
  Candidate --> Leader: votes exceed majority
  Candidate --> Follower: higher term or heartbeat
  Leader --> Follower: higher term RPC
  Leader --> Leader: send empty AppendEntries heartbeats
```

Each follower resets its randomized election timer when it grants a vote or
accepts a valid heartbeat. At timeout, it increments its term, votes for
itself, persists that state, then requests votes from configured peers over
TCP. It becomes leader only after it receives votes from a majority of the
configured membership. A one-node configuration elects itself after the first
timeout.

## Persistent state

Each node writes JSON to `<data-dir>/raft.state`. Updates are written to a
temporary file, synced, closed, then renamed into place. The node persists a
new term before campaigning, and a vote before granting it. A malformed state
file prevents startup rather than silently resetting the term or vote. Each
cluster member must use its own data directory.

## RPCs

- `Raft.RequestVote` carries a term and candidate ID. A node grants at most one
  vote per term and only to a configured peer.
- `Raft.AppendEntries` currently carries a term and leader ID only. It is used
  as a heartbeat and causes followers to reset their election timeout. Log
  matching fields and entries arrive in the replication milestone.

RPC calls use TCP dial deadlines. The implementation is a custom protocol
using Go's standard `net/rpc`; it does not depend on a Raft library.

## Membership and safety limits

Membership is a static peer map passed on each process command line. Every
node must be configured with the same IDs and addresses. The majority is
`floor(cluster_size/2) + 1`. Without a majority, a candidate cannot become
leader. Since write commitment does not exist yet, this milestone only proves
leader-election behavior, not data safety under partitions.

The RPC listener has no authentication or TLS. Local-only binds are enforced by
the node command unless `--allow-remote` is explicitly supplied. Remote use is
unsafe on untrusted networks.

## Testing

The tests exercise one-vote-per-term behavior, stale and unknown candidates,
higher-term stepdown, persisted vote recovery, single-node election,
three-node election, and failover after stopping the leader. The multi-node
test uses independent Raft nodes communicating through real TCP listeners.
