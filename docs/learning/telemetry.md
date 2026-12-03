# Reading the measurements

A query can spend time waiting for the executor, validating data and waiting for replication. The API records elapsed time around execution on the node that handled the request. It increments the error count even when execution fails. Schema refreshes and monitoring requests are excluded so opening Studio does not inflate the workload.

The meter keeps a ring of five-second buckets. A slot number distinguishes the current bucket from an earlier one stored at the same position. Each bucket contains totals and a fixed histogram. Summing the retained counts and dividing by observed time gives a request rate. Summing histogram bins until their cumulative count reaches a percentile gives an upper bound on latency. This bounds memory independently of request volume. The maximum measured latency supplies a bound for the last, open-ended bin.

The overview sums SQL rates across reachable members. It weights mean latency by the corresponding operation count, so an idle follower cannot skew the mean. Replicated copies would inflate the storage total, so the overview shows the observed leader's files and keys. A node that times out has no sample. A successful peer probe only establishes reachability from the observer at that instant. Log lag compares independent same-term samples and can change between observations.

Run `go test ./internal/metrics ./internal/api` to see the startup denominator, ring rollover, concurrent writers, percentile calculation and API classification exercised. The browser test queries a live cluster, selects a follower and checks the downloaded report.

Two interview questions to work through are why node percentiles cannot be averaged to get a cluster percentile, and how a restart partway through a bucket changes its rate denominator.
