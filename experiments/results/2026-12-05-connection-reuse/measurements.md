# Five-node validation after connection reuse

This focused Windows run used the modified working tree based on `3aa71e1`,
with the node SHA-256 and arguments preserved in [manifest.json](manifest.json).
It ran from 16:10:36 to 16:13:19 UTC on December 5, 2026. Docker was stopped;
no build or test suite overlapped the run. This is one shared-host repetition,
not a release qualification or a controlled performance comparison.

Command, invoked through `rtk proxy`:

```text
bin/nexus-experiment.exe -node ./bin/nexusdb.exe -output results -nodes 5 -repeats 1 -operations 200 -seconds 30
```

All ten trials produced reports and the runner exited 0 with status `complete`.
All 2,000 requested operations were submitted. Eight failed requests occurred
in the two leader-crash workloads (four each); the other eight workloads had
zero failed requests. Both recovery trials verified the committed marker and
served workload requests on a different leader. Exit 0 does not mean that
every request succeeded.

The [CSV](summary.csv) and manifest retain the measured results. The
[diagnostic summary](diagnostics-summary.json) retains each member's status and
peer failure records, plus hashes of the original diagnostic files. All ten
samples contain five member records. Original full diagnostics remain in
`results/experiment-3640842470` and are not all copied into this checkpoint.

No retained peer error reports socket-address allocation failure. One mixed
workload with snapshots enabled retained four AppendEntries timeout records,
one per peer, despite reporting no failed workload requests. Recovery samples
retain connection-reset errors to the stopped leader. These samples are
bounded histories, not proof that no transport error occurred between samples.

Separately, three repetitions of `TestFiveNodeReleaseWorkload` passed both
snapshot settings (0 and 128): 1,200 workload requests without failure and six
leader-crash recovery checks. All six post-workload diagnostic samples had
empty peer failure lists. This supports the bounded reuse change but does not
establish the cause of all earlier failures. The full 84-trial matrix, Windows
file-replacement availability and broader release qualification remain open.
