# Learning guide: node process, REST, and CLI

## What it does and why it exists

Milestone 4 makes the local engine usable by independent client processes. The
node owns a persistent store and exposes a bounded HTTP API; the CLI connects
to that API instead of sharing in-process objects.

## Computer science and systems concepts

- **Process boundaries:** CLI and node are independent processes communicating
  over TCP via HTTP and JSON.
- **Concurrency:** `net/http` accepts concurrent requests. The executor
  currently serializes query execution to protect schema and uniqueness checks.
- **Resource limits:** request bodies, headers, read/write times, history, and
  HTTP shutdown are bounded.
- **Operational interfaces:** health, status, query history, events, and
  Prometheus counters report actual local process activity.
- **Graceful shutdown:** the node stops accepting work, drains HTTP handlers,
  then closes the persistent WAL.
- **Local security defaults:** the node binds loopback and only adds CORS
  headers for configured origins. Remote binding requires an explicit flag and
  still has no authentication or TLS.

## Request lifecycle

The CLI serializes a query into JSON and sends it to `POST /query`. The API
limits and decodes the body, calls the executor, records duration/history/event
data, and returns a structured result or error. Other endpoints expose schema,
status, history, events, and metrics without inventing cluster statistics.

## What could go wrong

Large bodies must fail before unbounded allocation. Slow clients must not keep
handlers open indefinitely. Shutdown must close the WAL after requests drain.
Query history contains submitted SQL and may include literal data. The default
loopback bind and absent CORS policy reduce exposure, but this prototype has no
user authentication, TLS, authorization, or rate limiting. A public bind is
unsafe without those controls.

## Tests

API tests exercise query execution, schema inspection, history/events/metrics,
malformed and oversized requests, method checks, CORS, and concurrent clients.
CLI tests exercise REST query submission and tabular output. Node tests check
loopback binding rules. `go test ./...` and `go vet ./...` passed. Race
instrumentation still requires a working 64-bit Windows C compiler.

## Interview questions

1. Why keep the database engine in a separate process from the CLI?
2. How do body limits and server timeouts reduce resource exhaustion?
3. What does graceful shutdown need to flush before process exit?
4. Why is loopback binding useful, and why is it not authentication?
5. Which metrics are meaningful before Raft and replication exist?
