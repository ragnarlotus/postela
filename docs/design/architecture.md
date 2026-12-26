# Implementation architecture

This document describes package boundaries, implementation decisions and runtime responsibilities. The [requirements](../requirements/README.md) define the approved contracts; the [implementation plan](implementation-plan.md) records which parts are integrated or pending.

## Contents

- [Repository structure](#repository-structure)
- [Main internal package boundaries](#main-internal-package-boundaries)
- [Mail package boundaries](#mail-package-boundaries)
- [Dependency direction](#dependency-direction)
- [Storage package organization](#storage-package-organization)
- [WebSocket operation dispatch](#websocket-operation-dispatch)
- [WebSocket connection handling](#websocket-connection-handling)
- [WebSocket library evaluation](#websocket-library-evaluation)
- [IMAP library evaluation](#imap-library-evaluation)
- [TOML library](#toml-library)
- [SQLite driver](#sqlite-driver)
- [SQLite backups](#sqlite-backups)
- [SQLite migration versioning](#sqlite-migration-versioning)
- [SQLite Unicode case-insensitive comparisons](#sqlite-unicode-case-insensitive-comparisons)
- [Initial SQLite schema](#initial-sqlite-schema)
- [Client preference inactivity maintenance](#client-preference-inactivity-maintenance)
- [Runtime resource detection and automatic sizing](#runtime-resource-detection-and-automatic-sizing)
- [HTTP transport preparation](#http-transport-preparation)

## Repository structure

Use a single Go module and a single initial executable. The approved target repository layout is:

```text
postela/
├── cmd/
│   └── postela/
│       └── main.go
├── internal/
├── docs/
│   ├── requirements/
│   └── design/
├── config.default.toml
├── .gitignore
├── go.mod
├── go.sum
└── README.md
```

- `cmd/postela/`: executable entry point.
- `internal/`: implementation packages, not intended as public libraries.
- `docs/`: approved functional and technical requirements and implementation-design decisions.
- `config.default.toml`: version-controlled default configuration under RTCA004–RTCA005; deployment-specific `config.toml` is excluded from version control.
- `go.mod`: module definition and dependencies.
- `go.sum`: dependency integrity checksums when required by the module's dependencies.
- `README.md`: repository overview and usage documentation.

Do not introduce a `pkg/` directory: the initial release does not provide public Go libraries. This tree describes the target structure; create packages as their responsibilities are implemented.

Related requirements: RTCA001–RTCA005, RTCA007.

## Main internal package boundaries

Organize the implementation initially by substantial functional responsibilities:

```text
internal/
├── config/
├── server/
├── protocol/
├── resources/
├── session/
├── storage/
├── mail/
└── logging/
```

| Package | Responsibility |
| --- | --- |
| `config` | Load, merge and validate TOML configuration. |
| `server` | HTTP and WebSocket transport, authentication orchestration, operation dispatch/execution, monitoring supervision and service lifecycle. |
| `protocol` | Communication contracts, JSON structures and result codes. |
| `resources` | Process and container resource-ceiling detection. |
| `session` | In-memory session registry, credential ownership, account lifecycle leases, login limiting and presentation context. |
| `storage` | SQLite, migrations, backups and persistence of Postela-owned data. |
| `mail` | IMAP and SMTP operations, monitoring, MIME processing and composition. |
| `logging` | Structured logging, levels and log rotation. |

Avoid generic directories such as `utils/`, `helpers/`, `services/`, `interfaces/` or `models/` by default. Keep functions and data structures with the functional responsibility they serve. These are responsibility boundaries, not instructions to create empty packages or unnecessary abstraction layers.

Related requirements: RTCA003–RTCA005, RTCA009–RTCA043, RTDS, RTRM, RTCD, RTSN.

## Mail package boundaries

The following mail packages establish the target responsibilities. Only packages needed by the implemented operations exist yet:

```text
mail/
├── imap/
├── smtp/
├── mime/
├── folders/
├── messages/
├── search/
├── composition/
└── monitoring/
```

| Package | Responsibility |
| --- | --- |
| `imap` | IMAP connections, authentication, capabilities and command execution. |
| `smtp` | SMTP connections, authentication and submission transactions. |
| `mime` | MIME parsing and construction, encoding, attachments and embedded resources. |
| `folders` | Mailbox hierarchy, counters, quotas, special folders and folder operations. |
| `messages` | Listings, conversations, reading, flags, moves, deletion and spam classification. |
| `search` | Advanced search, criteria, global sorting, result caching and pagination. |
| `composition` | Message validation, draft lifecycle and coordination of sending. |
| `monitoring` | Persistent per-account IMAP monitoring connections, events, reconnection and synchronization. |

Separate mail-server communication from Postela-specific functional behavior. Do not subdivide these packages further by default; organize related responsibilities into files within the same package where sufficient. No additional layers are required solely to enforce this layout.

Related requirements: RTCA009–RTCA012, RTCA023–RTCA025, RTCA043, RTGS011–RTGS028, RTRM, RTCD, RTSN.

## Dependency direction

- `cmd/postela/main.go` owns process initialization and is responsible for connecting dependencies and starting the service; the [implementation plan](implementation-plan.md) records its integration status.
- `server` handles client communications and delegates operation execution.
- `protocol` defines communication contracts without executing business logic.
- `session` manages session state and lifecycle without depending on `server`.
- Mail packages execute mail operations independently of the HTTPS and WebSocket transport.
- `storage` manages persistence without depending on sessions or the server.
- `config` and `logging` provide cross-cutting functionality.

Use direct package dependencies when sufficient. Introduce interfaces only when they provide a concrete benefit; do not impose an interface layer between all packages. Keep dependencies acyclic and preserve the responsibility boundaries above.

Related requirements: RTCA001–RTCA003, RTCA019–RTCA043, RTDS, RTRM, RTCD, RTSN.

## Storage package organization

Keep SQLite persistence in one Go package, `internal/storage`, with related responsibilities organized into files:

```text
storage/
├── database.go
├── migrations.go
├── backups.go
├── accounts.go
├── identities.go
├── contacts.go
├── trusted_senders.go
├── user_preferences.go
└── client_preferences.go
```

Share the database connection pool and support transactions spanning entities without introducing independent repository layers or mandatory interfaces. Keep the structures and functions associated with each persistence responsibility together. There is no mandatory one-to-one relationship between files and SQLite tables.

The listed filenames are an initial organization, subject to justified adjustments during implementation. Do not create empty scaffolding in the design phase.

Related requirements: RTDS001–RTDS041.

## WebSocket operation dispatch

The static registry in `server/operation_dispatch.go` associates each supported operation name with its parameter preparation function, execution classification and need for an on-demand IMAP reservation. Preparation validates locally and binds the handler without performing I/O or side effects. The operation definitions belong to their functional areas.

Use the classification to apply RTCA030–RTCA033:

- **Replaceable queries:** `query_executor.go` retains only the latest pending query per session and operation name. Cancellation of obsolete work does not release its occupied execution resources until it actually returns.
- **Side-effecting operations:** `side_effect_executor.go` performs accepted effects in a bounded per-session FIFO. Pending work may expire while waiting for the preceding operation or an IMAP reservation; an already admitted effect is not canceled by a later request.
- **Mixed read-and-write operations:** the query executor supports a separate synchronous side-effect admission callback. Display cancellation prevents an unstarted obsolete effect but cannot interrupt an admitted effect, which uses the service lifetime context. The handler completes its synchronization and outcome handling within that lifetime.

`imap_operation_slots.go` shares admission and the on-demand IMAP reservation limit between both executors. Local queries retain a separate execution bound and do not consume IMAP reservations. Persistent monitoring is excluded. Each admitted IMAP operation receives a private reservation scope bound to its authenticated session. The `withOperationIMAP` helper refuses unreserved, overlapping or completed work, resolves the configured mailbox server and takes credentials only from that exact valid session. The mail-layer helper owns the authenticated connection; its synchronous callback must use a bounded context for commands, and cancellation closes the transport. Join closure and the response reader before releasing the reservation. A confirmed command result is not replaced by a cleanup failure, and interrupted commands are not retried automatically.

For a mixed operation, close the display phase's connection before starting an effect that needs IMAP. The effect borrows the same reservation through its own service-lifetime context, with its own deadline; display supersession cannot close the effect connection. No operation-wide timeout default is introduced here: concrete handlers must supply their approved bounded contexts.

The admission lock protects queue and reservation transitions, not handlers, network operations or response encoding. When both classes compete for a released slot, alternate their first opportunity while retaining the side-effect FIFO order. Each response is handed off when available, subject only to the technical outbound queue; there is no separate FIFO response queue.

The dispatcher must not contain operation-specific business logic. Concrete handlers are responsible for the approved protocol results, IMAP ownership, safe completion and synchronization.

Organize processing functions by functional area, avoiding both a single oversized file and a separate file for every operation. Do not introduce dynamic function discovery, reflection-based dispatch or plugin registration mechanisms.

Related requirements: RTCA026–RTCA035.

## WebSocket connection handling

Each WebSocket connection has two independent goroutines:

- A reader receives incoming client messages and hands requests to the operation dispatcher.
- A writer consumes the bounded outbound queue and transmits responses, notifications and state updates.

Operations and monitoring mechanisms must submit outgoing application messages through the corresponding outbound queue rather than write directly to the WebSocket. Centralize writes to prevent concurrent application-message writes on the same connection. Preserve per-connection queue isolation and the non-blocking delivery and saturation behavior established in RTCA034.

Both goroutines belong to the lifetime of the WebSocket connection, not the authenticated session. Disconnecting terminates the connection's communication goroutines without automatically invalidating the session. Preserve the outstanding-work, reconnection and state-restoration rules in RTCA035 and RTSN014–RTSN017.

Related requirements: RTCA019–RTCA020, RTCA027, RTCA030–RTCA035, RTSN007–RTSN009, RTSN014–RTSN017.

## WebSocket library evaluation

Use the pinned `github.com/coder/websocket` v1.8.16 library for HTTP upgrade, context-aware text I/O, concurrent reader/writer, per-message read limits and the approved close codes (1009, 1011 and 4001–4003). Its module requires Go 1.26 and no external dependencies. Linux and FreeBSD cross-compilation and simulated transport tests established compatibility.

Its Origin matcher does not replace the exact scheme/host/effective-port and trusted-proxy checks. After Postela validates HTTPS, Origin and credentials, the upgrade disables the redundant library Origin matcher and compression. Malformed WebSocket framing retains the library's handshake rejection.

The library's Close handshake has fixed internal five-second write and receive timeouts. Do not rely on it alone to enforce the service shutdown deadline. Session retention, queue policy, reconnect state and derived message-size limits are application responsibilities.

### Attachment and message delivery

- Reserve the registry attachment before upgrade; cancel the reservation on failed upgrade and confirm it only after successful upgrade. Rejected authentication or reservation uses a minimal HTTP 403; failed confirmation closes with 4001.
- Derive the RTCD029 read limit from the resolved composition message-size limit using checked integer arithmetic before confirmation. Reject unresolved or unrepresentable limits before upgrade. Oversized messages close with 1009.
- The active transport index accepts only the current confirmed attachment and addresses outgoing messages by its exact generation. A stale completion cannot send to a replacement connection.
- Initial capability state and one-time retained login preference diagnostics enter the same bounded outbound queue as other application messages. Failed upgrades preserve diagnostics; session removal discards them. Do not replay old diagnostics on reconnect.
- Outbound saturation attempts 1011 before cancellation of active library I/O; delivery of the close frame to an unresponsive peer remains best effort. Both I/O workers finish before attachment cleanup.

### Session and monitoring ownership

The HTTP service owns the registry, account lifecycle coordinator, monitor supervisor, active transport index, shared IMAP reservations, both operation executors and the static dispatcher. Construction requires resolved runtime policy, a separate resolved local-query execution bound, static operation definitions and monitoring callbacks; it performs no network I/O. The transport dispatches parsed requests into the owning executor by classification. Detaching an exact attachment notifies both executors. The transport runner stops both operation admissions together and drains them under the service shutdown deadline before closing WebSockets and cancelling workers.

- The registry stores token digests and in-memory credentials; transport and protocol binding, admission limits and attachment generation are immutable for the session.
- Use exact resolved account email as the key for lifecycle coordination, independent of the protocol-specific IMAP/SMTP username. Serialize final admission and monitoring ownership transitions under account lifecycle leases, without holding the registry state lock during database I/O. Do not wait under a lease for recovery or draining work that needs the same lease.
- The initial and disconnected retention windows are derived from the approved effective reconnect policy (RTCA020), using the delegated fixed 1,000 ms safety margin. Registration and detachment schedule a single per-session deadline timer; successful attachment or invalidation cancels it. The expiry callback takes the account lease and removes only the currently expired session.
- Independently authenticate each session. `mail/monitoring` owns at most one operational persistent connection per account; ownership is a session ID, not another password copy. Transfer ownership to a remaining valid session and retire the monitor after its final valid session ends.
- Explicit logout is a dedicated immediate lifecycle operation (RTCA021), outside the bounded mail-effect FIFO. Atomically revoke only the exact established attachment from the registry; the secure token and password are no longer usable even if an account lease is busy. Suppress further ordinary messages on that queue. Reconcile monitoring ownership under the account lease, then atomically append the successful logout response to that same attachment's bounded queue and seal it for graceful closure with 4001. Track cleanup and response handoff in the service operation drain. If the transport fails or the queue is full, retain the established close policy and do not claim the client received a confirmation.
- The service-lifetime supervisor waits for the exact client's `Done` channel, reuses the bounded recovery procedure and replaces only the exact retired client. Login waits for an existing recovery outside the account lease. Recovery exhaustion revokes only the affected account's sessions and signals 4002 on their still-active attachments.
- Cache authenticated advertised capabilities with the account monitor. Independent successful authentications and successful recovery refresh the snapshot; retirement releases it. Project the effective client-facing capability state at attachment and after relevant changes without mutating saved preferences.
- Presentation context and pending-update revision markers belong to the authenticated session, not an attachment. Replace context flags atomically through the exact current attachment, and clear pending markers only after matching delivery. Do not persist or replay notification history.

### HTTP admission and shutdown

- The HTTP admission gate rejects new logins and WebSocket requests with minimal HTTP 503 during shutdown, disables readiness and tracks admitted login handlers through cleanup. Liveness remains independent.
- Stop admission and drain accepted operations and logins under one configured RTCA040 deadline. Operation completion includes response handoff. Standard `net/http` shutdown drains ordinary HTTP handling. The transport index then seals each active WebSocket's bounded outbound queue. Its sole writer finishes the finite FIFO of accepted messages, including any write in progress, before attempting close code 4003. Readers keep processing control frames but no longer dispatch application messages once sealed. This confirms completion of transport writes, not application-level acknowledgement by the client.
- Immediate terminal closure (such as queue saturation, revocation or transport loss) does not drain queued messages and retains the first terminal reason. It can interrupt an unfinished graceful drain. Track upgrades and hijacked transports through registry detach.
- At an exhausted deadline, terminate any unfinished drain and abort the underlying transports, including underlying TCP for TLS and late hijacks; do not extend the budget by waiting for the library close handshake.
- Cancel maintenance and recovery workers and join them before terminal session and monitor finalization. Stop expiry timers and join their in-flight callbacks; the independent IP limiter prunes stale entries every ten minutes, not by scanning session expiry.
- Finalization revokes all remaining sessions and concurrently closes retired independent monitor connections. If a drain or join fails, do not release shared resources as if shutdown had completed. The executable must handle unsuccessful graceful shutdown and terminate at the deadline.

## IMAP library evaluation

Historical selection and validation evidence (2026-11-14): `github.com/kiliant/go-imap` v1.3.1 was selected for practical evaluation after comparing the available Go IMAP clients. The decisive requirement was support for NOTIFY PERSONAL, CONDSTORE and unsolicited STATUS and LIST responses for non-selected mailboxes. At that time, emersion/go-imap v1 lacked the necessary support; the evaluated v2 release and development branch had incomplete support, and the alternative CaffeinatedTech fork offered no identified advantage. These are historical evaluation findings, not assertions about later library releases.

The isolated test project at `/root/postela-imap-test` used Go 1.24.4 on the existing test LXC and the actual Dovecot server. Successful observed results included STARTTLS authentication, enabling CONDSTORE, subscribing with NOTIFY PERSONAL, new-message notifications, read-state changes, moves across folders, folder creation and subscription, rename with OLDNAME, and deletion. The test received asynchronous updates without SELECT or IDLE. STATUS field presence was exposed through the Values map; absent fields must not be interpreted as genuine zero values. LIST notifications are interpreted under the approved folder-change requirements, not assumed individually to prove creation.

The selected implementation dependency retains `github.com/kiliant/go-imap` v1.3.1 import paths, but uses the approved Postela fork pinned in `go.mod`:

```go
replace github.com/kiliant/go-imap v1.3.1 => github.com/ragnarlotus/go-imap v0.0.0-20261216073801-3d75bf6b1bf9
```

Source inspection established three limitations of the upstream baseline for a persistent monitor: a nonpositive read timeout selects the 30-minute default, reader termination is private and dialer/keepalive configuration is not exposed. The narrow fork adds `Options.DisableReadTimeout`, `Client.Done` and `Options.Dialer` without changing ordinary connection defaults.

Use the timeout opt-out and an enabled TCP keepalive configuration only for the dedicated monitor. Authenticate and establish the mandatory CONDSTORE/NOTIFY subscription under a bounded setup context, then transfer ownership to the monitor. Treat rejected monitoring credentials as a monitoring failure rather than an independent login rejection.

The historical Dovecot evaluation established feasibility; the pinned upstream and fork compatibility tests, simulated wire exchanges and FreeBSD cross-compilation do not establish full production interoperability. Validate the remaining IMAP behaviors as they are implemented, and reassess the library if a limitation cannot be addressed without relaxing the approved requirements.

Related requirements: RTSN001–RTSN006, RTSN011–RTSN013, RTRM001, RTRM006, RTCA043.

## TOML library

Use `github.com/BurntSushi/toml` v1.6.0 for TOML decoding and unknown-key identification. Postela owns key-level merging and effective configuration validation. Related requirements: RTCA004–RTCA007.

## SQLite driver

Use `modernc.org/sqlite` v1.64.0 and Go's standard `database/sql` connection pool. Avoid CGO and a C compiler requirement.

Initialize each connection with foreign-key enforcement and busy handling and verify WAL mode. The compatibility tests cover physical connections, and FreeBSD amd64 cross-compilation succeeded; native FreeBSD runtime validation is distinct. The dependency sets the module minimum Go version to 1.26.0.

Related requirements: RTDS001–RTDS005.

## SQLite backups

Use SQLite's `VACUUM INTO` for consistent snapshots of the live database, including committed WAL changes, without copying the main file directly. Publish a completed, synchronized snapshot without overwriting an existing backup.

Use the approved UTC filenames and independent `automatic_directory` and `pre_migration_directory` settings. Automatic retention applies only to automatic backups. Pre-migration copies need no marker files and remain available after failures or restarts; remove only the exact copy associated with a successfully committed migration batch. A cleanup failure must be reported without misrepresenting the committed schema.

The service runtime receives the exact initialized backup manager used during startup migrations. Start the scheduler using the configured `interval_hours` (default 24), reject invalid or overflowing intervals before serving and schedule the first backup after one interval. The scheduler shares the database pool. Cancel and join this worker alongside the independent IP and client-preference maintenance workers before successful shutdown finalization. Do not dispose of shared resources after an unsuccessful drain as if shutdown had completed.

All schema tables must use explicit persistent identifiers rather than relying on implicit rowids (`VACUUM` may change implicit rowids).

Related requirements: RTDS021–RTDS031.

## SQLite migration versioning

Use SQLite's `PRAGMA user_version` as the persistent application schema version. Version zero denotes an initial schema with no applied migrations. Assign consecutive positive integer versions to migrations in application order; the stored version identifies the last successfully applied migration. Update `user_version` in the same transaction as the corresponding schema changes. Do not introduce a separate migration history table or external migration dependency for version tracking. Related requirements: RTDS019–RTDS024.

Apply the entire pending migration batch within one SQLite transaction, including all version updates. Create the required pre-migration snapshot before opening the transaction. Execute only transaction-compatible migration SQL; address any future exception explicitly before introducing it. On failure, roll back where possible, retain the exact recovery snapshot, log the failure and abort startup. After successful commit, delete only that batch's snapshot; cleanup errors do not invalidate the committed schema. Refuse newer or invalid schema versions without attempting migration. Invoke migrations during exclusive startup, before accepting requests or starting scheduled backups. Related requirements: RTDS019–RTDS028.

## SQLite Unicode case-insensitive comparisons

Register the custom `UNICODE_NOCASE` collation with `modernc.org/sqlite` before opening any database connections. Implement consistent equality and ordering using the Go standard library's Unicode simple case-folding equivalence classes. Preserve original stored values, accents and other diacritics; do not transliterate names or addresses.

Use the collation for the case-insensitive comparisons required by RTDS011, RTDS014 and RTDS015. It does not implement locale-specific sorting or change the case-sensitive client identifiers and preference keys. External SQLite tools need the same collation for operations that rely on its indexes.

Any future change to collation semantics (including a Unicode table update that changes equivalence or ordering) requires evaluating existing index compatibility and rebuilding affected indexes as needed. SQLite LIKE does not inherit custom collation semantics; case-insensitive substring search must be implemented consistently when contact retrieval is developed.

## Initial SQLite schema

Migration 1 creates the eight approved application tables: `accounts`, `sender_identities`, `contacts`, `contact_emails`, `contact_phones`, `trusted_senders`, `user_preferences` and `client_preferences`. Store timestamps as integer Unix milliseconds (UTC).

Use explicit numeric primary keys for entities and composite keys for contact children and client preferences. Use the approved Unicode collation for contact names, contact email comparison and trusted-sender addresses; the original values are preserved. Account email uniqueness uses the exact stored account identifier; client identifiers remain case-sensitive.

Enforce account ownership with cascading foreign keys, at most one default sender identity with a partial unique index, per-owner uniqueness and JSON object checks for both preference stores. Index sender identities by account and client login timestamps for rotation and maintenance.

Transactional application operations must still enforce at least one default identity and at least one email per contact, account scoping, input validation and configurable limits. Related requirements: RTDS005–RTDS018 and RTDS032–RTDS041.

## Client preference inactivity maintenance

The RTDS040 maintenance pass reads candidate account IDs and their exact resolved email addresses without deleting anything.

For each candidate, acquire the same email-keyed account lifecycle lease used for login and account deletion, obtain valid session client IDs (including sessions awaiting initial attachment or reconnection), and hold the lease through the scoped SQLite deletion. The statement rechecks the exact account ID/email, strict inactivity cutoff and protected client IDs; a stale candidate after deletion and numeric ID reuse cannot affect another account.

Release each lease before processing another account. Independent deletion failures are reported without preventing cleanup of other accounts, and cancellation stops the pass.

The service starts a separate daily cleanup worker as part of runtime maintenance, using a fixed 24-hour cadence from service startup (first pass after one interval). The administrator's existing `inactivity_retention_days` setting is an elapsed duration of 24 hours per day, with default 30. Reject values that cannot fit a Go duration. Each tick computes the cutoff at execution time in UTC, logs failure or completion, and continues at the next tick without stopping the service.

Shutdown cancels and joins the daily worker and independent IP pruning worker before session finalization or database disposal. No periodic session scan, external scheduler or new TOML setting is introduced.

## Runtime resource detection and automatic sizing

RTCA007 separates two concerns: detect the process's observable resource ceilings at startup; derive sizing policy from reproducible measurements under load, including per-session cost, operation concurrency, queued payloads, UID caches and MIME processing.

The resource snapshot is independent of configuration resolution and does not change any limits. Record memory ceilings, logical CPUs, fractional CPU capacity, GOMAXPROCS, descriptor limits, address-space limits and detection warnings. These are upper bounds, not reserved capacity or current free memory.

- **Linux:** MemTotal and cgroup membership/mount information, v2 memory.max and cpu.max across visible ancestors, v1 hierarchical_memory_limit and CPU quota/period, plus process affinity and soft rlimits.
- **FreeBSD:** hw.physmem, the runtime's CPU affinity count, soft rlimits and read-only applicable RCTL rules where accessible (numeric `rctl -ln process:PID`).

Shared cgroup or RCTL budgets may also be used by other processes. Hidden ancestors, inaccessible limits and unsupported environments must not be interpreted as unlimited; warnings must be considered before later sizing. Do not equate GOMAXPROCS with CPU quota or address-space limit with resident memory. Native FreeBSD/Jail and actual LXC verification remain separate from fixture tests and cross-compilation.

The executable detects and logs this snapshot after configuration validation and before database initialization, with structured numeric ceilings, JSON null for unobserved finite limits, and individual WARN diagnostics. This is diagnostic only: incomplete detection does not itself fail startup, and no automatic values are resolved.

Derive the complete automatic sizing policy from the dependent functionalities and performance tests; do not introduce new TOML settings or unvalidated formulas.

## HTTP transport preparation

Under RTCA039 and RTCA042, construct the standard HTTP server with its actual router and configured listen address before opening a listener.

- If direct TLS is enabled, load and validate the configured certificate/private-key pair with `tls.LoadX509KeyPair` at preparation time; ServeTLS can use the preloaded TLSConfig.Certificates. The configured file paths are passed as supplied (relative paths are relative to the process working directory). In reverse-proxy mode, do not read certificate files. Preparation performs no network I/O and uses the Go TLS defaults.
- Enforce the RTCA042 plaintext policy before the router: loopback or a configured trusted proxy IP/CIDR is required when the request does not use actual TLS. Other peers receive empty HTTP 403, including on health routes. Forwarded headers never grant this access, and direct TLS bypasses only this transport allowlist, not endpoint security. This is HTTP-layer rejection, not a TCP firewall.
- Apply the administrator-configured ReadHeaderTimeout, ReadTimeout and IdleTimeout, initially 5, 10 and 60 seconds respectively. These bound HTTP reception and idle keep-alive, not IMAP operations or established WebSocket messages. WriteTimeout remains unset.

The service prepares its real router and binds the configured TCP listener before dispatching requests. The bound transport runner starts required session maintenance before serving HTTP or direct TLS, owns listener cleanup, and invokes the service shutdown procedure on an independent intentional stop signal or unexpected serving failure.

Keep the stop context separate from the service worker lifetime to preserve operation-drain ordering and the single shutdown budget. Startup failures release the bound listener without dispatching requests; an unexpected serving failure remains an error even if cleanup succeeds. A prepared server is not permission to accept live traffic before startup requirements are satisfied.
