# Client protocol, concurrency and backpressure

**Group:** `RTCA`

Part of [Core architecture](./core-architecture.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTCA026 — Framework-independent WebSocket protocol](#rtca026--framework-independent-websocket-protocol)
- [RTCA027 — Request, response, and notification envelopes](#rtca027--request-response-and-notification-envelopes)
- [RTCA028 — Protocol revision validation during HTTPS login](#rtca028--protocol-revision-validation-during-https-login)
- [RTCA029 — Consistent operation outcomes, notifications and session failures](#rtca029--consistent-operation-outcomes-notifications-and-session-failures)
- [RTCA030 — Per-session query supersession and side-effecting operations](#rtca030--per-session-query-supersession-and-side-effecting-operations)
- [RTCA031 — Automatic cancellation of superseded queries](#rtca031--automatic-cancellation-of-superseded-queries)
- [RTCA032 — Per-session IMAP operation concurrency](#rtca032--per-session-imap-operation-concurrency)
- [RTCA033 — Bounded per-session queue for side-effecting operations](#rtca033--bounded-per-session-queue-for-side-effecting-operations)
- [RTCA034 — Bounded outbound WebSocket queues](#rtca034--bounded-outbound-websocket-queues)
- [RTCA035 — Outstanding work after WebSocket loss](#rtca035--outstanding-work-after-websocket-loss)

## Technical requirements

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

