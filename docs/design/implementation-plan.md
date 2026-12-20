# Implementation plan

The initial release follows the approved development sequence below. Phases may overlap where technical dependencies justify it.

**Status definitions**

- **Foundation complete:** the scoped components exist and have passed CI; this does not establish a running, end-to-end feature.
- **In progress:** parts of the phase are implemented, but required work remains.
- **Pending:** the corresponding end-to-end functionality has not been implemented.

## Development sequence and current status

| Phase | Scope | Status |
| --- | --- | --- |
| 01 | Project initialization, configuration and logging | Foundation complete |
| 02 | SQLite, migrations and persistence | Foundation complete |
| 03 | IMAP connections and authentication | Foundation complete |
| 04 | Session management and HTTPS server | In progress |
| 05 | WebSocket, protocol and operation dispatch | In progress |
| 06 | IMAP monitoring and synchronization | In progress |
| 07 | Folders, special folders and quota | In progress |
| 08 | Message listings, conversations and caches | Pending |
| 09 | Message reading, MIME and attachment downloads | Pending |
| 10 | Message and conversation management | Pending |
| 11 | Advanced searches | Pending |
| 12 | Preferences, identities, contacts and trusted senders | In progress |
| 13 | Composition, drafts and SMTP delivery | Pending |
| 14 | Integration, concurrency, performance and security testing | Pending |
| 15 | Packaging, distribution and deployment documentation | Pending |

### 01 — Initialization, configuration and logging

**Implemented**

- Go module, default TOML, typed loading, merge and validation.
- Structured JSON logging, configured levels, file rotation and startup integration.
- Startup resource detection for Linux and FreeBSD, including diagnostic reporting of unavailable ceilings.

**Remaining:** resolve automatic limits and implementation-dependent defaults using performance evidence.

### 02 — SQLite and persistence

**Implemented**

- Pinned pure-Go SQLite driver, connection pool, WAL, foreign keys and busy-timeout configuration.
- Consistent backups, separate automatic and pre-migration locations, retention and scheduled-backup worker.
- Transactional migrations, approved initial schema, Unicode collation and startup integration.
- Account, sender identity, contact, trusted-sender, user preference and client preference persistence, including contact-import merging and client-registration rotation.
- Runtime maintenance for inactive client preferences and offline [database recovery](../database-recovery.md) documentation.

**Remaining:** end-to-end operation contracts and validation in phase 12; activate runtime workers from the production executable.

### 03 — IMAP connections and authentication

**Implemented**

- Administrator-controlled account/server resolution and encrypted IMAP connection primitives.
- Independent password authentication, prerequisite capability checks and mailbox inventory retrieval.
- Dedicated persistent monitoring connection, using the pinned Postela fork of the IMAP library, mandatory CONDSTORE and NOTIFY subscription.
- Managed on-demand authenticated connection lifecycle, including execution deadlines supplied by handlers, cancellation-driven transport closure and joining the reader before returning.

**Remaining:** connect concrete mail handlers and establish their operation-specific deadlines; publish authenticated operation capability observations; live interoperability and target-platform keepalive validation.

### 04 — Session management and HTTPS server

**Implemented**

- Opaque in-memory session registry, credential and protocol binding, admission limits, exact-generation attachment lifecycle, calculated retention and event-driven expiry.
- Per-account lifecycle coordination; independent login IP limits, trusted-proxy resolution, origin and HTTPS enforcement, credential transport and CORS.
- Integrated HTTPS login handler with independent IMAP authentication, preference resolution, monitor admission and token delivery.
- HTTP routes, liveness and readiness, validated HTTP/TLS transport preparation, listener binding, service-lifetime runner and coordinated shutdown, with owned operation admission and drain followed by outbound WebSocket delivery before close.
- Explicit WebSocket logout with immediate exact-session token revocation, queued-work discard, monitor ownership reconciliation and response-before-close.
- Runtime maintenance and finalization of sessions and monitors.

**Remaining**

- Wire the assembled service, resource resolution, readiness and intentional shutdown into the executable.
- Validate the complete service in a real deployment; the current executable is still initialization-only.

### 05 — WebSocket and operation execution

**Implemented**

- Authenticated upgrade, derived incoming-message size limit, bounded exact-attachment outbound queues, reader/writer, connection index and controlled close handling.
- Incoming request/context decoding, result envelopes, initial and changed capability delivery, preference warnings and retained presentation context.
- Static operation dispatcher, side-effect FIFO, replaceable query cancellation, mixed-operation effect protection, shared per-session IMAP slot admission and bounded connection ownership tied to an admitted reservation.
- Capacity errors, queue deadlines, stale-generation suppression, disconnect handling and explicit stop/drain interfaces.
- HTTP service assembly owns and connects the dispatcher, both executors and the shared IMAP reservation coordinator; transport detach and coordinated shutdown are connected to the operation layer.

**Remaining**

- Register concrete production operations and supply the resolved local query bound through runtime sizing policy.
- Retain active listing/search parameters and integrate pending context recalculation and delivery.

### 06 — Monitoring and synchronization

**Implemented**

- One persistent monitor per valid account, independent session authentication, credential-owner transfer and retirement.
- Supervisor watching library termination, bounded shared recovery and waiting login admission; affected-session invalidation and close-code delivery on exhaustion.
- Per-account capability cache and effective state projection, initial/change events and retained pending-context revision markers.

**Remaining:** route actual unsolicited mail events to affected contexts, process mailbox/flag changes, refresh precisely required contexts on reconnection or restored monitoring, and validate against live Dovecot.

### 07 — Folders, special folders and quota

**Implemented:** full LIST inventory and special-folder resolution as login prerequisites, with effective preferences and availability diagnostics.

**Remaining:** production folder tree and status operations, quota retrieval, folder creation/rename/move/deletion, mapping updates and synchronization.

### 08–11 — Mail retrieval, management and search

Implement the approved contracts for:

- **08:** individual and grouped listings, pagination, sorting, filters and session caches.
- **09:** message and thread reading, MIME body selection, headers, raw source and attachment downloads.
- **10:** explicit flag changes, moves, deletion and spam classification, including partial and uncertain results.
- **11:** advanced IMAP search, result sorting, pagination and invalidation.

### 12 — Preferences, identities, contacts and trusted senders

**Implemented:** the phase 02 persistence layer, effective account preference and special-folder resolution during login, client inactivity maintenance and capability projection.

**Remaining:** production operation definitions, input validation, user/client preference updates, cross-session effects and vCard import/export. Retain the approved distinction between persistence and protocol behavior.

### 13 — Composition, drafts and SMTP delivery

Implement the approved composition and MIME contracts, draft lifecycle, SMTP connection and submission, sent-copy handling, uncertain outcomes and synchronization.

### 14–15 — System validation and release

- Complete system-wide integration, concurrency, performance, security and resource-sizing tests, including deployment-platform interoperability.
- Provide production startup, configuration, packaging, distribution and deployment documentation.

Perform relevant unit and integration tests throughout development, not only in phase 14.

## Immediate next work

1. Start implementing the approved production mail and preference operation definitions using managed IMAP reservations where required.
2. Integrate capability observations from independent operation connections and define operation-specific deadlines.
3. Continue the agreed functional sequence and integrate notification-driven state updates.

The [requirements](../requirements/README.md) govern each stage. The [architecture](architecture.md) describes the design. Resource-sizing formulas, remaining timeout/keepalive defaults and unresolved library choices must be settled using appropriate implementation and testing evidence; do not silently change approved contracts.

## Continuous integration

- Create a functional branch from an up-to-date `main` and open a Pull Request targeting `main`.
- GitHub Actions validates Pull Requests using `go test ./...`, `go vet ./...` and the existing dependency/transport/runtime-resource checks.
- Merge only after the required `test` check passes for the current prospective merge. The protected default branch requires a Pull Request and successful up-to-date checks; do not push directly to `main`.
- Do not trigger an additional full suite on branch push or after merge. Retest when the proposed changes or relevant base change.
- Development and CI use Go 1.27.5 initially, updating to newer compatible stable releases. The Go module's minimum directive is separate.
- Keep this plan as a current status summary. Individual commits, test runs and historical implementation details belong in Git and GitHub Actions.
