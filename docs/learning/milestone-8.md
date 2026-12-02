# Milestone 8 — Running and observing a cluster

Each Compose service runs a separate OS process. The node ID, persistent
volume and peer addresses define its identity across restarts. Compose DNS
resolves a service name even if the container gets a different IP. The Raft
listener stays on the cluster network. A loopback HTTP port exposes each
node to the developer.

Studio serves its own assets and forwards API requests. It asks configured
nodes for their role before forwarding a query. A leader may step down
between discovery and execution. The node checks its term and quorum during
replication. A failed HTTP response can leave the outcome of a mutation
uncertain, so the gateway never sends the body to a second node.

To assemble a topology sample, the observer probes each configured peer
concurrently with a timeout and includes its local state. Compare commit
and applied indexes after running a query. An unreachable peer has no
reported index. The event stream sends full samples so reconnecting clients
can render the current state immediately. Two samples can miss a short election.

The browser regression executes SQL with outside asset requests blocked,
checks the table and JSON results, verifies a parser error through the
keyboard shortcut, then inspects a node in the live topology. Run
`npm ci`, `npx playwright install chromium` and `npm run test:e2e` in
`frontend` while the three-node deployment is running. Set `STUDIO_URL` to
the five-node Studio origin to repeat the same checks there.

**Interview exercise.** How can all nodes be reachable while a write fails?
Describe a change of term between the monitoring probe and commit. Explain
which RPC acknowledgements the database needs before reporting success.
