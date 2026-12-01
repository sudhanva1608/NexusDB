# Storage and WAL format

Each database directory contains `nexus.wal`. The current format is a stream
of independently framed records:

```text
+-------------------+-------------------------------+------------------+
| payload length u32 | payload (17 bytes + key/value) | CRC-32 u32       |
| big endian         | sequence, op, lengths, bytes   | IEEE checksum    |
+-------------------+-------------------------------+------------------+
```

The payload starts with an 8-byte sequence number, one-byte operation (`1` for
SET, `2` for DELETE), a 4-byte key length, and a 4-byte value length. Key and
value bytes follow. The maximum payload is 64 MiB. The checksum covers the
payload, not the frame header.

`PersistentStore.Set` and `Delete` serialize mutations, append a record, call
`File.Sync`, and only then update the in-memory index. If an append or sync
fails, the WAL is marked unusable so no later mutation can be placed after an
uncertain partial write. The failed operation is returned as an error.

Recovery accepts a short final header, payload, or checksum as an incomplete
tail and truncates that suffix to the last complete frame. A full frame with
an invalid length, checksum, operation, key/value lengths, or sequence is
reported as corruption. This policy avoids discarding complete records whose
integrity check failed.

The WAL is not compacted yet, has no snapshot support, and uses a single file
for the whole database. Power-loss durability depends on the guarantees of the
filesystem and storage device; the implementation explicitly syncs each WAL
write but has not been validated under hardware failure.
