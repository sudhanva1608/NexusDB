# Learning guide: query processing

## What it does and why it exists

Milestone 3 translates a SQL-like string into validated operations over the
key-value store. The code keeps tokenization, syntax trees, planning, schema
checks, and execution separate so each layer can be reasoned about and tested.

## Pipeline

1. `internal/lexer` turns characters into tokens and records line/column
   locations for errors.
2. `internal/parser` checks grammar and builds `internal/ast` statement and
   expression nodes.
3. `internal/planner` classifies the operation and chooses an explicit access
   path. The current plan uses full scans for reads and filtered mutations.
4. `internal/executor` validates schema/type constraints and executes the plan
   using the storage interface.
5. `Result` returns column names, rows, and affected-row counts.

## Schema and key mapping

Schema metadata is JSON under the reserved `__nexus/schema/` namespace. Rows
are JSON under `__nexus/row/<table>/<encoded-primary-key>`. The encoded primary
key creates a unique storage key, so duplicate inserts are rejected. SELECT
currently scans table keys; the storage layout does not yet mean queries use a
primary-key index lookup.

## Supported syntax and limitations

The parser supports basic CREATE/DROP/SHOW/DESCRIBE, INSERT, SELECT, UPDATE,
DELETE, comparisons, AND/OR, ORDER BY, LIMIT, and COUNT(*). It rejects joins,
transactions, multiple statements, and unknown syntax. Types are INT, FLOAT,
TEXT, BOOLEAN, and NULL values. UPDATE does not allow changing a primary key.

The `Executor` serializes query execution in one process. This ensures a
duplicate-key check and insert do not race inside one executor instance. It is
not a substitute for Raft or cross-process concurrency control. Multi-row
mutations are applied one key at a time and are not atomic as a group; earlier
changes can remain if a later storage operation fails.

## What could go wrong

Incorrect token boundaries can change the meaning of a query. Parser errors
must carry source locations. Schema validation must occur even when a table has
no rows. Malformed persisted JSON must produce an error rather than silently
creating default values. Full scans can become slow as a table grows. JSON
number conversion and the small SQL subset need more boundary tests before
strong compatibility claims are made.

## Tests

Tests cover lexer tokens and source locations, AST construction and syntax
rejection, schema/type checks, CRUD/query behavior, duplicate primary keys,
boolean precedence, ordering, limits, counts, and concurrent inserts through
one executor. Run `go test ./...` and `go vet ./...`. Race detection depends on
a working 64-bit C compiler on Windows.

## Interview questions

1. Why use separate lexer and parser layers?
2. How does OR/AND precedence affect the expression tree?
3. Why is a primary-key storage key different from a query index lookup?
4. Which invariants are enforced by schema validation?
5. What would be required to make a multi-row UPDATE atomic?
