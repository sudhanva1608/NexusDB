package main

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/nexusdb/nexusdb/internal/lab"
)

type trial struct {
	Repeat int           `json:"repeat"`
	Report lab.Benchmark `json:"report"`
}

type trialEvidence struct {
	At      time.Time              `json:"at"`
	Members []lab.MemberDiagnostic `json:"members"`
	Error   string                 `json:"error,omitempty"`
}

func clusterSizes(nodes int) ([]int, error) {
	switch nodes {
	case 0:
		return []int{1, 3, 5}, nil
	case 1, 3, 5:
		return []int{nodes}, nil
	default:
		return nil, errors.New("nodes must be 0 (full matrix), 1, 3 or 5")
	}
}

func expectedTrials(sizes []int, repeats int) int {
	count := 0
	for _, size := range sizes {
		count += 10 // Five workloads at each of two snapshot intervals.
		if size == 1 {
			count -= 2 // A single node cannot run leader-crash recovery.
		}
	}
	return count * repeats
}

type manifest struct {
	Started    time.Time  `json:"started"`
	Finished   *time.Time `json:"finished,omitempty"`
	Status     string     `json:"status"`
	Expected   int        `json:"expected_trials"`
	Active     string     `json:"active_trial,omitempty"`
	OS         string     `json:"os"`
	Arch       string     `json:"arch"`
	CPUs       int        `json:"logical_cpus"`
	Go         string     `json:"go_version"`
	Revision   string     `json:"revision"`
	Modified   bool       `json:"modified"`
	NodeSHA256 string     `json:"node_sha256"`
	Arguments  []string   `json:"arguments"`
	Trials     []trial    `json:"trials"`
	Errors     []string   `json:"errors"`
}

func save(path string, value any) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	err = encoder.Encode(value)
	return errors.Join(err, file.Close())
}

// Checkpoint metadata before starting any processes and after each outcome.
// An interrupted run remains explicitly incomplete, with its active trial named.
func checkpoint(directory string, record manifest) error {
	file, err := os.CreateTemp(directory, "manifest-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(record); err != nil {
		return errors.Join(err, file.Close())
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(directory, "manifest.json"))
}

func execute(ctx context.Context, binary, base string, size, snapshots, operations, seconds int, workload lab.Workload) (report lab.Benchmark, evidence trialEvidence, err error) {
	defer func() {
		if evidence.At.IsZero() {
			evidence.At = time.Now().UTC()
		}
		if err != nil {
			evidence.Error = err.Error()
		}
	}()
	cluster, err := lab.New(binary, base, size, snapshots)
	if err != nil {
		return report, evidence, err
	}
	defer cluster.Close()
	// Sample before shutdown, even when the workload's context has expired.
	// Diagnostics are outside the measured workload and have their own bound.
	defer func() {
		evidence.At = time.Now().UTC()
		diagnostic, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		evidence.Members = cluster.Diagnostics(diagnostic)
	}()
	ready, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = cluster.WaitReady(ready)
	cancel()
	if err != nil {
		return report, evidence, err
	}
	workload.Operations, workload.Seconds, workload.PayloadBytes = operations, seconds, 64
	deadline, cancel := context.WithTimeout(ctx, time.Duration(seconds+60)*time.Second)
	defer cancel()
	report, err = cluster.Benchmark(deadline, workload)
	return report, evidence, err
}

func run() error {
	node := flag.String("node", "./bin/nexusdb", "node executable")
	output := flag.String("output", "./results", "parent directory for a fresh result directory")
	data := flag.String("data", "./data/experiments", "parent directory for retained trial data")
	repeats := flag.Int("repeats", 3, "independent trials per configuration (1-20)")
	operations := flag.Int("operations", 200, "operations per trial (1-5000)")
	seconds := flag.Int("seconds", 30, "submission deadline per trial (1-120)")
	nodes := flag.Int("nodes", 0, "cluster size: 1, 3, 5, or 0 for the full matrix")
	flag.Parse()
	sizes, err := clusterSizes(*nodes)
	if err != nil {
		return err
	}
	if *repeats < 1 || *repeats > 20 || *operations < 1 || *operations > 5000 || *seconds < 1 || *seconds > 120 {
		return errors.New("experiment configuration outside supported limits")
	}
	binary, err := filepath.Abs(*node)
	if err != nil {
		return err
	}
	file, err := os.Open(binary)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	for _, directory := range []string{*output, *data} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			return err
		}
	}
	directory, err := os.MkdirTemp(*output, "experiment-")
	if err != nil {
		return err
	}
	fmt.Println("Results:", directory)
	record := manifest{Started: time.Now().UTC(), Status: "running", Expected: expectedTrials(sizes, *repeats), OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), Go: runtime.Version(), NodeSHA256: hex.EncodeToString(hash.Sum(nil)), Arguments: os.Args[1:], Trials: []trial{}, Errors: []string{}}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				record.Revision = setting.Value
			}
			if setting.Key == "vcs.modified" {
				record.Modified = setting.Value == "true"
			}
		}
	}
	if err := checkpoint(directory, record); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	workloads := []lab.Workload{
		{Kind: "read-heavy", Clients: 1, ReadPercent: 90},
		{Kind: "write-heavy", Clients: 1, ReadPercent: 10},
		{Kind: "mixed", Clients: 1, ReadPercent: 50},
		{Kind: "concurrent", Clients: 4, ReadPercent: 50},
		{Kind: "failure-recovery", Clients: 4, ReadPercent: 50},
	}
	for repeat := 1; repeat <= *repeats && ctx.Err() == nil; repeat++ {
		for _, size := range sizes {
			for _, snapshots := range []int{0, 128} {
				for _, workload := range workloads {
					if ctx.Err() != nil {
						break
					}
					if size == 1 && workload.Kind == "failure-recovery" {
						continue
					}
					label := fmt.Sprintf("r%d-n%d-s%d-%s", repeat, size, snapshots, workload.Kind)
					record.Active = label
					if err := checkpoint(directory, record); err != nil {
						return err
					}
					report, evidence, err := execute(ctx, binary, *data, size, snapshots, *operations, *seconds, workload)
					if saveErr := save(filepath.Join(directory, label+"-diagnostics.json"), evidence); saveErr != nil {
						return errors.Join(err, saveErr)
					}
					record.Active = ""
					if err != nil {
						record.Errors = append(record.Errors, label+": "+err.Error())
						fmt.Fprintln(os.Stderr, label, err)
						if err := checkpoint(directory, record); err != nil {
							return err
						}
						continue
					}
					entry := trial{Repeat: repeat, Report: report}
					if err := save(filepath.Join(directory, label+".json"), entry); err != nil {
						return err
					}
					record.Trials = append(record.Trials, entry)
					if err := checkpoint(directory, record); err != nil {
						return err
					}
					fmt.Printf("%s completed=%d failed=%d successful_ops/s=%.2f p95_ms=%.2f\n", label, report.Completed, report.Failures, report.SuccessRate, report.Latency.P95)
				}
			}
		}
	}
	finished := time.Now().UTC()
	record.Finished = &finished
	record.Status = "complete"
	if len(record.Errors) > 0 {
		record.Status = "completed_with_errors"
	}
	if ctx.Err() != nil {
		record.Status = "interrupted"
	}
	if err := checkpoint(directory, record); err != nil {
		return err
	}
	summary, err := os.OpenFile(filepath.Join(directory, "summary.csv"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	writer := csv.NewWriter(summary)
	writer.Write([]string{"repeat", "nodes", "snapshot_every", "workload", "clients", "completed", "failures", "successful_ops_s", "read_p95_ms", "write_p95_ms", "p50_ms", "p95_ms", "p99_ms", "availability_ms", "catchup_ms"})
	for _, entry := range record.Trials {
		report := entry.Report
		availability, catchup := "", ""
		if report.Recovery != nil {
			availability, catchup = fmt.Sprint(report.Recovery.AvailableMS), fmt.Sprint(report.Recovery.CatchupMS)
		}
		decimal := func(value float64) string { return strconv.FormatFloat(value, 'f', 6, 64) }
		writer.Write([]string{fmt.Sprint(entry.Repeat), fmt.Sprint(report.ClusterSize), fmt.Sprint(report.SnapshotEvery), report.Workload.Kind, fmt.Sprint(report.Workload.Clients), fmt.Sprint(report.Completed), fmt.Sprint(report.Failures), decimal(report.SuccessRate), decimal(report.Reads.P95), decimal(report.Writes.P95), decimal(report.Latency.P50), decimal(report.Latency.P95), decimal(report.Latency.P99), availability, catchup})
	}
	writer.Flush()
	if err := errors.Join(writer.Error(), summary.Close()); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(record.Errors) > 0 {
		return fmt.Errorf("%d trials failed; see manifest", len(record.Errors))
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
