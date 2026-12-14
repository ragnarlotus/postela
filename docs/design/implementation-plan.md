# Implementation plan

## Development sequence

The approved initial implementation sequence follows technical dependencies:

| Phase | Scope |
| --- | --- |
| 01 | Project initialization, configuration and logging. |
| 02 | SQLite, migrations and persistence. |
| 03 | IMAP connections and authentication. |
| 04 | Session management and HTTPS server. |
| 05 | WebSocket, protocol and operation dispatch. |
| 06 | IMAP monitoring and synchronization. |
| 07 | Folders, special folders and quota. |
| 08 | Message listings, conversations and caches. |
| 09 | Message reading, MIME and attachment downloads. |
| 10 | Message and conversation management. |
| 11 | Advanced searches. |
| 12 | Preferences, identities, contacts and trusted senders. |
| 13 | Composition, drafts and SMTP delivery. |
| 14 | Integration, concurrency, performance and security testing. |
| 15 | Packaging, distribution and deployment documentation. |

Perform the relevant unit and integration tests during development of each feature. Phase 14 is for system-wide backend validation, not a postponement of all testing until the end.

This sequence establishes the general development order, not rigid boundaries preventing dependent functionality from being implemented together.

The approved functional and technical requirements and [architecture design](./architecture.md) govern each phase. Phase 01 is complete for the approved initial scope. Phase 02 is active. The module and approved default configuration are the first increment; initial typed configuration loading and key-level merging have been added with unit tests. The initial loader passed GitHub Actions (commit 7488a54). Semantic configuration validation passed GitHub Actions (commit 52a350a). JSON logging and size-based rotation passed GitHub Actions (commit 0e1b1ef). Initial configuration and logging integration in the executable has been implemented with tests. This increment passed GitHub Actions (commit 2af006e). Implementation-dependent defaults, automatic sizing and later runtime resource initialization remain deferred until the corresponding functionality is implemented and tested. No server is listening yet.

## Continuous integration

Use GitHub Actions to run `go test ./...` and `go vet ./...` on pushes and pull requests. Use Go 1.27.5 initially for development and CI, updating to newer compatible stable releases. The module's minimum Go directive is independent of the selected CI toolchain. Verify actual CI results before treating an increment as tested.

Phase 02: SQLite driver `modernc.org/sqlite` v1.64.0 was validated by GitHub Actions (run 49289187077) with Go 1.27.5, CGO disabled, and FreeBSD amd64 cross-compilation. The dependency and compatibility test are incorporated; the driver incorporation passed GitHub Actions (commit df78c91). Connection pool initialization, WAL and per-connection pragmas passed GitHub Actions (commit 67c79dd). Consistent SQLite backups, retention and the scheduled-backup loop passed GitHub Actions (commit cfd4044). Separate automatic and pre-migration directories and revised retention have been implemented with tests. The revised backup policy passed GitHub Actions (commit 4b6a6e3, run 49296023114). The transactional migration engine and its post-commit backup cleanup are implemented with tests. The transactional migration engine passed GitHub Actions (commit 39b23e7, run 49301607308). The approved Unicode case-insensitive SQLite collation is implemented with tests for Unicode comparisons, connection availability and backup compatibility. The Unicode collation passed GitHub Actions (commit 2c17bde, run 49303842964). Migration 1 implements the eight application tables, constraints and indexes with integration tests. The initial schema passed GitHub Actions (commit 717fb30, run 49304673097). The executable now initializes the SQLite pool and backup directories, applies pending migrations before continuing, rejects incompatible schemas, and closes the pool on exit. Startup integration tests are implemented. Startup integration passed GitHub Actions (commit 4e02a67, run 49305089912). Offline backup restoration and migration failure recovery are documented in [database-recovery.md](../database-recovery.md). Recovery documentation commit ef84f18 passed GitHub Actions (run 49305836562). Account persistence now implements atomic first-login registration with an initial default identity, subsequent login metadata updates, existing client login timestamp updates and transactional account deletion. The authentication layer supplies the initial identity display name and authenticated email; coordination with sessions and authentication is deferred to their respective phases. Account persistence passed GitHub Actions (commit b070350, run 49306308003). Sender identity persistence implements account-scoped retrieval, creation, partial updates, deletion and atomic default replacement, with explicit missing-identity and default-required errors. Parameter validation and cross-session notifications remain responsibilities of the future operation layer. Sender identity persistence passed GitHub Actions (commit 24ea426, run 49308423734). Contact persistence implements scoped retrieval, Unicode case-insensitive substring search, creation, partial updates, child collection replacement, per-contact deduplication and cascading deletion. Storage enforces nonempty email collections and leaves full syntax validation to the operation/import layer. Search preserves diacritic distinctions; transliteration is not part of this increment. Contact CRUD passed GitHub Actions (commit 9190a45, run 49313914711). Per-contact import persistence now atomically creates or merges validated contacts using account-scoped Unicode name equality, preserves identifiers and omitted metadata, combines child collections and appends distinct notes with a blank line. vCard parsing, validation, skipped-entry reporting and export remain responsibilities of the future operation layer. Contact import merging passed GitHub Actions (commit b9ce69b, run 49315264205). Trusted-sender persistence implements account-scoped retrieval, insertion and deletion, resolves matching contact names from current address-book data, and rejects duplicate addresses through the existing Unicode collation. Full address validation and the remote-content trust policy remain responsibilities of the operation and message-reading layers. CI validation of trusted-sender persistence, preference persistence and scheduled-backup lifecycle integration remain pending.
