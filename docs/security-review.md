# Private deployment security review

Scope: repository HTTP API, Studio gateway, laboratory controller and custom
Raft transport. This is a source/test review, not an external penetration test.

| Boundary | Implemented control | Remaining constraint |
| --- | --- | --- |
| Node HTTP | Loopback default; remote bind requires explicit opt-in; strict bounded JSON bodies; origin allowlist for browser mutations; HTTP deadlines | No authentication or authorization. CORS is not an authentication boundary. |
| Studio gateway | Fixed configured upstream origins; bounded parallel status probes; highest observed term selection; faulted members excluded; bounded body and transport deadlines; no replay after forwarding a mutation | A role observation can become stale. Upstream still enforces leadership/quorum. No user authentication. |
| Raft TCP | Static member IDs; log/term checks; inbound connection count, request-read and response-write deadlines; bounded outgoing consensus connection reuse; framed persistent log and checksummed snapshots | IDs are not cryptographic identities. Gob decoding has no per-message byte quota. Reachable peers must be trusted. |
| Laboratory controller | Separate loopback process; fixed operations and validated member IDs; isolated supervised child processes | Development only; exclude from remote deployment. No arbitrary shell or Docker socket endpoint. |
| Persistence | Sync before acknowledgement; corruption checks; first storage failure stops participation; replay and snapshot recovery tests | No cross-process data-directory lock or hardware power-loss qualification. One process per volume. |
| Containers | UID 65532; read-only root; dropped capabilities; no-new-privileges; PID limit; internal network; host ports bound to loopback | Named volumes contain sensitive data. A single host is a common failure domain. |
| Operational data | Bounded history/trace rings; diagnostics omit row values | SQL history can contain literals. Error paths may disclose local filenames. Protect the whole API and backups. |

The approved deployment boundary is private Linux Docker volumes, with SSH-tunnel
access to host loopback. Public exposure requires a separate authentication/TLS
design and validation, including protection of every direct node and RPC path.

Regression checks cover request size, CORS, controller action boundaries, RPC
connection limits, persistent corruption, gateway target selection/no-replay,
fault readiness, concurrent register histories and restart recovery. Parser and
Raft log fuzzing supplement those checks; bounded campaigns are not exhaustive.
Dependency audit and supported-toolchain validation results are recorded in
`DEVELOPMENT.md` rather than assumed here.
