# Windows experiment measurements, 4 December 2026

Run status: `completed_with_errors`. 65 reports and 19 trial errors out of 84 planned trials. Reported workloads submitted 12,933 requests, of which 722 failed. Setup/scenario errors are separate from these request counts. 2 reported trials submitted fewer than the requested operation budget.

Three repetitions were requested per configuration. The table includes every report, including reports with failed requests. Throughput and P95 are medians of trial statistics, not a pooled latency percentile. Missing reports are not zero-valued samples.

The main finding is an availability problem, not a clean capacity comparison:
656 failed requests occurred in workloads without an injected crash, and 66
occurred in crash-recovery workloads. All six reported recovery trials verified
the acknowledged marker and served workload requests on a replacement leader.
There are no five-node recovery reports with snapshots enabled because all
three attempts failed during setup.

Of the 19 setup failures, four reported denied Windows file replacements and
15 reported failure to commit through a majority. The file errors occurred
both inside and outside the sandbox during this session. The data directory
is under OneDrive Documents, but neither sync interference nor any other root
cause has been established. The large five-node variation also remains
unexplained; these observations must not be described as a passing reliability
test or as evidence that snapshotting alone caused the differences.

The host was a Ryzen 5 5600H with 12 logical CPUs, 16,473,133,056 bytes of RAM
and a Micron MTFDKBA512QFM-1BD1AABHA SSD. Docker was stopped during measurement;
builds and browser tests were not run concurrently. Background OS and sync
activity were not controlled. See [environment details](environment.json),
[the complete manifest](manifest.json), [per-trial CSV](summary.csv), and
[the vector plot](measurements.svg). The manifest includes all 65 raw reports;
the older and interrupted runs described in the environment file are excluded.

| Nodes | Snapshot interval | Workload | Reports | Submitted | Failed | Median successful ops/s | Median P95 (ms) |
| ---: | ---: | --- | ---: | ---: | ---: | ---: | ---: |
| 1 | 0 | read-heavy | 3/3 | 600 | 0 | 76.06 | 23.39 |
| 1 | 0 | write-heavy | 3/3 | 600 | 3 | 48.84 | 25.67 |
| 1 | 0 | mixed | 3/3 | 600 | 0 | 57.12 | 25.25 |
| 1 | 0 | concurrent | 3/3 | 600 | 1 | 64.08 | 85.84 |
| 1 | 128 | read-heavy | 3/3 | 600 | 1 | 92.33 | 20.02 |
| 1 | 128 | write-heavy | 2/3 | 400 | 2 | 46.78 | 28.62 |
| 1 | 128 | mixed | 2/3 | 400 | 0 | 53.65 | 28.46 |
| 1 | 128 | concurrent | 3/3 | 600 | 1 | 54.33 | 102.42 |
| 3 | 0 | read-heavy | 3/3 | 600 | 0 | 36.91 | 47.84 |
| 3 | 0 | write-heavy | 3/3 | 600 | 0 | 19.65 | 61.96 |
| 3 | 0 | mixed | 3/3 | 600 | 0 | 24.79 | 58.94 |
| 3 | 0 | concurrent | 3/3 | 600 | 0 | 24.69 | 199.82 |
| 3 | 0 | failure-recovery | 3/3 | 600 | 12 | 18.83 | 253.37 |
| 3 | 128 | read-heavy | 2/3 | 400 | 0 | 35.38 | 50.50 |
| 3 | 128 | write-heavy | 3/3 | 600 | 0 | 19.45 | 68.91 |
| 3 | 128 | mixed | 3/3 | 600 | 0 | 23.51 | 67.04 |
| 3 | 128 | concurrent | 2/3 | 400 | 0 | 24.77 | 206.32 |
| 3 | 128 | failure-recovery | 2/3 | 400 | 9 | 18.27 | 258.04 |
| 5 | 0 | read-heavy | 3/3 | 563 | 18 | 21.43 | 73.16 |
| 5 | 0 | write-heavy | 3/3 | 570 | 70 | 8.86 | 144.31 |
| 5 | 0 | mixed | 3/3 | 600 | 97 | 14.92 | 94.10 |
| 5 | 0 | concurrent | 1/3 | 200 | 0 | 17.10 | 326.51 |
| 5 | 0 | failure-recovery | 1/3 | 200 | 45 | 11.00 | 469.01 |
| 5 | 128 | read-heavy | 2/3 | 400 | 190 | 10.53 | 85.88 |
| 5 | 128 | write-heavy | 2/3 | 400 | 182 | 8.15 | 133.95 |
| 5 | 128 | mixed | 1/3 | 200 | 91 | 10.13 | 108.16 |
| 5 | 128 | concurrent | 0/3 | 0 | 0 | — | — |
| 5 | 128 | failure-recovery | 0/3 | 0 | 0 | — | — |

## Leader crash and restart

Times are median [observed minimum, maximum] in milliseconds. Service restoration verifies an acknowledged marker on a replacement leader; catch-up measures the restarted member reaching the observed applied prefix. The replacement-success count confirms whether workload requests used the replacement leader.

| Nodes | Snapshot interval | Reports | Service restored (ms) | Catch-up (ms) | Replacement successes |
| ---: | ---: | ---: | --- | --- | ---: |
| 3 | 0 | 3/3 | 2400 [1556, 4602] | 121 [114, 125] | 555 |
| 3 | 128 | 2/3 | 1905 [1654, 2156] | 118 [118, 118] | 369 |
| 5 | 0 | 1/3 | 1754 [1754, 1754] | 131 [131, 131] | 144 |
| 5 | 128 | 0/3 | — | — | 0 |

## Trial errors

- `r1-n1-s128-write-heavy: seed workload: HTTP 400: raft: replace state: rename data\experiments\trial-327657712\n1\raft.state.tmp data\experiments\trial-327657712\n1\raft.state: Access is denied.`
- `r1-n3-s128-read-heavy: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r1-n5-s0-concurrent: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r1-n5-s0-failure-recovery: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r1-n5-s128-concurrent: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r1-n5-s128-failure-recovery: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r2-n1-s128-mixed: seed workload: HTTP 400: raft: replace state: rename data\experiments\trial-4014408802\n1\raft.state.tmp data\experiments\trial-4014408802\n1\raft.state: Access is denied.`
- `r2-n3-s128-concurrent: seed workload: HTTP 400: raft: replace log: rename data\experiments\trial-1517950927\n2\raft.log.tmp data\experiments\trial-1517950927\n2\raft.log: Access is denied.`
- `r2-n3-s128-failure-recovery: seed workload: HTTP 400: raft: replace log: rename data\experiments\trial-1480486168\n2\raft.log.tmp data\experiments\trial-1480486168\n2\raft.log: Access is denied.`
- `r2-n5-s128-read-heavy: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r2-n5-s128-write-heavy: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r2-n5-s128-mixed: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r2-n5-s128-concurrent: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r2-n5-s128-failure-recovery: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r3-n5-s0-concurrent: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r3-n5-s0-failure-recovery: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r3-n5-s128-mixed: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r3-n5-s128-concurrent: seed workload: HTTP 503: raft: command was not committed by a majority`
- `r3-n5-s128-failure-recovery: seed workload: HTTP 503: raft: command was not committed by a majority`

## Non-fault workloads with failed requests

Only the last request error is retained per report; this is not a complete error trace.

- Repeat 1, n=1, snapshots=0, write-heavy: 1/200 failures; `HTTP 400: raft: replace state: rename data\experiments\trial-2090123189\n1\raft.state.tmp data\experiments\trial-2090123189\n1\raft.state: Access is denied.`
- Repeat 1, n=1, snapshots=0, concurrent: 1/200 failures; `HTTP 400: raft: replace state: rename data\experiments\trial-904118570\n1\raft.state.tmp data\experiments\trial-904118570\n1\raft.state: Access is denied.`
- Repeat 1, n=1, snapshots=128, concurrent: 1/200 failures; `HTTP 400: raft: replace log: rename data\experiments\trial-2051487518\n1\raft.log.tmp data\experiments\trial-2051487518\n1\raft.log: Access is denied.`
- Repeat 1, n=5, snapshots=0, read-heavy: 18/200 failures; `HTTP 503: raft: command was not committed by a majority`
- Repeat 1, n=5, snapshots=0, write-heavy: 70/200 failures; `HTTP 503: raft: command was not committed by a majority`
- Repeat 1, n=5, snapshots=0, mixed: 71/200 failures; `HTTP 503: raft: command was not committed by a majority`
- Repeat 1, n=5, snapshots=128, read-heavy: 91/200 failures; `HTTP 503: raft: command was not committed by a majority`
- Repeat 1, n=5, snapshots=128, write-heavy: 99/200 failures; `HTTP 503: raft: command was not committed by a majority`
- Repeat 1, n=5, snapshots=128, mixed: 91/200 failures; `HTTP 503: raft: command was not committed by a majority`
- Repeat 2, n=1, snapshots=0, write-heavy: 2/200 failures; `HTTP 400: raft: replace state: rename data\experiments\trial-1342730598\n1\raft.state.tmp data\experiments\trial-1342730598\n1\raft.state: Access is denied.`
- Repeat 2, n=1, snapshots=128, write-heavy: 1/200 failures; `HTTP 400: raft: replace state: rename data\experiments\trial-2146835717\n1\raft.state.tmp data\experiments\trial-2146835717\n1\raft.state: Access is denied.`
- Repeat 3, n=1, snapshots=128, read-heavy: 1/200 failures; `HTTP 400: raft: replace state: rename data\experiments\trial-2832429090\n1\raft.state.tmp data\experiments\trial-2832429090\n1\raft.state: Access is denied.`
- Repeat 3, n=1, snapshots=128, write-heavy: 1/200 failures; `HTTP 400: raft: replace state: rename data\experiments\trial-1989886410\n1\raft.state.tmp data\experiments\trial-1989886410\n1\raft.state: Access is denied.`
- Repeat 3, n=5, snapshots=0, mixed: 26/200 failures; `HTTP 503: raft: command was not committed by a majority`
- Repeat 3, n=5, snapshots=128, read-heavy: 99/200 failures; `HTTP 503: raft: command was not committed by a majority`
- Repeat 3, n=5, snapshots=128, write-heavy: 83/200 failures; `HTTP 503: raft: command was not committed by a majority`

## Provenance and interpretation

Source revision: `42d56df92e8f36a0fb88216d745fe8d8e7488697`; runner working tree modified: `True`. Node SHA-256: `bb08e014919557c1421f15a0368e86089a0c21d6f3d83dcd7c6f79408247a07b`. go1.23.12, windows/amd64, 12 logical CPUs. UTC interval: 2026-12-04T04:45:57.8343653Z to 2026-12-04T05:00:06.443432Z.

These are short local microbenchmarks with a 32-key working set, 64-byte payloads, 200 requested operations and a 30-second submission deadline. Reads also persist a quorum barrier. All nodes share one host and disk. No throughput scaling, independent-machine availability, power-loss durability or production readiness is established. Failure latency is excluded from P95; timeouts can leave write outcomes uncertain. The fixed trial order, three repeats and filesystem failures limit causal claims about snapshot overhead.

![Measured throughput, latency, recovery and failure rates](measurements.png)
