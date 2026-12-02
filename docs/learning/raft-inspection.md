# Reading the Raft inspector

Generate a query in Studio, then choose a follower in **Raft consensus**.
Look for `append.received`. Its index is the end of the prefix covered by the
request. A later `commit.advanced` can appear when the follower learns of
the leader's majority decision. The replicated log view shows how far that
member has applied entries. The inspector reads the member directly, so it
can still explain a minority node's state when SQL reads fail there.

The node records events under its existing state lock. Fixed-capacity rings
reuse space as older events expire. A separate election ring preserves
campaign observations after ordinary log traffic fills the protocol ring.
Inspection copies metadata under the same lock and releases it before RPC
serialization. Snapshot contents, application keys and values stay out of
the reply. Telemetry requires neither a database write nor a consensus vote.

During catch-up a peer may need a snapshot followed by log entries. A
snapshot acknowledgement advances that peer's match index through the
snapshot boundary. The leader then sends its remaining suffix. A timeout
allows one retry of the replication request in the same leadership term.
Heartbeats skip peers with a replication worker already in flight.

Tests verify ring rollover, copied samples, a durable conflict repair,
unavailable peers and a proposal that needs both snapshot and suffix
replication to reach a majority. The browser test selects a follower,
filters heartbeat events and opens its retained log.

**Interview exercise.** If a follower reports an entry at index 80 while its
commit index is 79, what could happen to entry 80 during an election?
Which event and index would you inspect to distinguish commitment from
reconciliation?
