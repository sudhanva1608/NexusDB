package main

import (
	"context"
	"errors"
	"flag"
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
	"github.com/nexusdb/nexusdb/internal/storage"
)

func main() {
	var nodeID, listen, dataDir, corsOrigins string
	var allowRemote bool
	flag.StringVar(&nodeID, "id", "node1", "node identifier")
	flag.StringVar(&listen, "listen", "127.0.0.1:8080", "HTTP listen address")
	flag.StringVar(&dataDir, "data-dir", "./data/node1", "persistent data directory")
	flag.StringVar(&corsOrigins, "cors-origins", "", "comma-separated allowed browser origins")
	flag.BoolVar(&allowRemote, "allow-remote", false, "allow a non-loopback listen address (no authentication is configured)")
	flag.Parse()
	if !allowRemote && !loopbackAddress(listen) {
		slog.Error("refusing non-loopback listen address without --allow-remote", "listen", listen)
		os.Exit(2)
	}
	store, err := storage.OpenPersistent(dataDir)
	if err != nil {
		slog.Error("open database", "error", err)
		os.Exit(1)
	}
	engine := executor.New(store)
	origins := splitOrigins(corsOrigins)
	service := api.New(engine, api.Options{NodeID: nodeID, ListenAddress: listen, DataDir: dataDir, AllowedOrigins: origins})
	server := service.HTTPServer()
	serverErr := make(chan error, 1)
	go func() {
		slog.Info("NexusDB node listening", "node_id", nodeID, "address", listen, "data_dir", dataDir)
		serverErr <- server.ListenAndServe()
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case sig := <-stop:
		slog.Info("shutdown signal received", "signal", sig.String())
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			slog.Error("HTTP server stopped", "error", err)
		}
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
