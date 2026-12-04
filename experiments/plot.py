import argparse
import json
import statistics
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("manifest", type=Path)
    arguments = parser.parse_args()
    manifest = json.loads(arguments.manifest.read_text(encoding="utf-8"))
    trials = manifest["trials"]
    if not trials:
        raise SystemExit("No measured trials to plot")
    figure, axes = plt.subplots(3, 2, figsize=(12, 12), constrained_layout=True)
    colors = ["#087f8c", "#cc6135", "#6755a3", "#50733c", "#b52b45"]

    def series(axis, kind, snapshots, field, label, color, sizes=(1, 3, 5)):
        positions, medians, lower, upper = [], [], [], []
        for size in sizes:
            reports = [entry["report"] for entry in trials
                       if entry["report"]["cluster_size"] == size
                       and entry["report"]["snapshot_every"] == snapshots
                       and entry["report"]["workload"]["kind"] == kind]
            values = []
            for report in reports:
                if field == "failure_percent":
                    if report["completed"] == 0:
                        continue
                    value = 100 * report["failures"] / report["completed"]
                else:
                    distribution = report.get(field.split(".")[0])
                    if isinstance(distribution, dict) and distribution.get("count") == 0:
                        continue
                    value = report
                    for component in field.split("."):
                        value = value[component]
                values.append(value)
            if not values:
                continue
            median = statistics.median(values)
            positions.append(size)
            medians.append(median)
            lower.append(median - min(values))
            upper.append(max(values) - median)
        axis.errorbar(positions, medians, yerr=[lower, upper], label=label,
                      color=color, marker="o", capsize=4, linewidth=1.5)

    for kind, color in zip(("read-heavy", "write-heavy", "mixed", "concurrent"), colors):
        series(axes[0, 0], kind, 128, "successful_ops_per_second", kind, color)
    axes[0, 0].set(title="Successful throughput · snapshots every 128 entries",
                   ylabel="Successful operations / second")
    for snapshots, color in zip((0, 128), colors):
        series(axes[0, 1], "mixed", snapshots, "successful_ops_per_second",
               "Snapshots off" if snapshots == 0 else "Every 128 entries", color)
    axes[0, 1].set(title="Snapshot interval comparison · mixed workload", ylabel="Successful operations / second")
    for operation, color in zip(("read", "write"), colors):
        series(axes[1, 0], "mixed", 128, operation + "_latency.p95_ms", operation, color)
    axes[1, 0].set(title="Successful request P95 · mixed workload", ylabel="Milliseconds")
    for field, label, color in zip(("available_ms", "catchup_ms"),
                                  ("Verified service restoration", "Follower catch-up"), colors):
        series(axes[1, 1], "failure-recovery", 128, "recovery." + field, label, color, sizes=(3, 5))
    axes[1, 1].set(title="Leader crash · snapshots every 128 entries", ylabel="Milliseconds")
    if not any(entry["report"]["cluster_size"] == 5
               and entry["report"]["snapshot_every"] == 128
               and entry["report"]["workload"]["kind"] == "failure-recovery"
               for entry in trials):
        axes[1, 1].text(0.97, 0.5, "No five-node reports\nfor this configuration",
                        transform=axes[1, 1].transAxes, ha="right", color="#555555")
    for axis, snapshots in zip(axes[2], (0, 128)):
        for kind, color in zip(("read-heavy", "write-heavy", "mixed", "concurrent", "failure-recovery"), colors):
            series(axis, kind, snapshots, "failure_percent", kind, color,
                   sizes=(3, 5) if kind == "failure-recovery" else (1, 3, 5))
        axis.set(title=f"Failed requests · snapshot interval {snapshots}",
                 ylabel="Failed / submitted requests (%)")
    for axis in axes.flat:
        axis.set_xlabel("Independent local nodes")
        axis.set_xticks([1, 3, 5])
        axis.set_ylim(bottom=0)
        axis.grid(axis="y", alpha=0.25)
        axis.legend(fontsize=8)
    failed = sum(entry["report"]["failures"] for entry in trials)
    submitted = sum(entry["report"]["completed"] for entry in trials)
    figure.suptitle("NexusDB local experiments · median and observed min–max\n"
                   f"{manifest['os']}/{manifest['arch']} · {manifest['logical_cpus']} logical CPUs · "
                   f"{len(trials)}/{manifest.get('expected_trials', len(trials))} reported trials · {manifest['started'][:10]}\n"
                   f"{failed}/{submitted} requests failed · {len(manifest.get('errors', []))} trial errors · {manifest.get('status', 'legacy manifest')}\n"
                   "Latency excludes failed requests; missing trials are not zero-valued samples", fontsize=11)
    for extension in ("svg", "png"):
        figure.savefig(arguments.manifest.parent / ("measurements." + extension), dpi=160)
    print(f"Plotted {len(trials)} trials with matplotlib {matplotlib.__version__}")


if __name__ == "__main__":
    main()
