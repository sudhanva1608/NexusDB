# Learning guide: durable storage and write-ahead logging

## What it does and why it exists

`internal/wal` appends mutations to disk, while `PersistentStore` rebuilds the
in-memory index by replaying the log on startup. The WAL makes acknowledged
local writes survive supported process crashes without relying on an existing
database engine.

## Computer science concepts

- **Write-ahead logging:** record the operation durably before changing the
  state machine or acknowledging the caller.
- **Binary serialization:** fixed-width big-endian integers make record layout
  explicit and portable.
- **Checksums:** CRC-32 detects accidental damage to complete records.
- **Crash recovery:** replay reconstructs state; incomplete final frames are
  removed while complete corrupt records stop startup with an error.
- **Monotonic sequence numbers:** recovery checks that records are contiguous
  and ordered.
- **Failure atomicity:** after an I/O error, the writer is poisoned so another
  append cannot follow a potentially partial record.

## How it interacts with the engine

`OpenPersistent(dir)` opens `nexus.wal`, recovers entries, then applies each
entry to a fresh `Store`. Every mutation is serialized by `PersistentStore`,
appended and synced by `wal.Log`, and applied to the map only after the WAL
reports success. Reads use the in-memory index. `Close` syncs and closes the
file.

## What could go wrong

An incorrect length can cause unsafe allocation or slicing; the implementation
checks the frame bound and key/value lengths before use. A torn write at the
end is recoverable, while a complete checksum failure is explicit corruption.
A disk can report sync success while hardware or filesystem behavior still
violates expectations; power-loss guarantees have not been experimentally
verified. The log grows without bound until snapshotting and compaction exist.

## Tests

The WAL tests cover append/replay, contiguous sequence assignment, incomplete
tail truncation, checksum corruption, and closed-log behavior. Persistent store
tests cover state and deletes across reopen. `go test ./...` and `go vet ./...`
passed for this milestone. The Windows race build remains unavailable because
the installed C compiler lacks 64-bit support.

## Interview questions

1. Why is the WAL record synced before the index changes?
2. Why truncate an incomplete tail but reject a complete frame with a bad
   checksum?
3. Why poison a log after a failed append or sync?
4. How would snapshots and compaction reduce recovery time and disk usage?
5. What does a successful `fsync` guarantee, and what does it not guarantee?
