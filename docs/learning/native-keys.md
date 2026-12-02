# Native keys and leadership changes

Follow a value from the **Set value** button in Studio through `POST /kv`,
`Executor.ExecuteNative`, the replicated store, and the Raft apply callback.
The CLI uses the same endpoint. The executor prepends `__nexus/kv/` so
clients can choose arbitrary text keys without colliding with table schemas
or rows. During recovery, ordinary WAL and snapshot replay restore all three
namespaces.

Every native operation first commits a barrier in the current leadership
term. The executor serializes local client statements. Each resulting write
checks its expected term under the same lock as its Raft append. Before
returning a successful result, the executor verifies that the original term
still holds. Without these checks a scan might span two leaders' updates,
or an old uniqueness check might authorize a write after re-election.

Try a prefix scan, insert another matching key, then request the next page.
The exclusive cursor skips previously returned keys. Between the requests
a newly inserted key that sorts before the cursor will be missed. Each page
is a separate read. This matters for incremental tooling and exports.

The executor tests cover concurrent inserts, WAL reopen, deletion, sorted
paging and namespace isolation. Raft integration tests exercise unavailable
majorities and higher terms with real TCP peers. The browser test commits a
unique key, reads it back from the list, confirms deletion and checks its
absence through the API.

**Interview exercise.** A leader validates an INSERT, loses leadership, and
wins another election before it appends the row. Why is checking only its
current role insufficient? Identify the two checks that keep the old
validation from producing an acknowledged write.
