# How the table explorer edits a replicated row

Studio lists the persisted schema and requests a page from `POST /records`.
The executor opens the same term-bound view used for SQL. It scans the table's
sorted storage keys and decodes rows until it has the requested number of
matches and evidence of a further match. Returning the last displayed key as
a cursor lets the next page start strictly after it, even if that row has
since been deleted. The current in-memory index still sorts the table's keys
on each call. A selective search can visit the whole table.

The form sends field values as strings or null. Go parses them against the
stored schema. Keeping numbers as strings in the browser preserves adjacent
64-bit IDs above JavaScript's safe integer range. An insert uses the SQL
executor's existing type and primary-key checks. Updates and deletes look up
one stored row by its opaque identifier.

Each row carries a SHA-256 digest of its stored bytes. When a client saves,
the executor checks the digest while it holds the local statement lock. The
Raft proposal also checks the term used for validation. An intervening edit
that leaves different bytes causes a conflict. An edit that restores exactly
the original bytes has the original digest. This scheme detects current
content differences and does not provide a revision history.

The executor tests cover stale writes from concurrent editors, WAL reopen,
empty text primary keys and cursor continuation after deletion. The browser
test also changes a record through SQL while its form is open and checks
that submitting the stale form preserves the SQL writer's value.

**Interview exercise.** Why would a content check in a browser be insufficient?
Trace the race between checking a record and submitting an update. Explain
the separate roles of the executor lock, expected Raft term and majority commit.
