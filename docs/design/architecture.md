# Implementation architecture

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

Do not introduce a `pkg/` directory: the initial release does not provide public Go libraries. This tree records the target structure, not an instruction to create application code or empty scaffolding during design.

Related requirements: RTCA001–RTCA005, RTCA007.

## Main internal package boundaries

Organize the implementation initially by substantial functional responsibilities:

```text
internal/
├── config/
├── server/
├── protocol/
├── session/
├── storage/
├── mail/
└── logging/
```

| Package | Responsibility |
| --- | --- |
| `config` | Load, merge and validate TOML configuration. |
| `server` | HTTPS and WebSocket server, endpoints and service lifecycle. |
| `protocol` | Communication contracts, JSON structures and result codes. |
| `session` | Authentication, in-memory credentials, sessions, queues and concurrency. |
| `storage` | SQLite, migrations, backups and persistence of Postela-owned data. |
| `mail` | IMAP and SMTP operations, monitoring, MIME processing and composition. |
| `logging` | Structured logging, levels and log rotation. |

Avoid generic directories such as `utils/`, `helpers/`, `services/`, `interfaces/` or `models/` by default. Keep functions and data structures with the functional responsibility they serve. These are responsibility boundaries, not instructions to create empty packages or unnecessary abstraction layers.

Related requirements: RTCA003–RTCA005, RTCA009–RTCA043, RTDS, RTRM, RTCD, RTSN.

## Mail package boundaries

Organize mail responsibilities as follows:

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

- `cmd/postela/main.go` initializes components, connects their dependencies and starts the service.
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

Maintain a static registry of supported WebSocket operations in the `server` package. Each entry associates the protocol operation name with its processing function and execution classification: replaceable query, side-effecting operation, or mixed read-and-write operation.

Use this classification to apply the session concurrency, queueing and supersession rules in RTCA030–RTCA033. The dispatch mechanism must not contain operation-specific business logic. Mixed operations retain the distinction between supersedable display results and side effects that have already started.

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

Select `github.com/coder/websocket` v1.8.16 for WebSocket transport, following the approved conditional selection and successful CI evaluation. The inspected v1.8.16 API and source provide HTTP upgrade, context-aware text I/O, concurrent reader/writer, configurable per-message read limits with automatic 1009 closure, and private close codes 4001–4003 plus 1011. Its go.mod declares Go 1.26 and no required dependencies. Its OriginPatterns supports scheme and host matching, but does not replace Postela's exact approved Origin and trusted-proxy checks or pre-upgrade session authentication. Its Close handshake has fixed internal five-second write and receive timeouts; the service's overall shutdown deadline and forceful termination require explicit integration and tests. Session retention, queue policy, reconnect state and derived size limits remain application responsibilities. No claim is made that the library alone implements those requirements.

GitHub Actions run 49952518245 (commit 95a8ee7) resolved v1.8.16 as the latest stable module on 2026-12-17. All transport tests, existing tests, static analysis, CGO-disabled Linux compilation and FreeBSD amd64 cross-compilation passed without changing other modules or the Go 1.26.0 minimum. Pin this version and the checksums reported by Go. Replace temporary latest-version resolution with repeatable tests of the pinned module. The dependency is now directly imported by the authenticated handshake primitive. Exact Postela HTTPS and Origin validation precedes credential extraction and registry reservation, so Accept disables only its redundant Origin matcher. Compression is disabled. Authentication/slot rejection returns a minimal HTTP 403 before upgrade without exposing credential or session details; malformed WebSocket framing retains the library's HTTP handshake rejection. A failed upgrade cancels the reservation; a failed post-upgrade confirmation closes with 4001. The upgrade now derives and applies the RTCD029 per-message read limit using exact checked integer arithmetic from the resolved composition.max_message_size, before confirming the attachment. No new configuration is introduced. Unresolved or unrepresentable limits fail before upgrade. The library rejects oversized messages with 1009. The HTTP WebSocket handler now owns confirmed attachment cleanup and uses the resolved SessionRetention budget on detach, without revoking a disconnected session or relying on the HTTP request context. It requires a connection runner, which must stop connection-scoped work before returning. The standalone connection I/O runner now uses two goroutines and the bounded per-attachment outbound queue. It hands received messages to a prompt dispatch callback and serializes outgoing text messages. Saturation attempts 1011 before cancelling active library I/O, since cancellation closes the underlying transport; delivery remains best effort to an unresponsive peer. Both workers terminate before attachment cleanup. A service-owned active transport index now connects the handler to the I/O runner, checks the exact registry attachment before publishing, and routes outgoing messages by attachment generation. Targeted definitive closure signals the current connection without blocking on socket I/O. The active transport index supplies the monitor supervisor's 4002 revocation callback for previously invalidated session IDs. Integration tests connect the actual recovery supervisor with authenticated sockets and an independent account, using simulated IMAP failure. A disconnected revoked session receives no transport action. Initial login preference diagnostics are retained in the session entry before token delivery, independently of HTTP response contents. A confirmed current attachment can take them once, with failed upgrades preserving them and session removal discarding them. The established connection runner consumes the initial diagnostics and submits the approved page-size-unavailable and special-folder-unavailable warnings through the ordinary bounded outbound queue before starting I/O. They are not replayed after reconnection. The same RTCA034 saturation policy applies even during startup (a capacity of one cannot hold both initial warnings simultaneously). The HTTP service assembly now creates one shared session registry, account lifecycle, monitoring owner map, protection limiter, supervisor, WebSocket connection index and router. It requires explicitly resolved runtime policy and service callbacks, performs no network I/O during construction and connects monitoring revocation to the transport index. The HTTP service now provides a cancellable periodic session maintenance worker with an explicitly supplied positive cadence. It prunes authentication histories and expires retained sessions under account lifecycle coordination, reporting every removed session for additional resource cleanup, including partial cancellation. The active transport index now supports a terminal shutdown transition, rejecting late registration, signalling 4003 to every active connection and waiting for registered runners to exit within a caller-supplied context. Existing first terminal reasons are preserved. The service WebSocket route now tracks HTTP handlers and their hijacked transports through registry detach. At the shutdown deadline it aborts the underlying network connections (including the underlying TCP connection for TLS) without relying on concurrent CloseNow; late hijacks are also aborted. New WebSocket requests after transport shutdown receive HTTP 503. The deadline error still distinguishes unfinished handler cleanup from successful drain. Terminal session finalization revokes all remaining registry entries, clears credentials and initial preference diagnostics, and retires all monitor entries before closing their independent IMAP transports concurrently. It requires the caller to have stopped and joined admission, operations, maintenance, WebSocket handlers and monitoring recovery; it does not itself enforce the global shutdown deadline. An HTTP admission gate now rejects new login and WebSocket requests during shutdown with a minimal transport-level HTTP 503 and marks readiness unavailable while liveness remains available. It tracks accepted login handlers through cleanup and cancels their request contexts at the supplied drain deadline. A deadline error does not establish handler completion, and listener closure is still needed to interrupt blocked HTTP transport I/O. Previously accepted upgrades remain subject to the transport index drain. HTTP transport shutdown now coordinates admission stop, standard net/http listener shutdown, accepted-login drain and explicit operation-layer stop/drain callbacks under one configured RTCA040 timeout. WebSocket closure follows operation and login draining, forcing underlying transports at an exhausted deadline. The callback must observe the deadline and ensure operation response handoff; actual operation admission/draining and any pending delivery guarantees are not implemented here. The service now owns a cancellable worker context and an explicit single maintenance startup. Its terminal shutdown coordinates HTTP/operation/WebSocket drain, worker cancellation and joining, and session/monitor finalization within one configured deadline. Failed drains cancel workers but do not finalize shared resources while producers may remain. A deadline during worker join or IMAP closure is reported as incomplete shutdown; process-level termination must handle this path. The earlier periodic session scan is superseded by approved deadline-driven expiry (RTCA020, RTCA024–RTCA025): registration and detachment schedule a single per-session timer, successful attachment and invalidation cancel it, and an expiry callback takes the account lifecycle lease and conditionally removes only the session at its current expired deadline. Shared monitoring is reconciled on actual invalidation, not periodically. The independent IP limiter prunes stale entries every ten minutes; per-IP checks still enforce exact expiry. Service startup must install the expiry callback and start IP pruning before accepting requests; shutdown cancels timers and joins in-flight callbacks before finalization. Actual executable startup, operation admission/draining and response delivery, automatic configuration resolution, logout response-before-close, pending-context bookkeeping and live FreeBSD operation remain unvalidated.

## IMAP library evaluation

Historical selection and validation evidence (2026-11-14): `github.com/kiliant/go-imap` v1.3.1 was selected for practical evaluation after comparing the available Go IMAP clients. The decisive requirement was support for NOTIFY PERSONAL, CONDSTORE and unsolicited STATUS and LIST responses for non-selected mailboxes. At that time, emersion/go-imap v1 lacked the necessary support; the evaluated v2 release and development branch had incomplete support, and the alternative CaffeinatedTech fork offered no identified advantage. These are historical evaluation findings, not assertions about later library releases.

The isolated test project at `/root/postela-imap-test` used Go 1.24.4 on the existing test LXC and the actual Dovecot server. Successful observed results included STARTTLS authentication, enabling CONDSTORE, subscribing with NOTIFY PERSONAL, new-message notifications, read-state changes, moves across folders, folder creation and subscription, rename with OLDNAME, and deletion. The test received asynchronous updates without SELECT or IDLE. STATUS field presence was exposed through the Values map; absent fields must not be interpreted as genuine zero values. LIST notifications are interpreted under the approved folder-change requirements, not assumed individually to prove creation.

Select `github.com/kiliant/go-imap` as the initial IMAP library for implementation, with v1.3.1 as the historically tested baseline. The historical tests established monitoring feasibility, not complete coverage of every approved IMAP operation or production readiness. Do not require additional standalone feasibility tests of prolonged connections, disconnect/reconnect behavior or sorting before implementation. Validate these behaviors and the remaining IMAP requirements when implementing the corresponding functionality. If a library limitation is encountered, assess a suitable workaround or conduct a more exhaustive search for an alternative library as needed, without silently relaxing approved requirements. GitHub Actions run 49325332092 (commit 1896b07) resolved the latest stable Go module version as v1.3.1 on 2026-12-14. The module declares Go 1.24; it compiled with Go 1.27.5 and CGO disabled on Linux and cross-compiled for FreeBSD amd64. Existing project tests and static analysis passed with the resolved dependency set, with no upgrades of other dependencies or minimum Go version required. Pin v1.3.1 and the checksums reported by Go. Runtime validation of new Postela IMAP integration remains pending.

Historical references: Postela 01, 2026-11-14, 10:47–12:03; Postela 02, 2026-11-18, 20:27. Related requirements: RTSN001–RTSN006, RTSN011–RTSN013, RTRM001, RTRM006, RTCA043.

## TOML library

Use `github.com/BurntSushi/toml` v1.6.0 for TOML decoding and unknown-key identification. Postela owns key-level merging and effective configuration validation. Related requirements: RTCA004–RTCA007.

## SQLite driver

Use `modernc.org/sqlite` with Go's standard `database/sql` package for the SQLite persistence layer. Avoid CGO and a C compiler requirement. Use connection-specific initialization for foreign-key enforcement and busy handling, and verify WAL mode. Use version v1.64.0, validated by GitHub Actions run 49289187077 on Go 1.27.5 with CGO disabled. WAL, foreign keys and busy timeout were verified on two physical SQLite connections; FreeBSD amd64 cross-compilation succeeded, but runtime testing on FreeBSD remains pending. The dependency raises the module's minimum Go version to 1.26.0. Related requirements: RTDS001–RTDS005.

## SQLite backups

Use SQLite's `VACUUM INTO` for consistent snapshots of the live database, including committed WAL changes, without copying the main file directly. Publish a completed, synchronized snapshot without overwriting an existing backup. Use the approved UTC filenames and independent `automatic_directory` and `pre_migration_directory` settings. Automatic retention applies only to automatic backups. Pre-migration copies need no marker files and remain available after failures or restarts; remove only the exact copy associated with a successfully committed migration batch. A cleanup failure must be reported without misrepresenting the committed schema. The HTTP service runtime receives the exact initialized backup manager used during startup migrations, starts the existing scheduler using the configured interval_hours (default 24) and cancels and joins its worker alongside the independent IP and client-preference maintenance workers before successful shutdown finalization. Reject invalid or overflowing intervals before serving; the first automatic backup remains due after one interval. The scheduler shares the database pool. On unsuccessful drain the executable must not dispose shared resources as if shutdown had completed. Production executable activation remains pending. All schema tables must use explicit persistent identifiers rather than relying on implicit rowids (VACUUM may change implicit rowids). Related requirements: RTDS021–RTDS031.

## SQLite migration versioning

Use SQLite's `PRAGMA user_version` as the persistent application schema version. Version zero denotes an initial schema with no applied migrations. Assign consecutive positive integer versions to migrations in application order; the stored version identifies the last successfully applied migration. Update `user_version` in the same transaction as the corresponding schema changes. Do not introduce a separate migration history table or external migration dependency for version tracking. Related requirements: RTDS019–RTDS024.

Apply the entire pending migration batch within one SQLite transaction, including all version updates. Create the required pre-migration snapshot before opening the transaction. Execute only transaction-compatible migration SQL; address any future exception explicitly before introducing it. On failure, roll back where possible, retain the exact recovery snapshot, log the failure and abort startup. After successful commit, delete only that batch's snapshot; cleanup errors do not invalidate the committed schema. Refuse newer or invalid schema versions without attempting migration. Invoke migrations during exclusive startup, before accepting requests or starting scheduled backups. Related requirements: RTDS019–RTDS028.

## SQLite Unicode case-insensitive comparisons

Register the custom `UNICODE_NOCASE` collation with `modernc.org/sqlite` before opening any database connections. Implement consistent equality and ordering using the Go standard library's Unicode simple case-folding equivalence classes. Preserve original stored values, accents and other diacritics; do not transliterate names or addresses. Use the collation for the case-insensitive comparisons required by RTDS011, RTDS014 and RTDS015. It does not implement locale-specific sorting or change the case-sensitive client identifiers and preference keys. External SQLite tools need the same collation for operations that rely on its indexes. Any future change to collation semantics (including a Unicode table update that changes equivalence or ordering) requires evaluating existing index compatibility and rebuilding affected indexes as needed. SQLite LIKE does not inherit custom collation semantics; case-insensitive substring search must be implemented consistently when contact retrieval is developed.

## Initial SQLite schema

Migration 1 creates the eight approved application tables: `accounts`, `sender_identities`, `contacts`, `contact_emails`, `contact_phones`, `trusted_senders`, `user_preferences` and `client_preferences`. Store timestamps as integer Unix milliseconds (UTC). Use explicit numeric primary keys for entities and composite keys for contact children and client preferences. Use the approved Unicode collation for contact names, contact email comparison and trusted-sender addresses; the original values are preserved. Account email uniqueness uses the exact stored account identifier; client identifiers remain case-sensitive. Enforce account ownership with cascading foreign keys, at most one default sender identity with a partial unique index, per-owner uniqueness and JSON object checks for both preference stores. Index sender identities by account and client login timestamps for rotation and maintenance. Transactional application operations must still enforce at least one default identity and at least one email per contact, account scoping, input validation and configurable limits. Related requirements: RTDS005–RTDS018 and RTDS032–RTDS041.

## Client preference inactivity maintenance

The RTDS040 maintenance pass reads candidate account IDs and their exact resolved email addresses without deleting anything. For each candidate, acquire the same email-keyed account lifecycle lease used for login and account deletion, obtain valid session client IDs (including sessions awaiting initial attachment or reconnection), and hold the lease through the scoped SQLite deletion. The statement rechecks the exact account ID/email, strict inactivity cutoff and protected client IDs; a stale candidate after deletion and numeric ID reuse cannot affect another account. Release each lease before processing another account. Independent deletion failures are reported without preventing cleanup of other accounts, and cancellation stops the pass. The service starts a separate daily cleanup worker as part of runtime maintenance, using a fixed 24-hour cadence from service startup (first pass after one interval); the administrator's existing inactivity_retention_days setting is an elapsed duration of 24 hours per day, with default 30. Reject values that cannot fit a Go duration. Each tick computes the cutoff at execution time in UTC, logs failure or completion, and continues at the next tick without stopping the service. Shutdown cancels and joins the daily worker and independent IP pruning worker before session finalization or database disposal. No periodic session scan, external scheduler or new TOML setting is introduced.

## Runtime resource detection and automatic sizing

RTCA007 separates two concerns. Detect the process's observable resource ceilings at startup; derive sizing policy later from reproducible measurements of Postela under load, including per-session cost, operation concurrency, queued payloads, UID caches and MIME processing. The initial resource snapshot is independent of configuration resolution and does not change any limits. Record memory ceilings, logical CPUs, fractional CPU capacity, GOMAXPROCS, descriptor limits, address-space limits and detection warnings. These are upper bounds, not reserved capacity or current free memory. Linux reads MemTotal and cgroup membership/mount information, v2 memory.max and cpu.max across visible ancestors, v1 hierarchical_memory_limit and CPU quota/period, plus process affinity and soft rlimits. FreeBSD uses hw.physmem, the runtime's CPU affinity count, soft rlimits and read-only applicable RCTL rules where accessible (numeric rctl -ln process:PID). Shared cgroup or RCTL budgets may also be used by other processes. Hidden ancestors, inaccessible limits and unsupported environments must not be interpreted as unlimited; warnings must be considered before later sizing. Native FreeBSD/Jail and actual LXC verification remain separate from fixture tests and cross-compilation. Do not equate GOMAXPROCS with CPU quota or address-space limit with resident memory. No resource-sizing formulas or new TOML settings are introduced. The executable detects and logs this snapshot after configuration validation and before database initialization, with structured numeric ceilings, JSON null for unobserved finite limits, and individual WARN diagnostics. This is diagnostic only: incomplete detection does not itself fail startup, and no automatic values are resolved. The complete automatic sizing policy remains deferred until the dependent functionalities and performance tests exist.

## HTTP transport preparation

Under RTCA039 and RTCA042, construct the standard HTTP server with its actual router and configured listen address before opening a listener. If direct TLS is enabled, load and validate the configured certificate/private-key pair with tls.LoadX509KeyPair at preparation time; ServeTLS can use the preloaded TLSConfig.Certificates. The configured file paths are passed as supplied (relative paths are relative to the process working directory). In reverse-proxy mode, do not read certificate files. Preparation performs no network I/O, uses the Go TLS defaults and does not change request-level trusted proxy or Origin validation. The RTCA042 plaintext policy is enforced before the router by checking the immediate peer in RemoteAddr: loopback or a configured trusted proxy IP/CIDR is required when the request does not use actual TLS. Other peers receive an empty HTTP 403, including on health routes. Forwarded headers never grant this access, and direct TLS bypasses only this transport allowlist, not endpoint security. This is HTTP-layer rejection, not a TCP firewall: the administrator must still bind and protect the backend interface appropriately. The HTTP server applies the administrator-configured ReadHeaderTimeout, ReadTimeout and IdleTimeout, initially 5, 10 and 60 seconds respectively (RTCA042); these bound HTTP reception and idle keep-alive, not IMAP operations or established WebSocket messages. WriteTimeout remains unset. The service prepares its real router and binds the configured TCP listener before dispatching requests. The bound transport runner starts required session maintenance before serving HTTP or direct TLS, owns listener cleanup, and invokes the existing service shutdown procedure on an independent intentional stop signal or unexpected serving failure. Its stop context is separate from the service worker lifetime to preserve the operation-drain ordering and single existing shutdown budget. Startup failures release the bound listener without dispatching requests; an unexpected serving failure remains an error even if cleanup succeeds. Actual integration with process-level startup/shutdown remains pending. A prepared server is not permission to accept live traffic before those requirements are satisfied.
