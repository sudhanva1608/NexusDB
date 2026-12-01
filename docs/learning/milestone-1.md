# Learning guide: in-memory key-value state machine

## What it does and why it exists

`internal/storage` implements the smallest useful database state machine:
mapping a key to bytes, replacing values, reading values, deleting keys,
checking existence, and scanning keys by prefix. This gives later WAL replay,
query execution, and replicated commands a deterministic state transition to
target.

## Computer science concepts

- **Data structures:** a Go map provides expected constant-time key lookup.
- **Concurrency:** a reader/writer mutex allows concurrent reads while
  excluding writes and protects map access from data races.
- **Encapsulation:** copying byte slices prevents aliases from bypassing the
  lock and changing stored values.
- **Determinism:** sorted scan output avoids exposing Go map iteration order.
- **State machines:** the API operations are the base transitions that will
  later be replayed from a WAL and applied in the same order by Raft replicas.

## How it works

`Store` owns a map and mutex. `Set` clones caller data before installing it
under the write lock. `Get` uses the read lock and returns a clone. `Delete`
is idempotent and reports whether it removed an existing key. Empty keys are
rejected consistently; an empty byte value is valid and distinguishable from
a missing key using the returned existence flag.

## Interactions and failure modes

The store currently has no disk, network, schema, or query dependencies. A
process crash loses all values. A single mutex is simple but can limit write
throughput. Forgetting to copy values would permit unsynchronized mutation.
The later WAL must persist an operation before acknowledging it, then replay
operations in a deterministic order into this state machine.

## Tests

`store_test.go` checks basic operations, idempotent deletion, missing keys,
empty values, empty-key errors, alias isolation, sorted prefix scans, and
concurrent access. Run `go test ./...` and `go test -race ./...` when Go is
available. These tests do not establish durability or distributed safety.

## Interview questions

1. Why is a reader/writer mutex appropriate here, and when could it hurt?
2. Why must `Get` return a copy of a byte slice?
3. How does an empty stored value differ from a missing key?
4. Why should a replicated state machine return deterministic scan results?
5. What must change before an acknowledged write can survive a process crash?
