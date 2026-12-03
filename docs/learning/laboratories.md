# Local fault and benchmark laboratories

The controller creates independent NexusDB processes with private, persistent
directories and dynamically allocated loopback ports. It never operates on the
Compose clusters or an arbitrary process supplied by a browser. Start it from
the repository root:

```sh
go build -o bin/ ./cmd/nexusdb ./cmd/nexus-controller
./bin/nexus-controller
```

Open Studio at `http://127.0.0.1:5174`, then choose **Fault laboratory** or
**Benchmark laboratory**. The controller listens at `127.0.0.1:5180`. Every
action needs confirmation. Close the trial when finished; its directory and
JSON reports remain under `data/lab`. Starting another trial never deletes or
reuses the previous trial's database files.

## How the modules cooperate

`internal/lab/cluster.go` owns child processes, stdin lifetime pipes and HTTP
clients. A child shuts down if its supervising pipe closes. Stop and restart
controls simulate a process crash with an OS kill; restart reuses that member's
WAL, Raft log and snapshot. The supervisor does not accept executable paths,
shell commands, filesystem paths or Docker commands from HTTP requests.

`link.go` places a TCP proxy on every directed Raft connection. Disconnect and
partition close active connections and reject new ones. Restore opens the same
links again. Latency adds a delay before establishing each peer RPC connection;
it is a connection delay, not a bandwidth limit or per-packet network emulator.
HTTP inspection stays reachable while Raft links are partitioned.

`scenario.go` writes a unique marker, crashes or isolates the leader, and waits
for a different leader to read that acknowledged value. It also commits a new
value while the original fault remains active. The partition scenario checks
that the isolated former leader does not acknowledge a write. Restoration waits
for all members to apply at least the observed majority prefix. This is a
specific consistency check, not a general proof of linearizability. A failed
write may have an uncertain outcome; callers must not infer absence from a
timeout.

`benchmark.go` seeds a bounded key set, then measures actual HTTP requests with
1–32 clients. Reads verify payload bytes. The deterministic read/write schedule
uses `(operation * 37) % 100`, giving the configured proportion over each block
of 100 operations. Percentiles use nearest rank over successful operations.
Failures are counted separately; throughput is successful operations divided
by the client execution interval. The duration limits submissions, while
in-flight requests retain their HTTP timeout. Setup, resource sampling and
post-workload recovery are outside the throughput interval. CPU, heap, database
bytes and replication state are preserved in before/after member samples.

The failure-recovery workload starts a leader-crash scenario during client
traffic. Failed operations are counted and never replayed. A later operation
can use a newly observed leader. Small operation budgets can finish before
recovery; inspect the scenario report as well as the throughput result.

## Validation and failure modes

The Go integration test builds a real node executable and verifies partition
visibility, leader crash, minority rejection, catch-up and measured reads and
writes. The link test measures imposed connection delay and verifies drop and
restore using an actual TCP echo server. Controller tests exercise foreign
origins, rebinding hosts, confirmation, unknown fields, request size, methods,
and overlapping action rejection. The Playwright lab suite starts its own
controller and Studio gateway and exercises confirmation cancellation, all
node and network controls, both scenarios and benchmark JSON export.

```sh
go test -count=1 ./internal/lab ./cmd/nexus-controller
go build -o .tools/lab-bin/ ./cmd/nexusdb ./cmd/nexus-controller ./cmd/nexus-studio
cd frontend
npm run build
npm run test:lab
```

On Windows set `PLAYWRIGHT_CHANNEL=msedge` before the browser command. Ports
5174 and 5180 must be free; the suite refuses to reuse existing servers.
Desktop CPU or disk contention can cause real quorum timeouts. Do not convert
failed operations into successes or remove them from benchmark reports.

Interview questions: Why must the controller avoid replaying failed writes?
How does majority intersection protect against two committed leaders? Why do
we measure both service restoration and follower catch-up? Why does a read
barrier add disk traffic? What does process-crash testing establish, and what
does it leave unknown about hardware power loss?
