# Reproducible local experiments

The runner creates a fresh private trial for every configuration. It measures
one, three and five independent processes, snapshot intervals 0 and 128,
read-heavy (90% reads), write-heavy (10%), mixed (50%), four-client mixed, and
four-client leader-crash recovery. Single-client workloads use one client.
Failure recovery is omitted for a single node. Defaults produce 84 trials:
28 configurations repeated three times, 200 operations and 64-byte payloads.

```sh
go build -o bin/ ./cmd/nexusdb ./cmd/nexus-experiment
./bin/nexus-experiment -node ./bin/nexusdb -output results -repeats 3 -operations 200 -seconds 30
```

On Windows use the `.exe` filenames. Run on an otherwise idle machine, without
concurrent builds or browser tests. Record CPU model, physical RAM, storage and
other activity alongside the automatically recorded OS, architecture, logical
CPU count, Go version, source revision and node executable SHA-256.

Use `-nodes 5` to reproduce only the five-node configurations (10 trials per
repetition). Sizes 1 and 3 are also accepted; omit the flag or use `-nodes 0`
for the original full matrix. Snapshot intervals, workloads, deadlines and
failure accounting remain the same. The manifest's expected count reflects
the selected sizes.

```sh
./bin/nexus-experiment -node ./bin/nexusdb -output results -nodes 5 -repeats 1 -operations 200 -seconds 30
```

Each trial preserves its result JSON immediately. `manifest.json` is checkpointed
before starting processes and before and after every trial. It contains build
metadata, the expected trial count, completed reports, setup/scenario errors,
and the active trial. A run interrupted abruptly retains `status: running`
and no finish time; that is an incomplete run, not a successful experiment.
The last checkpoint is replaced through a synced temporary file. A checkpoint
write failure stops the runner; inspect any separately saved trial JSON too.
At normal completion, `summary.csv` contains comparable metrics. The output
directory has a random unique suffix; prior run directories and individual trial
files are never overwritten. Trial databases default to `data/experiments`.
On Windows, use `-data <directory>` to put trial databases outside any
sync-managed workspace. The two location comparisons are recorded in
[DEVELOPMENT.md](../DEVELOPMENT.md).

Use the trial JSON or manifest to inspect `failure_counts`, which breaks
reported workload failures down by HTTP status, timeout, cancellation,
transport error, or other error.
An interrupted or failed trial is not a zero-throughput success; inspect the
manifest errors and process logs. The runner exits unsuccessfully if any trial
cannot produce its report.

Each attempted trial also writes `<label>-diagnostics.json`, including setup
failures. The runner samples every member directly before stopping the trial,
with a separate five-second deadline even if the workload was canceled.
Unavailable members retain their sampling errors. The bounded samples include
Raft status, recent protocol events, log metadata and the most recent RPC error
and cumulative error count for each peer. They omit stored keys and values.
These are post-trial observations, not an atomic cluster snapshot or proof that
the latest retained error caused a particular request failure. Historical RPC
errors may remain after recovery. Sampling is outside measured workload time.
A diagnostics-file write failure stops the runner and leaves its manifest
incomplete. Abrupt process termination can still prevent the final sample.

Build and run the standard matplotlib plotting environment, replacing
`experiment-ID` with the runner's actual directory name. In PowerShell replace
`"$PWD:/workspace"` with `"${PWD}:/workspace"`.

```sh
docker build -f experiments/Dockerfile.plots -t nexusdb-local:plots .
docker run --rm -v "$PWD:/workspace" nexusdb-local:plots results/experiment-ID/manifest.json
```

PNG and SVG plots show medians and observed min–max, not confidence intervals.
Failure-rate panels accompany successful-request latency; the figure reports
request failures, trial errors, reported/expected counts and run status.
No numbers are synthesized for missing trials. Raw resource samples preserve
per-node CPU percentage, heap bytes, database bytes, last election duration,
startup recovery duration and commit/application indexes. Samples are endpoints,
not peak resource measurements. Heap bytes are not total process RSS. P50/P95/P99
describe successful requests only; always report failure counts beside them.

All configurations sync individual durable mutations and Raft state. Snapshot
interval is the supported persistence configuration under comparison. There is
currently no group-commit or relaxed-fsync mode, so this experiment does not
claim a comparison of batching policies. Clients share a finite seeded key set;
this is a bounded microbenchmark, not an industry benchmark or capacity claim.
All nodes share one host and disk; process failures do not emulate independent
machine or disk failures. A request timeout can leave its write outcome unknown.

See [the laboratory learning guide](../docs/learning/laboratories.md) for the
operation schedule, latency definitions and fault semantics.

## Measured runs

[4 December 2026, native Windows](results/2026-12-04-windows/measurements.md):
all 84 trials attempted, 65 reports, 19 setup failures and 722 failed requests
out of 12,933 submitted requests. Raw data, host details and PNG/SVG plots are
preserved with the report. Five-node quorum failures and denied file replacements
remain unresolved; this is not a successful reliability qualification.

[5 December 2026, five-node diagnostic excerpts](results/2026-12-05-five-node/diagnostics-summary.json):
10 trials attempted, five reports and five setup/readiness failures. All reports
were from the snapshot-disabled trials, which ran first; the four ordinary
workloads had no request errors, and the leader-crash workload recorded four
errors while verifying its recovery marker. The later failures retained Windows
socket-address allocation errors. The [full first failed seed sample](results/2026-12-05-five-node/r1-n5-s128-read-heavy-diagnostics.json)
is also preserved. This fixed-order diagnostic run does not establish that
snapshots caused the failures. See the dated checkpoint in `DEVELOPMENT.md` for
the repeated-test reproduction and validation limits.

[5 December 2026, connection-reuse rerun](results/2026-12-05-connection-reuse/measurements.md):
all ten focused five-node trials reported, without setup failures. Of 2,000
requests, eight failed in injected leader crashes; both recovery markers were
verified. Ordinary workloads had no request failures, although one retained
four peer RPC timeouts. The manifest, CSV and diagnostic excerpts are preserved.

[6 December 2026, full connection-reuse rerun](results/2026-12-06-full-rerun/measurements.md):
84 attempts, 73 reports and 11 setup/readiness failures; 137 of 14,063 submitted
requests failed, including 93 in ordinary workloads. All 11 reported crash
trials verified recovery. The retained samples include 30 member storage faults
across 23 trials, but no earlier socket-address allocation messages. The full
rerun reproduced replacement denials outside the sandbox. Raw measurements,
host provenance and failure diagnostics are preserved; release qualification
remains incomplete.
