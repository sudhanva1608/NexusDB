# Snapshots and log compaction

A snapshot captures the live key/value pairs at an applied Raft index. Its
index and term identify the committed prefix it replaces. The bytes are a
valid database WAL in sorted key order. A SHA-256 checksum covers both the
boundary and the image. The node captures the image under its apply lock.

The node publishes the snapshot by rename, replaces the retained Raft suffix,
then restores the compact WAL and records the applied index. A restart between
these writes reconciles the boundary term and replays an unfinished install.
A follower missing the retained prefix receives the image over AppendEntries
before it receives subsequent entries. The leader counts a successful install
only up to the snapshot index.

Run with `-snapshot-every 128` (default) or zero to disable automatic capture.
Space scales with live data plus the retained suffix. Temporary replacements
need additional disk space, and uncommitted proposals can grow during quorum
loss. Capture and transfer currently require memory for the whole snapshot.

Interview exercise: why can a follower discard its old suffix when the term
at the installed boundary differs? Inspect TestOfflineFollowerInstallsSnapshotAndSuffix
and TestRecoverInterruptedSnapshotInstall for network and restart examples.
