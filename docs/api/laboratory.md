# Local controller API

The optional controller binds only IPv4 `127.0.0.1` (default port 5180).
Requests must use its exact bound Host. It permits browser origins
`http://127.0.0.1:5173`, `:5174`, `:5175` and their `localhost` equivalents.
It has no authentication against other programs running as the local user.

- `GET /state`: current isolated members, last report, the most recent 80
  actions, and the busy flag. No trial is represented as `cluster: null`.
- `POST /action`: JSON object, at most 8192 bytes, with `X-Nexus-Lab: 1` and
  `confirm: true`. Unknown fields and trailing JSON are rejected. One action
  runs at a time; overlap returns 409. Actions have a three-minute context.

| kind | Additional fields | Effect |
| --- | --- | --- |
| start | size: 1, 3 or 5; optional snapshot_every: 0–65536 | New private trial; 128 is the default snapshot interval |
| close | none | Stop owned processes and preserve data |
| stop / restart | node | Crash or restart one configured member |
| disconnect / reconnect | node | Disable or restore that member's Raft links |
| latency | node, delay_ms: 0–2000 | Delay client-to-server stream chunks on incident links, including reused connections |
| partition | group: array of member IDs | Split into two nonempty groups |
| restore-network | none | Clear partitions, isolation and delay |
| scenario | name: leader-crash or leader-partition | Write, fault, verify and restore |
| benchmark | workload | Measure actual native key operations |

Workload fields are `clients` (1–32), `operations` (1–5000), `read_percent`
(0–100), `payload_bytes` (1–4096), `seconds` (1–120), and `kind`.
Kinds: `read-heavy`, `write-heavy`, `mixed`, `concurrent`, `failure-recovery`.
Read-heavy requires at least 50% reads and write-heavy at most 50%.
Failure recovery requires at least three members.

Successful scenarios and benchmarks are saved as unique JSON files in the
configured trials directory and returned in the response. When workload requests
fail, benchmark JSON includes `failure_counts`. Keys include HTTP status codes
such as `http_503`, plus `timeout`, `transport`, `canceled`, and `other`. The counts
sum to `failures`, and `last_error` retains the message for the last failure in
workload order.

No endpoint accepts a filesystem path, external node address, executable or
shell command. The controller is for trusted local development, not a remote
administrative API.
See [the laboratory guide](../learning/laboratories.md) for measurement limits.
