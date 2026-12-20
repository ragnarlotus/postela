# Core architecture

**Group:** `RTCA`

**Numbering:** `RTCA001`, `RTCA002`, `RTCA003`…

**Related technical requirements:** [Sync and notifications](./sync-and-notifications.md). Other technical requirement groups, including data storage, will be specified separately.

## Scope

This document defines the foundational technical requirements of the Postela backend: application structure, configuration, authentication, session management, security, client communication, resource limits, logging, startup, and shutdown.

Requirements describe the **agreed architecture and observable technical contracts**, not a mandatory class hierarchy or an implementation for each individual operation.

Postela is a backend service written in Go. Client applications may use any framework or technology capable of implementing its protocol. The backend must not depend on any particular frontend implementation.

Email messages remain on the mail server. **Postela does not persist email messages locally.** Message retrieval and IMAP notification handling are covered in their respective requirement groups.

## Technical requirements

### Application architecture

#### RTCA001 — Go backend

The Postela backend must be implemented in Go. It must provide the application services and communication interfaces required by compatible clients without depending on a particular frontend framework.

#### RTCA002 — Single-instance execution

The initial release must run as **one backend process or service instance** handling multiple accounts and concurrent sessions.

Distributed session coordination, horizontal scaling, and dependencies such as Redis for coordinating backend instances are outside the initial scope.

#### RTCA003 — Cohesive and maintainable code organization

The implementation must organize code into cohesive, clearly named responsibilities with explicit boundaries.

SOLID and related design principles should guide the implementation **pragmatically, not dogmatically**. Modules, packages, types, and interfaces should be introduced where they materially improve clarity, reuse, maintainability, or separation of concerns. The design must avoid unnecessary wrappers, trivial abstractions, excessive fragmentation, and indirect call chains.

The organization should follow the principle demonstrated by Proxmox Forge: keep closely related logic together and separate substantial responsibilities, rather than creating a module for every operation.

### Configuration

#### RTCA004 — TOML configuration files

Configuration must use TOML rather than indentation-sensitive formats.

The repository must provide a version-controlled `config.default.toml` containing the default configuration. Deployments may provide a `config.toml` with **only the settings that differ from the defaults**.

`config.toml` must be excluded from version control and must not be automatically overwritten by application updates.

#### RTCA005 — Layered configuration precedence

Effective configuration must be computed in this order, from lowest to highest precedence:

1. `config.default.toml`.
2. `config.toml`.

Environment-variable overrides are outside the initial release scope.

Overrides must apply at the individual configuration-key level. Replacing one key inside a TOML section must not discard unrelated default keys from the same section.

New defaults introduced in an update must remain available to installations whose override file does not mention them.

<!-- RTCA006 was removed from the initial scope; existing requirement identifiers are retained. -->

#### RTCA007 — Configuration validation and unknown keys

The backend must validate the effective configuration before accepting client connections.

Invalid values for recognized settings, missing mandatory values, and incompatible settings that prevent correct operation must produce an actionable startup error.

**Unknown or obsolete keys in `config.toml` must be ignored and reported at `WARN` level**, identifying the affected key. They must not, by themselves, prevent startup.

**Automatic resource sizing:** support the TOML string `"auto"` as an alternative to an explicit numeric value for the global session limit (`RTCA022`), composition message and attachment size limits (`RTCD025`), concurrent operation connection limits (`RTCA032`), queue capacities (`RTCA033` and `RTCA034`), and the independent sorting and conversation UID-cache capacities (`RTGS007` and `RTGS025`). Per-account session limits and timeout durations do not accept `auto`. Resolve automatic values at startup using the effective memory, CPU and resource constraints assigned to the process or container, estimated resource consumption per session and operation, and a safety margin. Log the resolved values and enforce them as concrete limits. Explicit administrator values remain supported. Determine sizing formulas using implementation and performance-testing evidence; account for the relationship between concurrent operations, queued payloads, and message size so that automatically resolved limits are coherent. Do not treat `auto` as unlimited. Use `"auto"` as the default for all supported automatically sized limits; administrators may override these with explicit numeric values.

#### RTCA008 — Configuration changes and restarts

Dynamic configuration reload is not required for the initial release. Configuration changes take effect after restarting the backend.

A restart also invalidates all in-memory sessions as specified in RTCA021.

#### RTCA009 — Centralized mail-server configuration

IMAP and SMTP server settings must be centrally administered by the backend.

Server settings must be configurable **per email domain**, with **per-account exceptions** overriding the relevant domain settings.

A client must not be able to select an arbitrary mail server by supplying its own server address during login or subsequent operations.

Use the following TOML structure for domain-level configuration and per-account exceptions:

```toml
[mail.domains."example.com".imap]
host = "imap.example.com"
port = 993
encryption = "tls"

[mail.domains."example.com".smtp]
host = "smtp.example.com"
port = 587
encryption = "starttls"

[mail.accounts."user@example.com".smtp]
host = "smtp2.example.com"
```

Account exceptions override only the specified keys, inheriting the remaining settings from the domain. Both IMAP and SMTP accept `tls` (implicit TLS) and `starttls` (mandatory TLS upgrade) as encryption modes. Do not store user credentials in TOML. Clients cannot modify these administrative server settings.

A domain may optionally be designated as the default login domain:

```toml
[mail.domains."deulos.com"]
default = true
```

Allow at most one domain with `default = true`. If more than one domain is designated as default in the effective configuration, treat it as a startup configuration error under `RTCA007`. If a login identifier does not contain `@`, append `@` followed by the configured default domain; if no default domain is configured, require a complete email address. A login identifier containing `@` must not receive the default domain suffix. Resolve the full email address in the backend before authentication and per-account configuration lookup. Continue using the complete email address as the internal account identifier under `RTCA010`.

If the resolved email domain is not configured, reject the HTTPS login with HTTP `403 Forbidden` and the existing error code `invalid-credentials`, using the response envelope in `RTCA015`. Do not disclose whether the domain is configured. This rejection does not increment the failed-authentication-attempt counter under `RTCA017`, because no IMAP authentication attempt has taken place.

### Account identity and authentication

#### RTCA010 — Email address as account identifier

An email address must uniquely identify a Postela mail account. A given email address must resolve to one configured mailbox through the backend's centrally managed configuration.

The IMAP authentication username may differ from the email address; it must not replace the email address as the Postela account identifier.

Allow an optional `username` setting in the per-account IMAP and SMTP configuration under `RTCA009`. Each protocol uses its own configured authentication username when present; otherwise, use the account's full email address.

```toml
[mail.accounts."user@example.com".imap]
username = "user"

[mail.accounts."user@example.com".smtp]
username = "user"
```

The client authenticates to Postela using the account's email address and password (or an unqualified login name resolved through the default domain under `RTCA009`), independently of the configured mail-server authentication usernames.

#### RTCA011 — Independent IMAP authentication per login

Every new user session must authenticate against the configured IMAP server using its own credentials, **even when another session for the same email account is already active**.

The existence of another authenticated session or a shared monitoring connection must not bypass authentication for a new session.

The administrator-only `[imap].login_timeout_ms` setting is a positive integer in milliseconds, with initial default `10000`, subject to live IMAP interoperability testing. Apply it separately to the independent IMAP connection/authentication and to the mailbox inventory retrieval required during HTTPS login. It is not a total HTTPS request deadline, is independent of `[imap].reconnect_timeout_ms`, and is not exposed as a client preference or runtime setting. The existing monitoring establishment/recovery timeout policy is unchanged.

#### RTCA012 — In-memory credential handling

Credentials needed for authenticated sessions, mail operations, and restoration of persistent IMAP monitoring must be held **in backend memory only**.

Passwords and other mail-server credentials must never be written to SQLite, configuration files, application log files, or any other persistent store by Postela.

Credentials associated with an invalidated session must be released when no longer needed. Credential use by a shared monitoring connection is governed by RTCA024.

#### RTCA013 — Opaque session tokens

After successful authentication, the backend must create an independent session identified by a **cryptographically secure, unpredictable, opaque token**.

Each session must have its own token, even when multiple sessions belong to the same email account.

The backend must manage token validation, expiration, and immediate revocation. JWT is not required for this architecture.

#### RTCA014 — Session-token transport

For browser clients, authentication must use cookies with appropriate `HttpOnly`, `Secure`, and `SameSite` attributes, so client-side JavaScript does not need direct access to the session token.

The session cookie is named `__Host-postela_session` and uses `HttpOnly`, `Secure`, `SameSite=Strict`, and `Path=/`. Do not specify `Domain`, `Expires`, or `Max-Age`: it is a host-only browser-session cookie, and backend session validity remains authoritative. Cookie-based browser clients must operate in the same HTTPS site as the backend; different authorized origins within that site may use different subdomains or ports. Origin validation remains mandatory. Authorized origins do not override the browser's SameSite restrictions.

Native and other non-browser clients must be able to present the same kind of opaque session token using `Authorization: Bearer`.

Session tokens must not be placed in URLs or stored in browser `localStorage` or `sessionStorage`.

This does not introduce a second token type for different clients: cookie and Bearer are alternative ways to present the session credential.

The HTTPS login request accepts the optional string `session_transport`, with supported values `cookie` (default) and `bearer`. In cookie mode, return the session credential only through `Set-Cookie`, never in the JSON body. In bearer mode, return it in the JSON response's `token` property, without setting a session cookie. Bearer delivery is intended for native and other non-browser clients; reject bearer-mode login requests carrying an `Origin` header rather than exposing the token to browser JavaScript. Origin presence is a browser-request protection, not proof of client identity. Reject unsupported transport values as invalid login requests.

Bind the chosen transport to the session. Validate the session credential using that transport during the opening WebSocket handshake, before accepting the connection, and retain the browser-origin protections under `RTCA016`. Do not accept credentials from URL parameters, WebSocket subprotocol identifiers, or a post-upgrade authentication message. A request presenting conflicting session credentials must be rejected. This design uses the HTTP authentication facilities of the WebSocket opening handshake described in RFC 6455, sections 4 and 10.5; it does not add another authentication token.

#### RTCA015 — Authentication flow and WebSocket establishment

The initial login and session creation must use HTTPS.

The login request body must be JSON (`application/json`) and must not exceed 16 KiB (16,384 bytes), including JSON syntax and whitespace. This is a fixed implementation limit, not a configurable TOML setting. Reject larger bodies with HTTP `400 Bad Request` and `invalid-login-request`, without attempting IMAP authentication or incrementing the failed-authentication-attempt counter. Enforce the limit regardless of whether a Content-Length is available, after the blocked-IP check under RTCA017.

Use the following JSON login request structure:

```json
{
  "email": "user@example.com",
  "password": "example-password",
  "protocol_version": 1,
  "session_transport": "cookie",
  "client_id": "postela-web"
}
```

The `email`, `password`, and `protocol_version` fields are required. The `client_id` and `session_transport` fields are optional. `session_transport` follows `RTCA014`. Apply the default-domain resolution in `RTCA009` and protocol validation in `RTCA028`. Login does not accept or persist client-specific preference values; these are saved through the independent preference-write operation under `RTDS038`.

 The client must include the positive integer `protocol_version` in the HTTPS login request. **Before attempting user authentication or creating a session**, the backend must compare this revision with its own for exact equality, following `RTCA028`. If `protocol_version` is missing, invalid, or incompatible, reject the login with the structured HTTPS error specified in `RTCA028`; do not authenticate, create a session, or establish a WebSocket.

After successful protocol-revision validation and independent IMAP authentication (`RTCA011`), the backend must ensure that the account has an operational shared IMAP monitoring connection before completing the login, in accordance with `RTCA023`–`RTCA025` and `RTSN003`. If monitoring cannot be made operational, reject the login with the corresponding specific HTTPS error and do not issue a session token or leave a new valid session. Existing session and monitoring-recovery requirements remain unchanged.

After these prerequisites succeed, the backend binds the accepted `protocol_version` to the session. The client then establishes its **one authenticated WebSocket connection for that session**. The session token is validated during the WebSocket handshake and need not be repeated in each subsequent WebSocket message. The backend must also validate the session-bound protocol revision during WebSocket establishment and reconnection; there is **no further protocol greeting or negotiation through the WebSocket**.

**Successful HTTPS login response:** Return HTTP `200 OK` with a JSON object containing the required `email` (the resolved complete account email address under `RTCA009` and `RTCA010`) and `server_config` (the effective client-facing configuration defined below). In `bearer` mode, additionally include the opaque session credential as the required `token` string; in `cookie` mode, omit `token` entirely and deliver the credential only via `Set-Cookie` under `RTCA014`. Do not echo `client_id` in the response: the optional request identifier remains bound to the session according to this requirement.

The successful HTTPS login response must expose three distinct top-level groups: `server_config` (administrator-controlled values relevant to clients that users cannot modify), `user_preferences` (effective account-wide preferences resolved under `RTDS017` and `RTGS002`), and `client_preferences` (existing stored application-specific preferences for the authenticated account and registered application under `RFDS028` and `RTDS038`, without synthesizing missing values). The response groups `user_preferences` and `client_preferences` correspond to their respective SQLite preference objects under `RTDS016` and `RTDS033`, while preserving the approved effective-value resolution and distinct synchronization scopes. If `client_id` is omitted, return `client_preferences: null`. If a valid `client_id` is supplied, return the existing stored preferences for that account and application as a JSON object, or an empty object `{}` if none exist. For an application with no stored preference row, return `{}` without creating a row or triggering rotation. Row creation and capacity enforcement occur only when saving application-specific preferences under `RTDS036` and `RTDS038`.

The examples below abbreviate configuration and account preference values and show an application with no stored preferences.

Cookie-mode response structure:

```json
{
  "email": "user@example.com",
  "server_config": {},
  "user_preferences": {
    "page_size": 50,
    "thread_view": true
  },
  "client_preferences": {}
}
```

Bearer-mode response structure:

```json
{
  "email": "user@example.com",
  "token": "opaque-session-token",
  "server_config": {},
  "user_preferences": {
    "page_size": 50,
    "thread_view": true
  },
  "client_preferences": {}
}
```

**Failed HTTPS login response:** Return the applicable HTTP error status and a JSON object containing the shared `error` object defined in `RTCA029`, with required `code` and optional structured `details`. Do not include `type`, `operation`, or `message`. Preserve the existing HTTP status codes and error semantics, including `RTCA028`.

**HTTP request boundary:** Before reading the login body or initiating IMAP authentication, enforce the accepted method, the public HTTPS scheme, and the authorized Origin policy. Reject unsupported login methods with HTTP `405 Method Not Allowed`, code `method-not-allowed`, and `Allow: POST`. If the public HTTPS scheme cannot be established, return HTTP `403 Forbidden` with code `https-required`. Accept direct TLS or TLS termination reported by a configured trusted immediate reverse proxy through an unambiguous `X-Forwarded-Proto: https` header; internal HTTP from that proxy does not require a separate TLS connection. Reject unauthorized origins with HTTP `403 Forbidden` and code `origin-not-allowed`. Use the existing HTTPS error envelope without `details` for these rejections. Do not increment the failed-authentication-attempt counter. Cross-origin preflight handling belongs to the HTTP routing layer, not the login operation itself.

If the login request violates its input contract, return HTTP `400 Bad Request` with error code `invalid-login-request`. The optional `details.fields` array identifies invalid fields or missing required fields, for example:

```json
{
  "error": {
    "code": "invalid-login-request",
    "details": {
      "fields": ["client_id"]
    }
  }
}
```

Preserve the specific `protocol_version` error codes defined in `RTCA028`. Client-preference write validation belongs to the independent operation under `RTDS038`, not HTTPS login.

If establishing the required IMAP connection during login fails due to DNS resolution, TCP connection, TLS negotiation, or timeout, return HTTP `503 Service Unavailable` with error code `imap-connection-failed`. Keep technical diagnostic details in backend logs. Do not create a session or increment the failed-authentication-attempt counter under `RTCA017`.

If IMAP authentication succeeds but the required monitoring prerequisites in `RTSN003` cannot be satisfied, reject the login with HTTP `503 Service Unavailable` using the following error codes:

| Failure | Error code |
| --- | --- |
| Required IMAP capabilities are unsupported | `imap-unsupported-capabilities` |
| Enabling `CONDSTORE` or establishing the `NOTIFY PERSONAL` subscription fails | `imap-monitoring-failed` |

Neither failure increments the failed-authentication-attempt counter under `RTCA017`.

If a later login prerequisite fails, reject the HTTPS login using the applicable code below and the existing RTCA015 error envelope:

| Failure | HTTP status | Error code |
| --- | --- | --- |
| Required IMAP mailbox inventory for effective special-folder resolution cannot be retrieved | `503 Service Unavailable` | `folder-tree-retrieval-failed` |
| Required account-wide or client-specific preferences cannot be read or resolved | `500 Internal Server Error` | `preferences-read-failed` |
| The SQLite transaction registering the authenticated account or updating its login metadata fails | `500 Internal Server Error` | `login-persistence-failed` |

These failures must not leave a new valid session, issue a session token, or increment the failed-authentication-attempt counter under RTCA017. Keep technical diagnostic details in backend logs. A successfully retrieved mailbox inventory with an unavailable special-folder role is governed by RTGS015–RTGS016 and is not an inventory retrieval failure.

**Residual internal login failures:** If an unexpected internal failure has no applicable specific error code and the final HTTP response has not started, return HTTP `500 Internal Server Error` with code `internal-error`, using the existing envelope without `details`. Never substitute this fallback for a defined specific failure. Log safe diagnostics internally; do not increment the failed-authentication-attempt counter for an internal failure. If a failure is detected after the final response starts, abort the HTTP response rather than attempting to send a second response (close the HTTP/1.x connection or reset the affected HTTP/2 stream). Revoke any newly admitted session whose response delivery fails and reconcile its monitoring resources.

Example (HTTP `409 Conflict` for an incompatible protocol revision):

```json
{
  "error": {
    "code": "incompatible-protocol",
    "details": {
      "client_version": 1,
      "server_version": 2
    }
  }
}
```

**Administrator-controlled client runtime settings:** The successful HTTPS login response must supply a `server_config` object containing the effective WebSocket reconnection policy: `reconnect_attempts` (positive integer, at most three), `reconnect_interval_ms` (positive integer, fixed delay before each attempt), and `connect_timeout_ms` (positive integer, timeout for each connection attempt). These values come from the backend's effective layered administrative configuration, not from account preferences, client-specific stored preferences, or user-editable settings. The frontend must retain the received policy for reconnections even if the backend later becomes unreachable. The same `server_config` object must include `page_size_min` and `page_size_max`, the effective administrator-configured minimum and maximum permitted account `page_size` values defined in `RTGS004`. These are read-only bounds for client-side controls, **not** a user preference; the actual `page_size` remains an account-wide preference, independently validated and enforced by the backend. The same `server_config` must include `search_max_results`, the effective administrator-only limit defined by `[search].max_results` in `RTGS028`, so the frontend can inform users of the advanced-search limit. This value is informational and read-only; it does not permit the user or a request to override the backend-enforced limit. The same `server_config` must include the effective administrator-controlled folder deletion booleans `allow_delete_nonempty_folders`, `allow_recursive_folder_deletion`, and `allow_delete_special_folders` defined in `RTGS027`. These policies are read-only to the client and may be used to adapt its controls; they do not grant permission to delete a particular mailbox. The backend must enforce both these policies and actual IMAP permissions for every operation. The same `server_config` must include `search_sort_by` and `search_sort_direction`, the effective administrator-configured default advanced-search sort field and direction defined in `RTGS026`. These values are read-only defaults; the user may override sorting for an individual search without changing administrator configuration or an account preference. The same `server_config` must include the effective administrator-controlled client-preference storage limits defined in `RTDS034`: `max_preferences_per_client` (shared maximum number of stored keys per account and application and entries submitted in one client-preference save operation), `client_preferences_max_key_chars` (maximum Unicode characters in a preference key), and `client_preferences_max_value_bytes` (maximum serialized JSON bytes per preference value). These are read-only service limits, not preference values, and may be used for client-side prevalidation; the backend remains authoritative for all limits and validation. The same `server_config` object must include `max_attachment_size` and `max_message_size`, the effective administrator-controlled composition limits in bytes defined in `RTCD025`. These are read-only service limits, not preferences, and the backend remains authoritative for their enforcement. The login response must not expose unrelated internal configuration or secrets. Other settings needed by clients must be defined explicitly by their respective functional contracts, rather than automatically disclosing the full TOML configuration.

The backend must continue enforcing session validity and authorization for operations made over an established WebSocket.

The client may optionally provide a stable application identifier (`client_id`) during HTTPS login. If omitted, the session's `client_id` must be `null`; mail functions and reading and saving account-wide `user_preferences` must remain available without it. Saving application-specific `client_preferences` requires a valid session-bound `client_id`; create its preference row if needed during the preference save, subject to the capacity and rotation rules in `RTDS036` and `RTDS038`.

When provided, `client_id` must be a nonempty, case-sensitive ASCII string of **at most 128 characters**, using only letters, digits, periods (`.`), hyphens (`-`), and underscores (`_`). No reverse-domain or other naming convention may be required. An invalid supplied identifier must be rejected as an invalid login request.

The backend must bind the identifier to the authenticated session and keep it **immutable for the lifetime of that session**, including WebSocket reconnections. The WebSocket must inherit it from the session, without relying on an identifier declared in each message. If a client-preference operation supplies an identifier, the backend must reject it unless it matches the session-bound value.

The identifier only distinguishes client applications; it is **not an authentication credential** and must not be treated as an authorization boundary between applications of the same authenticated account. Generic application preference storage is defined in [Functional data storage](../functional/data-storage.md) and [Technical data storage](./data-storage.md).

#### RTCA016 — Browser-origin and request protection

The backend must validate browser WebSocket `Origin` values against explicitly authorized origins and must apply suitable protections against cross-site requests in browser-facing HTTP endpoints, including login.

The design must not rely on TLS or `SameSite` alone as a substitute for origin checks.

**Login CORS:** Reuse the authorized origins under RTCA042. For a valid login preflight (`OPTIONS` with an authorized `Origin`, requested method `POST` and no requested headers other than `Content-Type`), return HTTP `204 No Content` without invoking login authentication, session admission or the failed-authentication limiter. Apply the public HTTPS and trusted-proxy checks to preflight requests too. Do not grant CORS permission to unauthorized origins or invalid preflights. Use `https-required` or `origin-not-allowed` for the corresponding boundary failures, and the existing `invalid-login-request` for malformed or unsupported preflight method/header requests. Allow credentials and return only the explicit authorized origin, `POST`, and `Content-Type` in the applicable CORS allow headers; do not use wildcards. Include the authorized origin and credentials headers on actual authorized HTTPS login responses, including application errors, with `Vary: Origin` and the relevant preflight request headers in `Vary` for preflights. Make `Retry-After` readable cross-origin only when the existing `expose_block_expiration` option is enabled. Preserve cookie `SameSite` restrictions and the rejection of bearer-mode login with an `Origin` header. No additional administrative configuration is required.

An additional independent CSRF token or per-request token rotation is **not required for the initially agreed login-plus-WebSocket flow**. Any future authenticated HTTP operations must receive an appropriate security review.

#### RTCA017 — Login-abuse protection

Limit failed authentication attempts exclusively by client IP address, independently of the email accounts used. Apply the trusted-client-IP identification rules in `RTCA018`.

Use the following administrative TOML defaults:

```toml
[authentication]
max_failed_attempts_per_ip = 3
attempt_window_seconds = 600
block_duration_seconds = 2592000
expose_block_expiration = false
```

When three failed authentication attempts from the same IP address occur within a rolling ten-minute window, block authentication from that IP address for 30 days. The thresholds, counting window and block duration are configurable through the settings above. Attempts made during an active block must not extend its duration. Keep counters and blocks exclusively in memory; restarting Postela clears both. No separate per-account authentication-attempt limit is required.

For login requests from an actively blocked IP, check the block using the trusted client IP under `RTCA018` before processing the login request body or contacting the IMAP server. Reject the request with HTTP `429 Too Many Requests` and error code `authentication-blocked` using the HTTPS error envelope in `RTCA015`. The block applies to authentication, not existing valid sessions. The administrator-only boolean `[authentication].expose_block_expiration` defaults to `false`: do not disclose the remaining block duration by default. When explicitly enabled, include the HTTP `Retry-After` header with the remaining block duration in seconds. Additional network-level blocking may be administered externally using the existing `WARN` logs, without coupling Postela to the operating system firewall.

Only explicit credential rejections by the IMAP server increment the failed-authentication-attempt counter. Connectivity failures, protocol incompatibility, IMAP monitoring failures, and session-limit rejections do not increment this counter. Apply this classification during HTTPS login under `RTCA015`.

Authentication failures must not disclose whether the account exists or the password is incorrect. An explicit IMAP credential rejection returns HTTP `403 Forbidden` with error code `invalid-credentials`, using the HTTPS error envelope in `RTCA015`. Failed authentication attempts and restrictions must be recorded at `WARN` level without exposing credentials.

#### RTCA018 — Trusted client IP identification

When deployed behind a reverse proxy, the backend must accept forwarded client-address information only from proxies explicitly configured as trusted.

Client-supplied forwarding headers from untrusted sources must not be accepted as authoritative, including for login-abuse rate limiting.

### Session lifecycle and limits

#### RTCA019 — Session independent of WebSocket lifetime

The authenticated session must have a lifecycle independent of its WebSocket connection.

An unexpected WebSocket disconnection must not immediately invalidate an otherwise valid session. The client must be able to reconnect using that same session without resending the mail-server password.

#### RTCA020 — Disconnected-session expiration

A session with an active, usable client connection may remain valid while the connection and activity continue.

When its WebSocket disconnects, the backend must **derive the session-retention period automatically** from the effective administrator-configured WebSocket reconnection policy (`RTCA015`, `RTSN014`), rather than exposing a separately configurable retention duration. Since the frontend waits the same fixed interval before **each** reconnection attempt, including the first, the period is calculated as `reconnect_attempts × (reconnect_interval_ms + connect_timeout_ms) + safety_margin_ms`, with all durations in milliseconds. The backend adds a small fixed safety margin to accommodate scheduling and network timing; this margin is an implementation constant, not another administrator setting. The backend does not need a separate retention-versus-retry-budget configuration validation. If the client does not reconnect before the calculated retention period expires, the backend must invalidate the session and release its resources. Browser suspension or prolonged network failure can still outlast this period; a subsequently rejected reconnection must not revive an expired session.

A newly created session awaiting its first WebSocket connection uses `initial_connection_window_ms = connect_timeout_ms + retention_ms`, where `retention_ms` is the derived disconnected-session retention period above. This provides one initial connection attempt plus the full retry budget without introducing another TOML setting. If the first connection is not established within that window, invalidate the session and release its resources. After the first successful attachment, subsequent disconnections use only the disconnected-session retention period.

A valid reconnection must not create or count as a second session.

#### RTCA021 — Session invalidation and backend restart

Explicit logout must immediately invalidate **only the session being logged out**, including its token and WebSocket, without affecting other sessions of the same account.

**Explicit logout contract:** Use the existing authenticated WebSocket with the standard request envelope under `RTCA027`:

```json
{
  "type": "request",
  "operation": "logout"
}
```

The operation takes no parameters and applies only to the session bound to the connection. Invalidate the session and its token immediately, release its resources in accordance with the shared-account ownership rules, and close its WebSocket. No separate HTTPS logout endpoint is required. If the WebSocket cannot be recovered, local logout and independent backend session expiration remain governed by `RTSN016` and `RTCA020`.

**Successful logout response:** Use the standard response envelope in `RTCA027` with an explicit positive confirmation:

```json
{
  "type": "response",
  "operation": "logout",
  "result": {
    "type": "success"
  }
}
```

`result.type: "success"` confirms that the logout has completed successfully. A missing response or a non-success result is not a positive confirmation of logout. The standard operation-error contract remains unchanged.

**Explicit logout sequence:** First invalidate the session and its token; then send the successful response with `result.type: "success"` over the existing WebSocket; finally close that WebSocket using the already defined session-invalidation close code `4001` under `RTSN015`. The positive response must not be sent before the session and token have actually been invalidated.

**Communication failure during explicit logout:** If the WebSocket disconnects after the user requests logout but before the client receives `result.type: "success"`, the client must end its local session without attempting to reconnect. The missing positive operation response must not be treated as confirmation of successful remote logout. If the backend has not already invalidated the session, it independently expires it under the disconnected-session retention policy in `RTCA020`. This explicit user-requested logout case is an exception to automatic WebSocket reconnection under `RTSN014`–`RTSN015`.

The backend must not persist sessions or session tokens for restoration after a process restart. **Restarting the backend invalidates all existing sessions**, and clients must authenticate again.

When the backend detects an invalid or expired session on an **established WebSocket**, it must communicate definitive session invalidation using close code `4001` under `RTSN015`, when that close frame can be delivered. A client that reliably receives this code must end its local session without attempting WebSocket reconnection.

When a client attempts to **establish or reestablish** a WebSocket using an invalid or expired session, the backend must reject the handshake. The client cannot rely on receiving a `4001` WebSocket close frame or a readable authentication error from a rejected handshake. If the client cannot determine the rejection cause, it must apply the unexpected-disconnection retry policy under `RTSN014` and, if attempts fail, return to login under `RTSN016`. If session invalidation is already reliably known from a prior definitive signal, further retries are unnecessary.

An HTTPS operation using an invalid session must return an explicit authentication/session error through HTTPS. None of these cases permits an expired session to be revived.

#### RTCA022 — Global and per-account session limits

The backend must enforce configurable limits on:

- Total simultaneously valid sessions: `max_sessions`.
- Simultaneously valid sessions per email account: `max_sessions_per_account`.
- An optional per-account override of the general per-account limit.

Use the following initial administrative TOML defaults:

```toml
[sessions]
max_sessions = "auto"
max_sessions_per_account = 3
```

The default per-account limit is three sessions. The global `max_sessions` defaults to `"auto"` under `RTCA007`; per-account limits remain explicit numeric values. An optional exception is configured as follows:

```toml
[mail.accounts."user@example.com"]
max_sessions = 10
```

An account-specific `max_sessions` overrides only `sessions.max_sessions_per_account`, never the global `sessions.max_sessions` limit.

Valid but temporarily disconnected sessions must count toward these limits until they reconnect or expire. Requests to create sessions beyond a limit must be rejected with a specific error without terminating existing sessions.

Use the HTTPS login error envelope in `RTCA015` for these rejections:

| Limit reached | HTTP status | Error code |
| --- | --- | --- |
| Global session limit | `503 Service Unavailable` | `global-session-limit-reached` |
| Per-account session limit (including any account-specific override) | `409 Conflict` | `account-session-limit-reached` |

Only disclose a per-account session-limit rejection after successful IMAP credential validation under `RTCA011`, so that unauthenticated clients cannot obtain information about an account's active sessions. Neither rejection terminates existing sessions or increments the failed-authentication-attempt counter under `RTCA017`.

These session limits replace the previously considered independent global WebSocket-connection limit; reconnection of an existing session must not consume an additional session slot.

### Shared mail monitoring

#### RTCA023 — Shared persistent IMAP monitoring by account

All valid sessions for the same email address must share **one persistent IMAP monitoring connection for that account**, not one connection per session.

The backend must process shared-account monitoring events and distribute resulting state updates and any separate user-facing event notifications only to sessions authorized for the corresponding account. Each client session retains its own WebSocket and independent presentation context under `RTSN008`.

Connection establishment and the `NOTIFY PERSONAL` / `CONDSTORE` implementation are specified in [RTSN001–RTSN006](./sync-and-notifications.md).

#### RTCA024 — Shared-monitoring credential ownership

Each session must be independently authenticated even when its account already has a monitoring connection.

If the session whose credentials were used for shared monitoring ends, other valid sessions of the same account must remain operational. The backend must be able to continue or reestablish monitoring using credentials held for another valid session of that account.

The backend must not retain credentials from an invalidated session solely to keep monitoring alive when another valid session can supply them.

#### RTCA025 — Monitoring-connection lifetime

The shared monitoring connection must be operational before the first session requiring supervision completes its HTTPS login, as specified in `RTCA015` and `RTSN003`. Additional successful logins reuse the same operational monitoring connection; they must not create another persistent connection for the account. If an additional login independently validates its credentials while the shared monitoring connection is undergoing recovery under `RTSN012`, wait for the outcome of that existing recovery process before completing login. If monitoring is restored, continue the login subject to its remaining prerequisites. If the recovery attempts are exhausted, reject the pending login with HTTP `503 Service Unavailable` and `imap-monitoring-failed` under `RTCA015`, without issuing a session token or leaving a new valid session. Do not start a parallel recovery process or reset the existing attempt counter.

It must remain available while at least one valid session still requires it, including sessions retained during the agreed WebSocket reconnection period.

When the last valid session expires or logs out, the backend must close the account's persistent monitoring connection and release credentials and resources associated with that account.

Final monitoring failures and the affected-session recovery policy are specified in [RTSN011–RTSN017](./sync-and-notifications.md).

### Client communication protocol

#### RTCA026 — Framework-independent WebSocket protocol

The backend must expose a **bidirectional JSON protocol over WebSocket**. A session must use a single WebSocket for application requests, responses, and asynchronous notifications across modules.

No frontend framework, including Vue, React, or Angular, may be assumed by the backend protocol.

#### RTCA027 — Request, response, and notification envelopes

The WebSocket protocol must support these message categories:

- **Request:** a JSON object with `type: "request"` and an `operation` name. Include the `params` object when the operation requires parameters; for operations requiring no parameters, `params` is optional and may be omitted.
- **Client context message:** a JSON object with `type: "context"` and required `data` containing an active context object or `null`. It communicates the session's current presentation context under `RTSN008`, independently of the request/response operation envelope. Newly authenticated sessions start with every context flag disabled; temporary IMAP or WebSocket reconnections preserve the flags and active listing parameters of existing valid sessions under `RTSN017`. `null` disables context-dependent automatic data updates, not authentication, account monitoring, or context-independent notifications. The initial active-context object contains the independent boolean flags `folder_tree`, `folder_list`, and `quota` defined in `RTSN008`; multiple flags can be enabled simultaneously. Each valid message replaces all previous context flags. Every supported flag is required in an object and must be a JSON boolean; `data: null` is equivalent to all flags being `false`. Successful context updates do not produce a response or acknowledgement. Enabling a context flag does not initiate a data query or initial snapshot; explicit retrieval remains a separate operation under `RTSN008`. Invalid context messages are rejected atomically without changing the previous context, with `{ "type": "error", "code": "invalid-context" }` under `RTSN008`. Malformed JSON retains the `invalid-json` contract.
- **Response:** a JSON object with `type: "response"`, the corresponding `operation`, and a required `result` object containing `type` (`success`, `warning`, or `error`), `code` (a string or array of strings) when required, and optional `data`. All identifiable WebSocket requests use this response envelope; there are no successful retrieval exceptions or root `error` objects. No universal request identifier is required.
- **Backend-pushed state update:** an asynchronous JSON object whose `type` identifies the updated data category and whose `data` contains the current state needed by the client, without requiring a preceding request. Preserve the existing `folder_tree`, `message_list`, `thread_list`, and `quota` push envelopes. Session capability snapshots and changes use `session_capabilities` and `session_capabilities_changed` under RTCA043. Explicit retrieval uses the response envelope, reusing the underlying data schema.
- **Supplemental folder change event:** an asynchronous JSON object whose specific `type` identifies a confirmed folder change and whose `data` contains the affected paths. Under `RTSN006`, `folder_created`, `folder_deleted`, and `folder_renamed` are sent **in addition to** the complete refreshed folder tree, to sessions authorized for the account whose current context requires the folder tree, regardless of which folder they are viewing. These events are not user-facing `info`/`warning`/`error` notifications and do not require a separate client fetch.
- **Asynchronous notification:** an independent JSON object with required root fields `type` (severity: `"info"`, `"warning"`, or `"error"`) and `code` (stable event identifier), plus optional `data` for structured context. Notifications have **no `message` field**. The backend decides severity; the frontend chooses the localized display text by `code` and presentation by `type`. Notifications do not replace backend-pushed state updates or require a frontend refresh request.

**Approved frontend request envelope:**

```json
{
  "type": "request",
  "operation": "search",
  "params": {
    "folders": ["INBOX"]
  }
}
```

This example illustrates **only the envelope**, not a complete valid advanced-search request; `RTRM014` additionally requires effective search criteria. The `type` discriminates the message category, `operation` identifies the requested operation, and `params`, when supplied, is its JSON object of parameters. Requests for operations without parameters may omit `params`, as illustrated by `logout` in RTCA021.

**Approved backend response envelope:**

Successful operation without data:

```json
{"type":"response","operation":"mark_folder_as_read","result":{"type":"success"}}
```

Successful retrieval:

```json
{
  "type": "response",
  "operation": "search",
  "result": {
    "type": "success",
    "data": {"messages": [], "total_results": 0, "page": 1, "total_pages": 0}
  }
}
```

Partial result:

```json
{
  "type": "response",
  "operation": "search",
  "result": {
    "type": "warning",
    "code": "search-incomplete",
    "data": {"messages": [], "total_results": 0, "page": 1, "total_pages": 0, "failed_folders": [{"folder":"Archive"}]}
  }
}
```

Failed operation:

```json
{"type":"response","operation":"search","result":{"type":"error","code":"invalid-search-criteria"}}
```

All responses contain a required result object. Its required type is success for complete success, warning for partial success or recoverable secondary failures, and error for failure or unconfirmed outcomes without confirmed usable success. Code is required for warning and error; omit it for success unless an operation explicitly defines a success code. Represent a single code as a string and multiple codes as an array of strings, without designating a primary code. This union applies to request-bound `result.code`, not the root `code` of independent notifications or HTTP error envelopes. Data is optional and contains the existing operation-specific payload or structured error context. Do not include redundant success booleans or a root error field. Operation-specific business data (including counts and actual message flags) retains its types and meaning. See RTCA029 for multiple warning conditions and cached partial results.

**Explicit retrieval versus asynchronous state updates:** Explicit folder-tree, quota and folder-message queries return the common response envelope, putting the corresponding state payload into result.data. Preserve the existing push data schemas for independent updates: folder_tree, message_list, thread_list and quota. For get_folder_messages only, include result.data.mode as "message_list" or "thread_list" to distinguish the effective listing mode; the remaining data fields match the existing listing payload. Automatic updates still identify the listing mode by the outer message type. Do not change the push payload or require a frontend fetch after a push. Explicit queries remain independent of enabled automatic-update contexts.

**Supplemental folder change event envelopes (approved under `RTSN006`):**

Confirmed creation:

```json
{
  "type": "folder_created",
  "data": {
    "path": "INBOX/Proyectos"
  }
}
```

Confirmed deletion:

```json
{
  "type": "folder_deleted",
  "data": {
    "path": "INBOX/Proyectos"
  }
}
```

Confirmed rename:

```json
{
  "type": "folder_renamed",
  "data": {
    "old_path": "INBOX/Proyectos",
    "new_path": "INBOX/Trabajo"
  }
}
```

All three event types use the **same corresponding payload for every authorized session whose current context requires the folder tree**, independently of its active folder. They supplement, rather than replace, the complete folder-tree state update. **For each confirmed creation, deletion, or rename, first obtain the complete updated tree, then send the corresponding event before the full tree update over each receiving session's WebSocket, preserving that order per session.** If the tree cannot be retrieved, send neither the specific event nor a replacement tree; emit only the asynchronous error notification with the actual retrieval failure's specific code under `RTSN006`. Folder subscription-only changes are communicated **only** via the refreshed folder tree and have no supplemental subscription event. Emit `folder_created` **only when creation is reliably confirmed**; an isolated unsolicited IMAP `LIST` response is not proof of creation. The `folder_renamed` contract above describes a confirmed rename; it does not establish additional field-change event contracts.

**Asynchronous notifications (illustrative examples):**

Information (only when the new-mail arrival is reliably established):

```json
{
  "type": "info",
  "code": "new-mail",
  "data": {
    "folder": "INBOX"
  }
}
```

Warning (a special-folder assignment became unavailable independently of an explicit request):

```json
{"type":"warning","code":"special-folder-unavailable","data":{"roles":["archive"]}}
```

Error (an automatic folder-list refresh fails because the folder no longer exists, under RTRM006):

```json
{
  "type": "error",
  "code": "folder-not-found"
}
```

**Distinguish backend-pushed state updates from notifications.** State updates retain their own update-specific `type` with refreshed values in `data`. Notifications use only the three severity types `info`, `warning`, or `error` with their **specific `code` at the root**; optional `data` holds contextual values, not the code or localized text. Notification payloads must not include `message` or the previously used `warning` wrapper. The backend must keep the meaning and emission conditions of each notification code documented. Frontends own localized strings, and diagnostic details belong in backend logs.

A single IMAP change may produce one or more state updates and, only when justified, an independent user-facing notification. A notification never obliges the frontend to refetch state. The examples demonstrate the envelope and known use cases, not a complete catalog of codes or operation-specific `data` contracts.

**Do not require `request_id` or another universal request identifier in the initial protocol solely to correlate requests and responses.** This does not prohibit identifiers if a concrete operation or the finalized transport protocol establishes a justified need.

**Dispatch each valid response as soon as its result or error is available.** Do not impose a separate FIFO response-order requirement or hold a completed response solely to wait for another request. A newer replaceable query may supersede an older query's response under `RTCA030`–`RTCA031`; accepted side-effecting operations remain protected by their execution queue in `RTCA033`. Operation warnings are contained in the response itself; no response-and-warning adjacency rule is needed. The bounded technical outbound WebSocket queue under `RTCA034` remains independent of application-level response ordering.

The `operation` name identifies the active replaceable query within its authenticated session; the latest query of that operation supersedes earlier unfinished queries of the same operation, regardless of `params`. Independent operations may complete and respond out of order. Cross-operation exclusions, if needed, must be specified explicitly for the affected operations rather than assumed globally.

**Handling invalid client requests:**

1. If a valid JSON request identifies an `operation` but the operation is **unknown**, return `type: "response"`, `operation: "unknown"`, `result.type: "error"`, and `result.code: "unknown-operation"`. For a recognized operation with **invalid** `params`, return the recognized operation name, `result.type: "error"`, and `result.code: "invalid-params"` unless a more specific documented validation code applies, in which case use that code and its established data contract. Omit `result.data` for `unknown-operation` and `invalid-params`. Do not execute the invalid request; the error does not by itself close the WebSocket or invalidate the authenticated session.
2. If the incoming message is **not valid JSON**, or a message of `type: "request"` cannot identify its `operation` because that field is missing, send a standalone asynchronous notification with `type: "error"` and the appropriate root `code`, rather than fabricating a response bound to an unknown operation. Use the distinct codes `invalid-json` and `missing-operation` for these respective cases, and include contextual `data` only if useful. Do not send a `message` field.
3. If an otherwise valid JSON message has a missing or unrecognized root `type`, send the independent notification `{ "type": "error", "code": "invalid-message-type" }` without `data`. Do not execute the message.
4. Keep the WebSocket and valid authenticated session open for these ordinary protocol/request-validation failures. Existing security, session-expiration, and protocol-version rules may independently require disconnecting; this rule must not override those conditions.
5. Ensure the client receives error information instead of waiting indefinitely for an invalid request to succeed. Neither kind of validation failure requires a `request_id`.

**Unknown-operation response example:**

```json
{
  "type": "response",
  "operation": "unknown",
  "result": {
    "type": "error",
    "code": "unknown-operation"
  }
}
```

**Invalid-parameters response example:**

```json
{
  "type": "response",
  "operation": "get_folder_messages",
  "result": {
    "type": "error",
    "code": "invalid-params"
  }
}
```

**Approved malformed-request error notification example:**

```json
{
  "type": "error",
  "code": "invalid-json"
}
```

For a request missing its operation name, use the same `type: "error"` with `code: "missing-operation"`. The optional `data` can carry structured context, but no diagnostic or user-facing message string.

**RTCA027 is complete for the approved scope.** Request, response, client context, asynchronous backend-pushed state update, supplemental folder change event, and the unified `info`/`warning`/`error` notification envelopes are defined above, together with the agreed per-session query supersession and response dispatch rules. Context message validation and failure handling are defined in `RTSN008`. Operation-specific payloads and event types remain governed by their respective requirements; additional cross-operation exclusions, if needed, must be specified for those operations.

#### RTCA028 — Protocol revision validation during HTTPS login

**Maintain two independent versions:**

1. The **Postela application/release version** uses semantic versioning (`MAJOR.MINOR.PATCH`). Improvements and releases that do not alter the communication contract leave the protocol revision unchanged.
2. The **client–backend communication protocol revision** is a **positive, sequential integer** (`1`, `2`, `3`, …), independent of the Postela release version. Increment it whenever the communication contract changes, whether that change is small, additive, or breaking. Do not classify protocol changes as major, minor, or patch.
3. Each deployed backend release exposes **one current protocol revision and one implementation of its business logic**. Do not maintain parallel historical protocol implementations or version-dependent business logic simply to support older clients.
4. **Accept a client only when its protocol revision matches the backend's revision exactly.** Any different revision is incompatible, regardless of whether it is older or newer; the client must update to use the current contract. No backward-compatibility guarantee, adapter, or multi-version negotiation is required.
5. If a concrete future requirement justifies backward compatibility, evaluate an explicitly scoped protocol-boundary adapter separately rather than introducing multiple versions of business logic in advance.

**HTTPS login protocol validation:**

1. The client must provide its protocol revision as a **positive JSON integer** named `protocol_version` in the existing HTTPS login request, alongside the authentication data and any optional `client_id` defined by `RTCA015`. Example of the additional field only: `{ "protocol_version": 1 }`; this example is **not** the complete login request.
2. **Before user authentication and session creation**, the backend must compare `protocol_version` with its current revision for **exact equality**.
3. When revisions differ, return a structured **HTTPS login error** with the shared error fields: the stable `code: "incompatible-protocol"` and `details` containing integer `client_version` and `server_version`. Do not send a `message` string; the frontend supplies localized text for the code. For example, the error object:

   ```json
   {
     "code": "incompatible-protocol",
     "details": {
       "client_version": 1,
       "server_version": 2
     }
   }
   ```

4. For this error, return **HTTP 409 Conflict** with the structured `incompatible-protocol` error object specified above. The frontend must distinguish this from invalid credentials, inform the user that the client needs updating, and must not retry the same incompatible login automatically. **Do not authenticate the user, create a session, or open a WebSocket.** The enclosing HTTP login error response format remains governed by the HTTP authentication contract.
5. Once compatibility and authentication succeed, **bind the accepted protocol revision to the authenticated session**. Validate it when the session is used to establish or reestablish its WebSocket. A WebSocket reconnect using a still-valid session must not require sending credentials or negotiating the protocol again; a session-bound mismatch must prevent WebSocket establishment without changing the existing session-expiration and revocation policies.
6. **Do not use the former WebSocket negotiation messages `protocol_hello` or `protocol_ready`**. No WebSocket negotiation timer or pre-operation greeting is needed: the client opens its authenticated WebSocket only after successful HTTPS login.

**Missing or invalid protocol revision in the HTTPS login request:**

- Return **HTTP 400 Bad Request** with the stable error code `invalid-protocol-version` when `protocol_version` is **absent**, is not a JSON integer (for example `"1"`), or is not a positive integer (for example `-1` or `0`).
- Distinguish invalid inputs from a **valid positive integer that differs from the server revision**: the latter remains **HTTP 409 Conflict** with `incompatible-protocol`.
- In all these cases, reject the request **before authenticating the user** or creating a session; do not establish a WebSocket. Use the existing structured HTTP login error response contract.

**RTCA028 is complete for the approved scope.** The independent version numbers, exact-match revision validation during HTTPS login, structured HTTP 400/409 errors, and session-bound WebSocket compatibility checks are defined. General HTTPS login envelopes and other authentication details remain governed by their corresponding requirements.

#### RTCA029 — Consistent operation outcomes, notifications and session failures

Use stable language-independent codes, documented in the relevant operation requirements and indexed in the [shared result and notification code catalog](result-codes.md). The operation requirements remain authoritative for code applicability and payloads. The same concrete failure uses the same code in a request-bound result or a backend-initiated notification.

**WebSocket operation results:**

- Complete success: result.type is success; include result.data only when the operation returns useful data.
- Partial success or recoverable secondary failure: result.type is warning, result.code identifies the condition, and optional result.data contains both confirmed operation results and relevant warning context. Do not report unconfirmed changes as successful.
- Complete failure or an uncertain outcome with no confirmed usable success: result.type is error, result.code identifies the failure or uncertainty, and optional result.data contains the structured error context. Never include a root error object in an identifiable WebSocket operation response.

A warning caused by executing a request is part of that response, not a separate notification. For a single applicable code, return `result.code` as a string. For multiple applicable codes, return `result.code` as an array of strings containing all applicable codes; none is designated primary. The same code representation is available to request-bound error results. Reserve `result.data` for operation results and documented contextual fields; do not use `result.data.warnings` to carry additional warning codes. Do not emit duplicate standalone notifications for these operation outcomes.

Example with multiple warnings:

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "warning",
    "code": [
      "sent-copy-save-failed",
      "draft-delete-failed",
      "original-answered-update-failed"
    ]
  }
}
```

**Independent asynchronous notifications:** Preserve the root type (info, warning or error), code and optional data envelope in RTCA027. Use it for independently detected events and failures of automatic retrieval, and for malformed or unidentifiable requests as already specified. State updates retain their own envelopes. Do not change the scope or routing of these communications.

**HTTPS errors:** Retain the existing HTTP status codes and HTTP JSON error envelope, with a required error.code and optional error.details. The WebSocket result migration does not change HTTPS login, download or other HTTP contracts. No response or notification contains a localized message field; the frontend localizes codes, and technical diagnostics stay in logs.

**Cached partial results:** Report newly detected partial search failures in the response that performs the search or regenerates invalidated results. Later requests successfully serving a page from the same cached incomplete result use success for the page retrieval and do not repeat the earlier warning; the frontend retains the known incomplete-search state until a new search or regeneration replaces it. A new execution with partial failures returns warning again. Preserve cached completeness information and existing invalidation rules; reporting an outcome does not itself invalidate a search cache.

An ordinary operation failure must not terminate other requests, the authenticated session, or its WebSocket. Invalid or expired sessions require recognizable session failure and definitive disconnection under the existing session rules.

#### RTCA030 — Per-session query supersession and side-effecting operations

Distinguish **replaceable query results** from **side effects that must be preserved**, applying request supersession within the same authenticated client session only. Requests from one session must not supersede work from another session of the same account.

- **Queries of the same operation:** the newest frontend request supersedes earlier unfinished queries with the **same `operation` name**, even when their `params` differ. Discard superseded pending query work immediately; request cancellation of work in progress when feasible, and suppress obsolete results even if cancellation cannot interrupt execution. Process the latest request as soon as resources permit.
- **Independent operations:** requests for different operations do not supersede one another by default; execute them subject to resource limits and **send each valid response as soon as available**, without waiting for another operation to finish. If two distinct operations must exclude or supersede one another, define that relationship explicitly for those operations.
- **Side-effecting operations:** retain the per-session FIFO **execution queue** under `RTCA033`. Do not cancel an accepted state-changing action or lose track of its outcome merely because another request arrives. Its result or error is eligible for transmission as soon as the operation completes; there is **no additional FIFO response queue**.
- **Mixed read-and-write operations:** a newer request can supersede an obsolete **display/query result** from the same operation, but cannot undo or interrupt an already initiated side effect. Separate the cancelable display phase from admission and safe completion of each state-changing phase; established synchronization and error-reporting requirements remain applicable. `read_message` and `read_thread` are read-only under `RTRM008`–`RTRM010` and the effective `mark_as_read` preference rules: the frontend requests any flag change separately via the explicit side-effecting `set_message_flags` operation under `RTRM010`.

Backend-originated notifications and account monitoring are independent of frontend query supersession. Continue enforcing configurable resource-concurrency limits and timeouts, with isolated session state and coordinated shared resource/WebSocket access. Classify operations and any cross-operation exclusions explicitly as their protocol contracts are defined; no global client-request cancellation stream is assumed.

**RTCA030 is complete for the approved scope.** Its general per-session supersession, execution, side-effect preservation, and response dispatch rules are established. Classify each concrete operation and any necessary cross-operation exclusions in that operation's own protocol contract; do not maintain a duplicate classification inventory here.

#### RTCA031 — Automatic cancellation of superseded queries

The initial protocol must **not require a separate client-initiated cancellation command** or a cancel request keyed by a request identifier. Instead, receipt of a newer replaceable query automatically supersedes earlier unfinished queries of the **same `operation` in that session**, as established in `RTCA030`. Any additional exclusions between distinct operations require their own explicit definition.

The backend must remove obsolete pending queries, request cancellation of obsolete running work where feasible, and suppress their obsolete display results even if the underlying work cannot be interrupted. Bound remaining work using resource and operation timeouts. **Never cancel an accepted side effect via query supersession**; separate obsolete display results from any side effects that have already started. An explicit cancellation protocol can be reconsidered only if a concrete later need justifies it.

**RTCA031 is complete for the approved scope.** Query supersession automatically cancels obsolete pending work, requests cancellation of running work where feasible, and suppresses obsolete display responses. No separate frontend cancellation command or request identifier is required; accepted side effects remain protected under `RTCA030`.

### Operation concurrency and backpressure

#### RTCA032 — Per-session IMAP operation concurrency

Each session must have a configurable maximum number of **simultaneous on-demand IMAP connections used for mail operations**. The limit is configured as `[imap].max_connections_per_session`, defaulting to `"auto"` under `RTCA007`.

```toml
[imap]
max_connections_per_session = "auto"
```

These connections are separate from the shared persistent account-monitoring connection, which is excluded from this limit.

An operation must release its IMAP connection when it completes or times out.

**RTCA032 is complete for the approved scope.** The per-session configurable concurrency limit, exclusion of the shared account-monitoring connection, and connection-release rules are established. The configuration key and default are defined above; the automatic sizing formula remains to be determined using implementation and performance evidence.

#### RTCA033 — Bounded per-session queue for side-effecting operations

Maintain a **FIFO execution queue per authenticated session for accepted side-effecting operations**, preserving their arrival order. A later frontend request must not supersede, reorder, or discard an accepted state-changing operation merely because it is older. Execute queued operations in order subject to available resources and the established safe completion/uncertain-outcome rules. **Do not impose a separate FIFO queue on their responses:** send each result or error when the operation completes, subject only to the technical outbound queue in `RTCA034`.

Keep queue capacity and maximum waiting time administrator-configurable. The capacity defaults to `"auto"` under `RTCA007`; the waiting time does not accept `auto`. Use the following administrative TOML defaults for the operation queue and the outbound WebSocket queue under `RTCA034`:

```toml
[queues]
max_pending_operations = "auto"
max_pending_responses = "auto"
max_wait_seconds = 15
```

`max_pending_operations` limits the pending side-effecting operations per session. `max_pending_responses` limits pending outbound WebSocket messages per session, including notifications. `max_wait_seconds` limits the time an operation may spend waiting in the queue before execution starts; it does not limit execution duration. The initial waiting-time default is 15 seconds, subject to performance testing. Reject an operation with `result.type: "error"` and `result.code: "operation-queue-full"` if the per-session operation queue has reached its capacity and the operation cannot be accepted. If an accepted queued operation exceeds its maximum permitted waiting time before execution starts, return `result.type: "error"` and `result.code: "operation-queue-timeout"`. Both responses use the requested operation name and omit `result.data`. In either case execution has not started; do not execute the rejected or expired operation later. Do not silently drop an accepted operation in favor of a newer one. The previously approved WebSocket-disconnection handling in `RTCA035` remains in force.

Example:

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "operation-queue-full"
  }
}
```

**Replaceable queries must not accumulate in this FIFO execution queue.** When resource limits prevent immediate execution, retain only the latest still-relevant query for the same `operation` within the session; remove superseded pending queries and cancel running ones where feasible under `RTCA030`–`RTCA031`, without interrupting an already started side effect. Queries of distinct independent operations remain subject to resource limits without superseding one another.

No session's queued work may directly block or exhaust another session's independent queue.

**RTCA033 is complete for the approved scope.** The bounded, per-session FIFO execution queue for accepted side-effecting operations, identifiable capacity/timeout errors, separation from replaceable queries and outbound responses, and isolation between sessions are established. The automatic capacity formula remains to be determined using implementation and performance evidence; the initial wait-time default is defined above.

#### RTCA034 — Bounded outbound WebSocket queues

Each connected session must have its own **bounded outbound WebSocket queue**, with configurable capacity `[queues].max_pending_responses`, defaulting to `"auto"` under `RTCA007` and configured as specified in `RTCA033`.

A slow or unresponsive client must not block IMAP notification processing or message delivery to other sessions.

When its outbound queue reaches the defined limit, close only the affected WebSocket using the standard WebSocket close code `1011` (Internal Error). Its authenticated session must remain eligible for reconnection until the configured expiration time. The frontend follows the existing reconnection policy under RTSN014–RTSN015 without automatically resending pending requests. Do not introduce an additional application-defined close code.

After reconnection, the backend refreshes only enabled contexts with pending updates, as defined in `RTSN017`. Mark affected contexts as pending when delivery of their automatic state updates is uncertain. Do not persist or replay missed notifications or outbound payloads.

**RTCA034 is complete for the approved scope.** Outbound WebSocket queues are bounded and isolated per connected session; exceeding capacity closes only the affected WebSocket while preserving the authenticated session for reconnection. Clients receive current data for pending enabled contexts after reconnecting under `RTSN017`, without server-side replay of missed notifications. The automatic queue-capacity formula will be set using implementation and performance evidence.

#### RTCA035 — Outstanding work after WebSocket loss

If a WebSocket disconnects unexpectedly:

- IMAP operations already executing may finish or run until their timeouts.
- Queued operations for that disconnected client must be discarded.
- The backend must not automatically replay outstanding requests when the client reconnects.
- Operations with uncertain side effects, especially sending a message, **must not be automatically repeated**, to avoid duplicate actions.

The backend recovers pending context-dependent state after reconnection as specified in [RTSN017](./sync-and-notifications.md); reconnecting alone does not require refreshing unchanged state.

**RTCA035 is complete for the approved scope.** Work already executing may finish within its timeouts; queued work for the disconnected client is discarded, and the backend does not replay outstanding requests after reconnection. Operations with uncertain side effects must never be automatically repeated. The recovered client receives pending context-dependent updates according to `RTSN017`, without adding a separate request-recovery mechanism.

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

## Boundaries and deferred decisions

- **Sync and notifications (`RTSN`):** IMAP capability requirements, `NOTIFY PERSONAL` / `CONDSTORE`, parsing unsolicited events, three-attempt reconnection behavior, controlled close reasons, and state restoration are defined in the [sync and notifications document](./sync-and-notifications.md). RTCA defines shared-account session and resource ownership; it does not replace RTSN.
- **Data storage:** the storage model for Postela's own application data belongs to the Data storage requirements. Mail messages must not be persisted by Postela.
- **Mail operations:** message retrieval, modification, and sending belong to their respective requirements groups, and must follow the session and resource limits defined here.
- **Automatic mail processing:** ManageSieve support is deferred beyond the initial release, as recorded in [Automatic mail processing](../functional/automatic-mail-processing.md). Neither ManageSieve integration nor a plugin architecture is required for the initial core; these will be designed when the deferred feature is undertaken.
- **Administrative configuration is complete for the approved requirements scope.** Configuration keys, defaults and precedence are established in RTCA and the respective technical requirements. Resource-sizing formulas and implementation-dependent values are deferred to implementation and testing.
- **Not yet fixed:** resource-sizing formulas and remaining implementation-dependent retry, timeout and keepalive durations; protocol fields and error codes not already defined by the respective requirements. Preserve the approved WebSocket close codes and derived disconnected-session retention policy. Resolve remaining details when they materially affect implementation, using testing evidence for performance-dependent values.
