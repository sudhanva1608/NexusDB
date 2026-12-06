# Full matrix after consensus connection reuse

The full Windows rerun attempted all 84 trials and exited 1 with 11
setup/readiness failures. It produced 73 reports containing 14,063 submitted
requests, of which 137 failed. This is not a successful release qualification.

The run used clean revision `fbf65da01f155db95649ef0a40e05bb4ff9ae0af`, Go
1.23.12 and the binary hash recorded in [manifest.json](manifest.json). It ran
on December 6, 2026, from 07:32:45 to 07:51:56 UTC. The AMD Ryzen 5 5600H host
has 12 logical CPUs, 16,473,133,056 bytes of physical RAM and an NTFS volume
on an SSD. The workspace is under OneDrive. [Host details](host.json) record
storage and execution context. No builds or test suites overlapped the matrix;
Docker Desktop was started afterward. Background OS activity was not controlled.

Command (through `rtk proxy`, with approved execution outside the sandbox):

```text
bin/nexus-experiment.exe -node ./bin/nexusdb.exe -output results -repeats 3 -operations 200 -seconds 30
```

| Nodes | Snapshot interval | Reports / expected | Submitted | Failed | Ordinary-workload failures |
| --- | --- | --- | --- | --- | --- |
| 1 | 0 | 10 / 12 | 1,747 | 5 | 5 |
| 1 | 128 | 10 / 12 | 1,757 | 5 | 5 |
| 3 | 0 | 12 / 15 | 2,400 | 93 | 81 |
| 3 | 128 | 15 / 15 | 2,959 | 14 | 2 |
| 5 | 0 | 14 / 15 | 2,800 | 12 | 0 |
| 5 | 128 | 12 / 15 | 2,400 | 8 | 0 |

Of the 137 failed requests, 93 occurred in ordinary workloads and 44 in injected
leader-crash workloads. All 11 reported crash trials verified their committed
marker and successful workload requests on a different leader. The twelfth
crash trial failed during seed setup. The 73 reported trials planned 14,600
requests; 537 were not submitted before the workload stopped. The 11 missing
reports represent another 2,200 planned workload requests, not zero-throughput
samples. Setup operations are outside these workload totals.

The [CSV](summary.csv) and manifest preserve all reported measurements. The
[PNG figure](measurements.png) and [SVG figure](measurements.svg) show medians
and observed min-max, with failure-rate panels and missing-report counts. The
[diagnostic summary](diagnostics-summary.json) contains 84 samples, each with
the expected member count, original-file SHA-256, member status and retained
peer errors. Full diagnostics for every setup failure and sampled storage fault
are included beside this report. All originals remain under
`results/experiment-2907669693`; trial databases remain under `data/experiments`.

Thirty member samples across 23 trials retain `raft.state` or `raft.log`
replacement denials. Some occurred in trials with zero failed workload requests:
request success alone does not establish that every member remained healthy.
The three seed quorum failures include two samples with multiple faulted
members; the remaining sample retains peer read timeouts. Six setup errors
directly report replacement denial, and two report readiness/HTTP timeouts.
These bounded post-trial observations do not establish every failure's cause.
No retained peer error contains the earlier socket-address allocation message.

An earlier sandboxed attempt, `results/experiment-425483771`, was interrupted
after replacement denials so the full matrix could run with broader access.
Its manifest remains `running`, without a finish time, and explicitly incomplete.
It is not pooled with this run. Both attempts used the same binaries. The full
rerun also reproduced replacement denials outside the sandbox; the source of
those denials remains unknown. This was not a controlled sandbox comparison.

Validation checked unique report labels, all 84 outcomes, per-trial diagnostics
counts, saved-report equality, submitted/successful/failed request accounting,
throughput arithmetic, and recovery markers plus replacement-leader successes.
Preserved manifest and CSV copies match the originals byte for byte. No native
experiment or node processes remained after completion.

Fixed configuration order, shared storage, a small working set, variable host
conditions and missing reports limit comparisons with earlier runs. Successful
request latency excludes failed requests. The results do not isolate snapshot
cost or establish independent-machine capacity, power-loss durability or
production readiness. Next work is to identify the Windows replacement-denial
source and characterize the remaining timeout failures before release validation.
