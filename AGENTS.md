# Repository development rules

- Follow the staged implementation roadmap recorded in `DEVELOPMENT.md`.
- Keep the database engine independent of existing database products.
- Keep consensus logic implemented in this repository; do not add a Raft
  library as the primary consensus implementation.
- Never report planned functionality as implemented. Update README and
  documentation when milestone status changes.
- Mutations must be tested for correctness, persistence/recovery as applicable,
  concurrency, and failure behavior before claiming guarantees.
- Run Go tests and race checks when the toolchain is available; report the
  exact commands and results.
- Keep administrative APIs local by default and never add unrestricted shell
  or Docker socket access to a public endpoint.
- Record milestone decisions, validation, and unresolved issues in
  `DEVELOPMENT.md`.
