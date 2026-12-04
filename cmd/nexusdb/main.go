package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nexusdb/nexusdb/internal/api"
	"github.com/nexusdb/nexusdb/internal/executor"
	"github.com/nexusdb/nexusdb/internal/metrics"
	"github.com/nexusdb/nexusdb/internal/raft"
	"github.com/nexusdb/nexusdb/internal/storage"
)

func main() {
	var nodeID, listen, raftListen, peersRaw, dataDir, corsOrigins string
	var allowRemote bool
	var snapshotEvery uint64
	flag.StringVar(&nodeID, "id", "node1", "node identifier")
	flag.StringVar(&listen, "listen", "127.0.0.1:8080", "HTTP listen address")
	flag.StringVar(&raftListen, "raft-listen", "127.0.0.1:9081", "Raft RPC listen address")
	flag.StringVar(&peersRaw, "peers", "", "comma-separated peer entries id=host:port")
	flag.StringVar(&dataDir, "data-dir", "./data/node1", "persistent data directory")
	flag.StringVar(&corsOrigins, "cors-origins", "", "comma-separated allowed browser origins")
	flag.BoolVar(&allowRemote, "allow-remote", false, "allow a non-loopback listen address (no authentication is configured)")
	flag.Uint64Var(&snapshotEvery, "snapshot-every", 128, "snapshot after this many applied entries (0 disables automatic snapshots)")
	electionMin := flag.Duration("election-min", 1500*time.Millisecond, "minimum Raft election timeout")
	electionMax := flag.Duration("election-max", 3*time.Second, "maximum Raft election timeout")
	heartbeat := flag.Duration("heartbeat", 150*time.Millisecond, "leader heartbeat interval")
	rpcTimeout := flag.Duration("rpc-timeout", 600*time.Millisecond, "timeout for a peer RPC")
	inboundTimeout := flag.Duration("inbound-rpc-timeout", 5*time.Second, "maximum lifetime of an inbound peer connection")
	maxRPCConnections := flag.Int("max-rpc-connections", 128, "maximum simultaneous inbound peer connections")
	watchParent := flag.Bool("parent-watch", false, "shut down when the supervising process closes stdin")
	flag.Parse()
	peers, err := parsePeers(peersRaw)
	if err != nil {
		slog.Error("invalid peer list", "error", err)
		os.Exit(2)
	}
	if !allowRemote && (!loopbackAddress(listen) || !loopbackAddress(raftListen)) {
		slog.Error("refusing non-loopback listen address without --allow-remote", "http_listen", listen, "raft_listen", raftListen)
		os.Exit(2)
	}
	if !allowRemote {
		for id, address := range peers {
			if !loopbackAddress(address) {
				slog.Error("refusing non-loopback peer without --allow-remote", "peer", id, "address", address)
				os.Exit(2)
			}
		}
	}
	recoveryStart := time.Now()
	store, err := storage.OpenPersistent(dataDir)
	if err != nil {
		slog.Error("open database", "error", err)
		os.Exit(1)
	}
	sampler := metrics.NewSampler(nodeID, dataDir, store.Len, recoveryStart)
	raftNode, err := raft.New(raft.Config{
		ElectionTimeoutMin: *electionMin, ElectionTimeoutMax: *electionMax,
		HeartbeatInterval: *heartbeat, RPCTimeout: *rpcTimeout,
		InboundRPCTimeout: *inboundTimeout, MaxRPCConnections: *maxRPCConnections,
		Performance: sampler.Sample, ID: nodeID, ListenAddress: raftListen, DataDir: dataDir, Peers: peers, SnapshotEvery: snapshotEvery, Snapshot: store.Snapshot, Restore: store.Restore, Apply: func(command raft.Command) error {
			switch command.Operation {
			case "set":
				return store.Set(command.Key, command.Value)
			case "delete":
				_, err := store.Delete(command.Key)
				return err
			case "noop":
				return nil
			default:
				return fmt.Errorf("unsupported replicated operation %q", command.Operation)
			}
		}})
	if err != nil {
		_ = store.Close()
		slog.Error("configure Raft", "error", err)
		os.Exit(1)
	}
	sampler.Recovery = time.Since(recoveryStart)
	if err := raftNode.Start(); err != nil {
		_ = store.Close()
		slog.Error("start Raft", "error", err)
		os.Exit(1)
	}
	replicatedStore, err := storage.NewReplicated(store, raftNode)
	if err != nil {
		_ = raftNode.Stop()
		_ = store.Close()
		slog.Error("configure replicated storage", "error", err)
		os.Exit(1)
	}
	engine := executor.New(replicatedStore)
	origins := splitOrigins(corsOrigins)
	service := api.New(engine, api.Options{Logs: raftNode.Logs, RecordRequest: raftNode.RecordRequest, Meter: sampler.Meter, LocalMeasurement: sampler.Sample, Performance: raftNode.Performance, Diagnostics: raftNode.Diagnostics, Cluster: raftNode.ClusterView, NodeID: nodeID, ListenAddress: listen, DataDir: dataDir, AllowedOrigins: origins, Consensus: func() api.ConsensusStatus {
		status := raftNode.Status()
		return api.ConsensusStatus{LastError: status.LastError, Role: string(status.Role), Term: status.Term, VotedFor: status.VotedFor, LeaderID: status.LeaderID, PeerCount: status.PeerCount, CommitIndex: status.CommitIndex, LastLogIndex: status.LastLogIndex, LastApplied: status.LastApplied}
	}})
	server := service.HTTPServer()
	serverErr := make(chan error, 1)
	go func() {
		slog.Info("NexusDB node listening", "node_id", nodeID, "address", listen, "raft_address", raftNode.Address(), "peer_count", len(peers), "data_dir", dataDir)
		serverErr <- server.ListenAndServe()
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	parentClosed := make(chan struct{})
	if *watchParent {
		go func() { io.Copy(io.Discard, os.Stdin); close(parentClosed) }()
	}
	select {
	case <-parentClosed:
		slog.Info("supervisor closed input")
	case sig := <-stop:
		slog.Info("shutdown signal received", "signal", sig.String())
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			slog.Error("HTTP server stopped", "error", err)
		}
	}
	if err := raftNode.Stop(); err != nil {
		slog.Error("stop Raft", "error", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		slog.Error("HTTP shutdown", "error", err)
	}
	if err := store.Close(); err != nil {
		slog.Error("close database", "error", err)
	}
}

func loopbackAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func splitOrigins(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var origins []string
	for _, origin := range strings.Split(raw, ",") {
		if value := strings.TrimSpace(origin); value != "" {
			origins = append(origins, value)
		}
	}
	return origins
}

func parsePeers(raw string) (map[string]string, error) {
	peers := make(map[string]string)
	if strings.TrimSpace(raw) == "" {
		return peers, nil
	}
	for _, item := range strings.Split(raw, ",") {
		id, address, ok := strings.Cut(strings.TrimSpace(item), "=")
		if !ok || strings.TrimSpace(id) == "" || strings.TrimSpace(address) == "" {
			return nil, fmt.Errorf("expected id=host:port entry, got %q", item)
		}
		id, address = strings.TrimSpace(id), strings.TrimSpace(address)
		if _, duplicate := peers[id]; duplicate {
			return nil, fmt.Errorf("duplicate peer ID %q", id)
		}
		if _, _, err := net.SplitHostPort(address); err != nil {
			return nil, fmt.Errorf("peer %q has invalid address: %w", id, err)
		}
		peers[id] = address
	}
	return peers, nil
}
