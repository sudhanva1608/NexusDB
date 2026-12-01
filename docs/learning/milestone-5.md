# Learning guide: Raft elections

## What it does and why it exists

Raft election chooses one leader among configured processes. A leader is
needed to serialize future replicated log entries. This milestone implements
the election and heartbeat foundation; writes still do not go through Raft.

## Concepts in the implementation

- **Terms:** monotonically increasing election epochs distinguish stale RPCs.
- **Voting:** each node durably records at most one candidate per term.
- **Randomized timeouts:** different timeout durations reduce repeated
  split-vote rounds.
- **Majority quorum:** a node becomes leader only with more than half of the
  statically configured members.
- **Heartbeats:** empty AppendEntries messages tell followers that a leader is
  active and reset their election timers.
- **Persistent state:** term and vote survive process restart so a node cannot
  forget a vote it already granted.
- **Transport:** standard-library TCP and `net/rpc` connect separate node
  listeners; Raft state is not shared in memory.

## Lifecycle

`New` loads `raft.state`. `Start` opens a TCP listener and starts RPC, election,
and heartbeat loops. An election timeout persists a new term and self-vote,
then asks peers concurrently for votes. A majority changes the role to leader.
Incoming higher-term RPCs persist the new term and return the node to follower.
`Stop` closes the listener and worker loops.

## Failure cases and limits

A voter that cannot persist a vote returns an RPC error and does not grant it.
A node with a higher observed term steps down. Static membership must match on
every process. RPCs are unauthenticated and should stay on loopback for local
experiments. Log freshness checks, replicated entries, commitment, snapshots,
partition handling beyond elections, and linearizable reads remain future
work. Until then, leader status does not protect database writes.

## Tests

Unit tests check durable votes, one vote per term, stale/unknown vote requests,
term stepdown, and corrupt-state handling. Network tests run three independent
Raft instances over TCP, confirm one leader, stop it, and confirm a higher-term
replacement. `go test ./...` and `go vet ./...` passed. Race checks require a
64-bit Windows C compiler that is unavailable in this environment.

## Interview questions

1. Why does a voter persist `votedFor` before sending a grant?
2. Why randomize election timeouts?
3. How does majority quorum prevent two leaders in the same term?
4. Why can an old leader still believe it is leader in a minority partition?
5. What additional rule is needed before a new leader can safely commit logs?
