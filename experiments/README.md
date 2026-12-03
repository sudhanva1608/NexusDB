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

Each trial preserves its result JSON immediately. A final `manifest.json`
contains results and setup/scenario errors; `summary.csv` contains comparable
metrics. The output directory has a random unique suffix and existing files
are never overwritten. Trial databases remain under `data/experiments`.
An interrupted or failed trial is not a zero-throughput success; inspect the
manifest errors and process logs. The runner exits unsuccessfully if any trial
cannot produce its report.

Build and run the standard matplotlib plotting environment, replacing
`experiment-ID` with the runner's actual directory name. In PowerShell replace
`"$PWD:/workspace"` with `"${PWD}:/workspace"`.

```sh
docker build -f experiments/Dockerfile.plots -t nexusdb-local:plots .
docker run --rm -v "$PWD:/workspace" nexusdb-local:plots results/experiment-ID/manifest.json
```

PNG and SVG plots show medians and observed min–max, not confidence intervals.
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
