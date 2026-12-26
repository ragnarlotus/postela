# Authentication, sessions and shared monitoring

**Group:** `RTCA`

Part of [Core architecture](./core-architecture.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTCA010 — Email address as account identifier](#rtca010--email-address-as-account-identifier)
- [RTCA011 — Independent IMAP authentication per login](#rtca011--independent-imap-authentication-per-login)
- [RTCA012 — In-memory credential handling](#rtca012--in-memory-credential-handling)
- [RTCA013 — Opaque session tokens](#rtca013--opaque-session-tokens)
- [RTCA014 — Session-token transport](#rtca014--session-token-transport)
- [RTCA015 — Authentication flow and WebSocket establishment](#rtca015--authentication-flow-and-websocket-establishment)
- [RTCA016 — Browser-origin and request protection](#rtca016--browser-origin-and-request-protection)
- [RTCA017 — Login-abuse protection](#rtca017--login-abuse-protection)
- [RTCA018 — Trusted client IP identification](#rtca018--trusted-client-ip-identification)
- [RTCA019 — Session independent of WebSocket lifetime](#rtca019--session-independent-of-websocket-lifetime)
- [RTCA020 — Disconnected-session expiration](#rtca020--disconnected-session-expiration)
- [RTCA021 — Session invalidation and backend restart](#rtca021--session-invalidation-and-backend-restart)
- [RTCA022 — Global and per-account session limits](#rtca022--global-and-per-account-session-limits)
- [RTCA023 — Shared persistent IMAP monitoring by account](#rtca023--shared-persistent-imap-monitoring-by-account)
- [RTCA024 — Shared-monitoring credential ownership](#rtca024--shared-monitoring-credential-ownership)
- [RTCA025 — Monitoring-connection lifetime](#rtca025--monitoring-connection-lifetime)

## Technical requirements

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

**Execution classification:** Logout is immediate session termination, not a queued mail side effect under RTCA033. Revoke the exact authenticated session without waiting for queued operations or an IMAP operation reservation. Discard its unstarted work and cancel obsolete display work. Already initiated side effects may finish or reach their timeouts; do not interrupt or replay them because of logout. Other sessions are unaffected.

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

