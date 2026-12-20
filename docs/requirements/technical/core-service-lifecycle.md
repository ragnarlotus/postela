# Logging, service lifecycle and deployment

**Group:** `RTCA`

Part of [Core architecture](./core-architecture.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTCA036 — Structured logs and configurable levels](#rtca036--structured-logs-and-configurable-levels)
- [RTCA037 — Traceability and sensitive-data protection](#rtca037--traceability-and-sensitive-data-protection)
- [RTCA038 — Built-in log rotation](#rtca038--built-in-log-rotation)
- [RTCA039 — Startup validation and initialization](#rtca039--startup-validation-and-initialization)
- [RTCA040 — Graceful shutdown](#rtca040--graceful-shutdown)
- [RTCA041 — Liveness and readiness endpoints](#rtca041--liveness-and-readiness-endpoints)
- [RTCA042 — Reverse-proxy-compatible deployment](#rtca042--reverse-proxy-compatible-deployment)
- [RTCA043 — Account capability cache and effective session capabilities](#rtca043--account-capability-cache-and-effective-session-capabilities)

## Technical requirements

### Logging

#### RTCA036 — Structured logs and configurable levels

The backend must produce **structured JSON logs**, supporting the levels `DEBUG`, `INFO`, `WARN`, and `ERROR`.

The configured logging level must control which entries are emitted, without changing application code.

**Logging failures is a cross-cutting requirement for every backend subsystem**, including IMAP, SMTP, SQLite, authentication, session management, WebSocket communication, configuration, and internal background operations. Failures must not be silently ignored merely because the operation also reports an error to a client.

Log failures according to their significance:

- **`ERROR`:** operations that ultimately fail, unrecoverable internal errors, database failures, or other problems that prevent the requested work from completing correctly.
- **`WARN`:** unexpected or recoverable conditions requiring attention, including transient failures for which recovery is attempted and relevant rejected or invalid requests.
- **`INFO` / `DEBUG`:** ordinary activity and diagnostic details, including individual retry steps where useful; these must not replace the final error log when an operation ultimately fails.

Each failure log must provide enough structured context to identify the affected subsystem, operation, cause, and relevant account/session/request identifiers where available, following the privacy restrictions of RTCA037. The same failure should not be redundantly emitted at every call layer when one contextualized log entry suffices.

As with all logs, emission remains subject to the configured minimum logging level.

**RTCA036 is complete for the approved scope.** The JSON log format, configurable `DEBUG`/`INFO`/`WARN`/`ERROR` levels, cross-subsystem failure logging, diagnostic context, and avoidance of redundant error logs are established, subject to the sensitive-data protections in `RTCA037`. The logging configuration keys and defaults are defined in `RTCA038`.

#### RTCA037 — Traceability and sensitive-data protection

Logs must include relevant account, session, and request identifiers when needed to diagnose an operation, while avoiding unnecessary disclosure of personal information.

Logs must **never include passwords, session tokens, message bodies, or other authentication secrets**.

**RTCA037 is complete for the approved scope.** Log traceability must use relevant identifiers only when needed to diagnose operations, while minimizing unnecessary personal information. Sensitive contents and authentication secrets are excluded from logs at every configured level, including `DEBUG`.

#### RTCA038 — Built-in log rotation

Postela must manage its own log-file rotation by size.

The log directory, maximum size per file, and maximum number of retained files must be configurable. Old files must be deleted according to the configured retention limit.

Use the following administrative TOML defaults for logging and rotation under `RTCA036` and `RTCA038`:

```toml
[logging]
level = "INFO"
directory = "logs"
max_file_size = 10485760
max_files = 5
```

`level` selects the minimum log level. `directory` specifies the log directory. `max_file_size` is expressed in bytes (10 MiB by default). `max_files` is the maximum total number of retained log files, including the active file (five by default), giving an approximate default log-storage bound of 50 MiB. JSON formatting and automatic size-based rotation are inherent behaviors, with no separate enablement settings.

Concurrent goroutine logging and rotation must be coordinated safely. Compression and an external rotation dependency are not required for the initial release.

**RTCA038 is complete for the approved scope.** Postela rotates log files internally by size, with configurable directory, per-file size and retention count; old files are removed as needed, and concurrent writes/rotation must be safe. The configuration keys and defaults are defined above. Neither compression nor external log-rotation tooling is required for the initial release.

### Service lifecycle and deployment

#### RTCA039 — Startup validation and initialization

The backend must validate its configuration and initialize required internal resources before accepting client connections.

A critical configuration or initialization failure must be logged and must prevent the service from starting.

Startup must **not depend on the availability of any configured IMAP or SMTP server**. Mail-server connections are established when needed for authentication, monitoring, or operations.

**RTCA039 is complete for the approved scope.** The backend validates configuration and initializes required internal resources before accepting clients; critical startup errors are logged and block startup. Startup does not depend on IMAP or SMTP availability. Details of resource initialization remain the responsibility of their corresponding subsystems.

#### RTCA040 — Graceful shutdown

On an intentional shutdown, the backend must stop accepting new connections and requests, allow in-flight operations to finish within a configurable maximum shutdown period, and notify connected clients that the service is terminating.

Configure the maximum graceful shutdown period through `[server].shutdown_timeout_seconds`, defaulting to `30` seconds. If all in-flight operations finish before the deadline, proceed immediately with shutdown rather than waiting for the full period.

It must then close WebSockets and persistent IMAP connections in an orderly manner, release resources, and exit.

Because sessions reside only in memory, clients must authenticate again after the service restarts. An intentional shutdown must not be presented as an ordinary transient WebSocket failure.

#### RTCA041 — Liveness and readiness endpoints

The backend must expose unauthenticated HTTP(S) endpoints for:

- **Liveness:** whether the process is running and able to respond.
- **Readiness:** whether initialization has completed and the service can accept connections.

Responses must disclose only minimal status information, never account data, session details, or configuration secrets.

Neither check may require external IMAP or SMTP servers to be available.

#### RTCA042 — Reverse-proxy-compatible deployment

Postela must support direct deployment and deployment behind a reverse proxy without depending on a specific proxy product.

A trusted proxy may terminate TLS for public HTTPS and WSS connections. Plain HTTP and WebSocket connections to the backend must be permitted **only on explicitly configured internal interfaces or trusted networks**, not exposed indiscriminately. Before dispatching any HTTP request, including health checks and WebSocket upgrades, allow plaintext access only from a loopback address or an immediate TCP peer matching `[server].trusted_proxies` (IP or CIDR). Reject other plaintext peers with HTTP `403 Forbidden` and an empty body. Use the actual peer address, not forwarding headers. Direct TLS requests are not subject to this peer allowlist. This policy does not bypass the existing public HTTPS, authentication or Origin requirements. The administrator must also protect the backend interface at the network level.

The backend must accept forwarded headers such as `X-Forwarded-For` and `X-Forwarded-Proto` only from configured trusted proxies.

Its public external URL must be explicitly configurable, **including any dedicated external port**, and the proxy must support the WebSocket upgrade handshake.

**Fixed initial HTTP routes:** The backend exposes the following fixed paths relative to its HTTP listener. Do not add a path configuration setting or a protocol-version prefix; compatibility is negotiated by `protocol_version` during login.

| Method | Path | Purpose |
| --- | --- | --- |
| POST | `/login` | HTTPS authentication (RTCA015) |
| OPTIONS | `/login` | CORS preflight (RTCA016) |
| GET | `/ws` | Authenticated WebSocket handshake (RTCA014) |
| GET | `/health/live` | Liveness (RTCA041) |
| GET | `/health/ready` | Readiness (RTCA041) |

Health checks use minimal status-only responses: HTTP 200 when the corresponding check succeeds, or HTTP 503 when readiness is false. They have no response body, require no credentials and must not consult external mail servers. The existing network restrictions of this requirement apply. The login endpoint retains its own structured method-rejection and preflight policies. Other HTTP operations will be added when their respective contracts are implemented.

Use the following administrative TOML defaults for network configuration:

```toml
[server]
listen_address = "127.0.0.1:8080"
trusted_proxies = []
allowed_origins = []
shutdown_timeout_seconds = 30
read_header_timeout_seconds = 5
read_timeout_seconds = 10
idle_timeout_seconds = 60
```

The three HTTP transport timeouts are administrator-only positive integer seconds, bounded by the supported Go duration range. Apply them directly to `http.Server.ReadHeaderTimeout`, `ReadTimeout` and `IdleTimeout`. They bound header reception, reception of the complete request including its body, and the wait for the next HTTP keep-alive request respectively. They are not deadlines for IMAP operations or established WebSocket traffic. Do not set a global HTTP write timeout at this stage.

`listen_address` specifies the backend's listening IP address and port. The administrator must explicitly configure `[server].public_url`, which has no built-in default (for example, `https://mail.example.com:8443`). It specifies the public external URL, including its dedicated external port. A missing public URL is a startup configuration error under `RTCA007`. `trusted_proxies` contains trusted IP addresses or CIDR ranges under `RTCA018`. `allowed_origins` contains additional authorized web-client origins under `RTCA016`; the origin of `public_url` is authorized automatically and need not be duplicated. Retain the existing restrictions on plain HTTP and WebSocket connections.

Configure direct backend TLS through the following administrative TOML defaults:

```toml
[server.tls]
enabled = false
cert_file = ""
key_file = ""
```

When `enabled` is `true`, Postela serves HTTPS and WSS directly using the specified certificate and private-key files. When `enabled` is `false`, the reverse proxy is responsible for public TLS termination, subject to the existing restrictions on backend plaintext access. Automatic certificate management and renewal are outside Postela's scope.

#### RTCA043 — Account capability cache and effective session capabilities

Maintain a shared in-memory IMAP capability cache per authenticated account. Initialize it after authenticating the first connection, update it using authenticated capability information received on subsequent connections and reconnections, and release it when the last valid account session ends. Do not query CAPABILITY before every operation merely to populate the cache. If a server unequivocally rejects a command because an advertised capability is unavailable, remove that capability from the cache; a generic command failure does not establish that a capability is absent. Reject operations whose required capability is unavailable, unless their requirements define an approved alternative or fallback.

Expose effective Postela features and options rather than raw IMAP capability names or a distinction between server and backend implementation. The backend sends `type: "session_capabilities"` with `data` upon establishing an authenticated WebSocket, including reconnections. Changes to effective capabilities are communicated to affected connected sessions using `type: "session_capabilities_changed"`, independently of the current presentation context. These are state messages, not request-bound results or severity notifications.

Organize the capability data into the following functional groups. Illustrative initial snapshot for a server with the necessary capabilities and the illustrated administrator policies and effective defaults:

```json
{
  "type": "session_capabilities",
  "data": {
    "messages_list": {
      "threading": true,
      "sort": {
        "options": ["date", "sender_name", "sender_email", "subject"],
        "default": {"by": "date", "direction": "desc"}
      }
    },
    "messages_search": {
      "sort": {
        "options": ["date", "folder", "sender_name", "sender_email", "subject"],
        "default": {"by": "date", "direction": "desc"}
      }
    },
    "messages": {
      "move": true,
      "permanent_delete": true
    },
    "folders": {
      "create": true,
      "rename": true,
      "move": true,
      "delete": true,
      "delete_nonempty": false,
      "delete_recursive": false,
      "delete_special": false
    }
  }
}
```

- `messages_list.threading` is a boolean indicating availability of conversation grouping under RTRM007 and RTRM009, not the current value of the user's `thread_view` preference.
- Both `sort` objects contain `options` (array of available criterion identifiers) and `default` (effective default `{by, direction}` or `null`). The listing default derives from the effective account preference and the established capability fallbacks under RTGS006 and RTRM006–RTRM007. The search default derives from the administrator's search configuration under RTGS026 and RTRM014. Search sorting does not depend on IMAP SORT support. If no sorting criteria are available, use `options: []` and `default: null`; retain the server-provided order for folder listings.
- `messages.move` reflects availability of the approved move mechanisms under RTRM011, including the UIDPLUS fallback. `messages.permanent_delete` reflects availability of selective permanent deletion under RTRM012.
- The folder booleans indicate availability of the corresponding operations and effective administrator deletion policies under RTRM003–RTRM005 and RTGS027. They do not guarantee authorization for a particular mailbox or override its actual IMAP permissions.

Apply the same functional grouping and field semantics when reporting capability changes. Do not modify stored preferences merely because an effective capability or fallback changes. The actual ordering applied to a particular result remains governed by RTRM006 and RTRM014.

**Related requirements:** RFRM064, RTRM006–RTRM007, RTRM009, RTRM011–RTRM012, RTRM014, RTGS006, RTGS023, RTGS026–RTGS027.

