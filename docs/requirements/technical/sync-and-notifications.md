# Sync and notifications

**Group:** `RTSN`

**Numbering:** `RTSN001`, `RTSN002`, `RTSN003`…

**Related functional requirements:** [Sync and notifications](../functional/sync-and-notifications.md).

## Scope

This document specifies the technical mechanisms used by the **Postela backend** for mail monitoring, real-time communication, and connection recovery. User-visible behavior is defined separately in the `RFSN` functional requirements.

The backend is implemented in Go. It exposes an interface usable by **clients built with any frontend framework or technology**. No frontend framework is part of the backend contract.

**Postela does not store email messages.** Messages remain on the IMAP server and are retrieved on demand. Application-specific configuration and user data are covered by other requirements groups.


## Contents

- [IMAP monitoring](#imap-monitoring)
- [Data updates and client communication](#data-updates-and-client-communication)
- [Disconnections and recovery](#disconnections-and-recovery)

## Technical requirements

### IMAP monitoring

#### RTSN001 — Persistent monitoring connection

The backend must maintain **one persistent IMAP monitoring connection per monitored account context**, rather than a separate persistent connection for every folder.

This connection must be dedicated to receiving events. Ordinary message reads and modifications must use separate, short-lived IMAP connections established on demand. Monitoring must not require selecting each folder with `SELECT`.

**Related functional requirements:** RFSN001–RFSN004.

#### RTSN002 — IMAP transport and authentication

The monitoring connection must use authenticated IMAP over the encryption mode configured for the account under RTCA009: implicit TLS (`tls`) or mandatory STARTTLS (`starttls`). Server-certificate and hostname validation are mandatory in both modes. If TLS negotiation or validation fails, the connection must fail without falling back to unencrypted IMAP. Monitoring must not be marked operational until authentication has succeeded.

Initial user authentication and credential handling will be specified in the authentication and session requirements.

**Related functional requirements:** RFSN001, RFSN011.

#### RTSN003 — Required IMAP server capabilities and NOTIFY subscription

**The mail server must support and advertise the IMAP `NOTIFY`, `CONDSTORE`, and `ENABLE` capabilities to authenticated clients.** It must support the `PERSONAL` notification selector and the required events for personal folders, including flag changes in non-selected folders when `CONDSTORE` is enabled.

After authentication, the backend must issue `ENABLE CONDSTORE` and establish a `NOTIFY SET` subscription with the `PERSONAL` selector, requesting:

- `MessageNew`
- `MessageExpunge`
- `FlagChange`
- `MailboxName`
- `SubscriptionChange`

The backend must verify that enabling `CONDSTORE` and establishing the subscription both succeed. Monitoring is not operational if these prerequisites are missing or either operation fails.

The subscription must cover personal folders without issuing `SELECT` for each folder. **Neither `IDLE` nor per-message `MODSEQ` tracking or `CHANGEDSINCE`-based incremental synchronization is required or used for this monitoring design.**

**Related functional requirements:** RFSN001–RFSN004, RFSN011.

#### RTSN004 — Asynchronous IMAP response handling

The backend's IMAP client must continuously process unsolicited server responses, even when no IMAP command is outstanding.

Message and flag changes are received through `STATUS` responses; folder structure and subscription changes are received through `LIST` responses. Event handlers must not block the connection's response-reading loop.

Although `NOTIFY` subscribes to `MessageNew` and `MessageExpunge`, for a mailbox that is not selected both can produce an unsolicited `STATUS` response (`RFC 5465`, sections 5.2–5.3), rather than a distinct event-type indicator. Consequently, a `STATUS` change alone must not be presented to the frontend as a confirmed arrival of new mail or as a confirmed message deletion. The backend may identify a more specific change only when the information actually available establishes it.

**Related functional requirements:** RFSN001–RFSN005.

#### RTSN005 — Handling partial STATUS responses

An unsolicited `STATUS` response may contain only the attributes affected by a change. The backend must inspect which attributes are actually present; absent attributes must **not** be interpreted as zero values or changes.

Relevant attributes include `MESSAGES`, `UNSEEN`, `UIDNEXT`, and `HIGHESTMODSEQ` when supplied. `HIGHESTMODSEQ` may indicate flag changes but must not be used to maintain an incremental local message store.

**Folder-counter refresh:** When an unsolicited `STATUS` indicates a relevant counter change, retrieve the complete current folder tree, including its counters, using the same IMAP retrieval procedure as `RTRM001` (prefer `LIST-STATUS` where supported, otherwise use `LIST` and the applicable `STATUS` queries). Send the resulting `type: "folder_tree"` message with the same complete `data` schema to authorized sessions of the account whose current context requires the folder tree. Do not send a separate counter-only update or maintain a folder-tree cache between retrievals. Missing notification attributes must not be interpreted as zero; the notification triggers retrieval rather than patching a cached tree.

If the complete hierarchy is obtained but STATUS retrieval is incomplete under RTRM001, send the complete `folder_tree` state update with unavailable counters set to `null`, followed by the independent warning below to the affected receiving sessions. Keep `failed_folders` in the warning's `data`, not in the state-update payload. If the hierarchy itself cannot be retrieved, send only the asynchronous error notification with the corresponding retrieval failure's specific code under RTSN008, without a partial replacement tree.

```json
{
  "type": "warning",
  "code": "folder-status-incomplete",
  "data": {
    "failed_folders": ["Archive", "Sent"]
  }
}
```

The array contains full paths of the affected selectable mailboxes under RTRM001. Legitimately unavailable values (such as counters for non-selectable folders) retain the agreed `null` semantics. Consider optimizations only if implementation tests or real usage demonstrate a need.

**Related functional requirements:** RFSN002–RFSN004, RFSN006.

#### RTSN006 — Handling LIST and folder changes

The backend must interpret unsolicited `LIST` responses for `MailboxName` and `SubscriptionChange` events.

It must recognize `OLDNAME` for renames, `\\NonExistent` for deletions, and `\\Subscribed` for subscription state.

Multiple `LIST` responses may describe a single operation. A response without these attributes must not, on its own, be treated as proof that a folder has just been created.

**Backend-driven folder-tree refresh:** When the backend detects a folder-structure or subscription change from unsolicited `LIST` responses, it must query the IMAP server for the **complete current folder tree** rather than attempting to derive the new tree solely from individual `LIST` notifications. The change must first be established from the available information; do not assume that every unsolicited `LIST` response proves a new folder was created.

Deliver the complete current tree over the existing WebSocket to authorized sessions whose current context requires it, using **`type: "folder_tree"` with the same `data` schema as successful initial or explicit folder-hierarchy retrieval** under `RTRM001` and `RTCA027`. The `type` and payload do not change according to why Postela retrieved the tree. The update must be directly applicable by the client: do not send only a change event requiring a follow-up fetch and do not compute or transmit differences between the prior and current trees.

**Supplemental events for confirmed folder creation, deletion and rename:** In addition to the complete refreshed tree, send an event with the **same payload to every authorized session whose current context requires the folder tree**, whether or not the affected folder is active in that session. For a confirmed creation use `{ "type": "folder_created", "data": { "path": "INBOX/Proyectos" } }`. For a confirmed deletion use `{ "type": "folder_deleted", "data": { "path": "INBOX/Proyectos" } }`. For a confirmed rename use `{ "type": "folder_renamed", "data": { "old_path": "INBOX/Proyectos", "new_path": "INBOX/Trabajo" } }`. The paths must reflect the actual confirmed change (for example via `OLDNAME` for renames). **Emit `folder_created` only when actual creation can be reliably established; a solitary unsolicited `LIST` response does not prove a folder is newly created.** Do not infer a rename or deletion solely from a folder's absence in a subscription-only listing. These are supplemental **folder state/change events**, not severity-based user notifications or separate per-session active-folder events. They do not require a frontend fetch and do not introduce diff computation between folder trees.

**Delivery ordering:** Retrieve the complete refreshed tree successfully **before emitting either message**. For a confirmed creation, deletion, or rename, send the specific `folder_created`, `folder_deleted`, or `folder_renamed` event **first**, followed by the **complete `folder_tree` message**, preserving this order within **each receiving session's WebSocket**. No ordering between different sessions is required. Subscription-only changes continue to produce just the full tree update.

If retrieving the complete updated hierarchy fails, do not send the specific folder-change event or a partial, empty, or fabricated replacement tree. Send **only** the asynchronous `type: "error"` notification using the same specific error code as the equivalent explicit retrieval failure, with optional contextual `data` under `RTSN008`.

**Subscription changes are not deletions:** An unsolicited `LIST` notification indicating a subscription change must trigger the full folder-tree refresh above. **Communicate subscription-only changes exclusively through that complete refreshed tree; do not emit an additional event specifically for subscribing or unsubscribing a folder.** The subscription change must not by itself clear an active-folder context. A folder that is unsubscribed can still exist and remain accessible. Keep any session's active folder-list presentation context when the folder's continued existence and accessibility are established, regardless of subscription status. In particular, omission from a subscription-only listing is **not evidence of deletion**; determine existence independently before applying the deletion handling below.

**Deletion of a folder currently open in a session:** Once the refreshed tree confirms that the folder no longer exists, and no confirmed rename maps that folder to a current path, clear the active folder-list presentation context **only for sessions viewing that deleted folder**, using the same session-scoped invalidation guarantees as `RTSN008`. Suppress any pending message-page refreshes targeting that folder and do not initiate another message retrieval for it. Send the updated folder tree to authorized sessions whose current context requires it as usual. This is a successfully processed server-side deletion, **not** a retrieval failure; the backend must not report a synchronization error merely because the previously open folder was removed.

**Rename of a folder currently open in a session:** When an unsolicited `LIST` response provides an `OLDNAME` mapping and the refreshed folder tree confirms the new name, update the active-folder path in every authorized session that was still viewing that renamed folder. **Preserve every other parameter in each session's presentation context**. Send the updated tree only to sessions with `folder_tree: true`, and retrieve and push the visible message page using the **new** folder name only for affected sessions with `folder_list: true`, following `RTSN009`. A previously started refresh using the old name must not overwrite the renamed view; the session's current view must be rechecked before applying the mapping or sending the new page. Do not clear the active folder solely because its prior name is absent from the refreshed tree when the rename is established.

**Rename of a parent folder containing an active subfolder:** Also evaluate sessions viewing descendants of the renamed folder. Use the reliably established parent rename mapping and the freshly retrieved folder tree to determine whether each active subfolder has a **corresponding new path** (for example, `INBOX/Proyectos/Cliente A` → `INBOX/Trabajo/Cliente A` when `Proyectos` → `Trabajo`). Only when the correspondence is unambiguous and the new subfolder exists in the refreshed tree, update that session's active-folder path, retain all other presentation-context parameters, and retrieve and push the visible page using the **confirmed** new path when `folder_list` is enabled. **Do not infer a new subfolder identity from a matching name alone.** If the mapping cannot be established reliably, clear that session's active folder-list presentation context, suppress stale page updates, and do not fetch messages for an assumed path. Process confirmed parent renames before treating an active descendant's missing old path as a deletion. These checks are scoped per session and must not overwrite a newer active view.

**Related functional requirements:** RFSN005, RFSN008.

### Data updates and client communication

#### RTSN007 — WebSocket connection per session

The Postela backend must support **one bidirectional WebSocket connection per active client session**.

That channel must carry requests, responses, and asynchronous notifications for all modules. The protocol must not require additional WebSocket connections for each folder or feature.

The client may be implemented using any technology capable of speaking the defined protocol.

**Related functional requirements:** RFSN009.

#### RTSN008 — Monitoring-event processing and per-session updates

The backend must associate each detected IMAP change with its account and process it to produce **updated client state**, delivered only to sessions authorized for that account. The frontend must not be required to receive a change-only notification and then initiate a separate refresh request for data that the backend can retrieve and send directly.

The backend must retain the **current presentation context separately for each authenticated session**. Its purpose is to determine which data the client currently needs to keep up to date; it is not limited to an open folder. The context must reflect the client's current view, be updated or cleared as the view changes, and must not be shared between sessions of the same account. Every newly authenticated session starts with all context flags disabled (equivalent to `data: null`). Do not assume which automatic data updates a newly authenticated client needs before it communicates its context. This initialization applies to new sessions, not reconnections of existing authenticated sessions; reconnection behavior is governed separately by `RTSN017`.

**Client context message:** The client communicates its active context using a WebSocket message with root `type: "context"` and required `data` containing an active context object or `null`. This replaces the former `clear_active_folder` operation. The active context object contains independent boolean flags for the supported data categories; multiple flags may be enabled simultaneously. `true` enables context-dependent automatic updates of that category for this session; `false` disables them. The initial supported contexts are `folder_tree` (complete hierarchy and counters under `RTSN005`–`RTSN006`), `folder_list` (the current individual-message or grouped-conversation page under `RTSN009`), and `quota` (storage usage and limit under `RTRM002`). The frontend selects the combination according to its own needs, independently of screen layout. No nested `type` discriminator is used. The following examples show the envelope:

```json
{
  "type": "context",
  "data": {
    "folder_tree": true,
    "folder_list": true,
    "quota": false
  }
}
```

```json
{
  "type": "context",
  "data": null
}
```

On receipt of `data: null`, clear the requesting session's presentation context and suppress obsolete or subsequent context-dependent automatic data updates to that session, including `folder_tree`, visible folder pages, and quota updates. Do not execute an IMAP command merely to clear the context. Keep the authenticated session and shared account monitoring operational, and continue delivering notifications independent of presentation context according to their existing contracts. Other sessions are unaffected. Explicit data requests and their responses remain independent of suppression of automatic refreshes. Each valid context message replaces the entire previous set of context flags; it is not a partial update. When `data` is an object, all supported flags (`folder_tree`, `folder_list`, and `quota` in the initial contract) are required and each value must be a JSON boolean. `data: null` is equivalent to an object with every context flag set to `false`. Neither form depends on previous flag values. This replacement concerns the context flags, not the effective listing parameters established by listing requests. Disabling a context discards its pending-update indicator under `RTSN017`. Changing any flag from `false` to `true` does not itself initiate data retrieval or deliver an initial snapshot. The context message only determines eligibility for subsequent automatic updates; initial data retrieval remains the responsibility of the corresponding explicit query operations. Do not execute an IMAP query solely because a context flag was enabled. After successfully applying a context message, the backend sends no acknowledgement or success response. The message communicates client state rather than requesting data or executing an operation. If processing fails, use the existing standalone asynchronous error notification envelope under `RTCA027`. Validate the entire context message before changing any context flag. A missing `data` field, an unsupported `data` type, an unknown context property, a missing required property, or a non-boolean flag value invalidates the complete message. Reject it without changing the existing context or applying any partial update, and send `{ "type": "error", "code": "invalid-context" }` under `RTCA027`. Malformed JSON continues to use the existing `invalid-json` error contract.

For an active folder listing, the context must contain the full path of the open folder (if any), visible page and effective page size, effective sorting field and direction, active quick filters, and effective listing mode (individual messages or grouped conversations), so the backend can reproduce the current listing. Preserve the existing requirement to update listing parameters when processing requests that establish or change the listing, and prevent work for any older context from overwriting the current view. The `folder_list` flag controls whether automatic listing refreshes are enabled; the listing requests continue to establish the actual folder and effective listing parameters. `folder_tree` and `quota` are independent of `folder_list`. Advanced-search results retain their existing invalidation and on-demand regeneration behavior, with no automatic search-result refresh context. Account/client preference changes and special-folder synchronization retain their existing context-independent notification rules.

On an IMAP change, the backend must determine which authorized sessions' views are affected, retrieve the appropriate current data, and send state updates over each session's WebSocket. Folder-counter and folder-structure changes must both be delivered through the complete `folder_tree` state message under `RTSN005`–`RTSN006` to sessions whose context requires it, rather than bare 'something changed' signals. If no connected session requires a particular automatic data update, do not retrieve data solely to produce that update; independent account-level processing and monitoring remain unchanged. Avoid retrieving an unrelated message page for a session not viewing the affected folder.

**If the backend cannot retrieve usable data needed for an automatic frontend state update, it must send only an asynchronous error notification to the affected session, using the same specific stable error code as the equivalent explicit operation failure.** A complete hierarchy with partial STATUS failures is a usable result under RTSN005: deliver the state update and its independent warning. Preserve other explicitly documented partial-update contracts. Use the root `type: "error"`, root `code`, and optional structured `data` envelope under `RTCA027`; reuse the relevant error context from the operation's `result.data` where applicable. Do not substitute a generic refresh-failure code for the actual failure. Define specific codes in the corresponding operation requirements and maintain a shared error-code catalog under `RTCA029`. The notification has no `message` field: the frontend supplies localized text for the documented code, while the backend logs technical diagnostics. Do not assert that a new message arrived, a message was removed, or another specific change occurred unless independently confirmed. Do not send an incomplete, empty, or fabricated state update. This is a backend-initiated notification, not an error response to a frontend request. The frontend retains its previously displayed data, without treating the failed refresh as a successful update.

A separate **user-facing informational notification** (`type: "info"`, with a specific root `code`, such as `new-mail`) may accompany successfully updated data **only if that specific event is reliably established**; an ambiguous IMAP `STATUS` response is not enough to claim new mail. This notification is distinct from the state update and does not trigger a mandatory client-side refetch. The `new-mail` notification uses the following contract:

```json
{
  "type": "info",
  "code": "new-mail",
  "data": {
    "folder": "INBOX"
  }
}
```

The required `data.folder` is the full IMAP path in which new mail has been reliably confirmed. Do not include sender, subject, UID, or a new-message count, and do not issue additional IMAP queries solely to generate this notification. Preserve the existing reliable-event detection and independent notification rules.

**Related functional requirements:** RFSN006–RFSN010.

#### RTSN009 — Backend-driven refresh of the visible message page

When an IMAP change affects a folder currently visible in an authenticated session with `folder_list: true`, the backend must retrieve **only that session's currently visible message page**, using its complete current presentation context under `RTSN008`, through an on-demand IMAP connection, and proactively send the refreshed page over the session's WebSocket. The frontend replaces its displayed message list with the received state; it must not need to request a second refresh in response to a change-only event.

**Reuse the same underlying message-list data schema for explicit retrieval and backend-pushed updates.** Explicit `get_folder_messages` uses the common response envelope with `result.type: "success"` or `"warning"` and `result.data.mode` set to `"message_list"` or `"thread_list"` according to the effective mode, plus the listing payload under RTRM006–RTRM007. Explicit failures use `result.type: "error"` and the specific code. Automatic refresh preserves the independent `type: "message_list"` or `type: "thread_list"` state-update envelopes with their original data schema. If grouping is unavailable, use individual-message mode. Both forms identify the effective folder, page, page size, sorting, filters and listing mode. Treat the data as a complete replacement for that visible page, not message diffs. The frontend applies it only when the folder and view parameters still match its active view. No universal request ID or per-notification fetch is required.

The backend must not calculate differences between successive message lists, fetch unrelated pages, or identify individual changed message UIDs solely to refresh the list. If the affected folder is not open in a session, deliver the refreshed `folder_tree` only if its current context requires it, without fetching an unrelated message page for that session.

Backend-driven refreshes must use the **current** per-session presentation context; outdated work for any previous presentation context, including work begun before the active folder was cleared or renamed, must not overwrite a newer view. When `RTSN006` confirms that the active folder was renamed and the session has `folder_list: true`, fetch the page using the renamed folder path while preserving every other parameter of that session's current presentation context. A separate new-mail event intended for user notification may be sent alongside refreshed data, without replacing the state update. **When retrieval of the updated page fails, send only the asynchronous error notification defined in `RTSN008`, using the actual operation failure's code.** Do not send a replacement page or identify the change as new mail or deletion without reliable evidence.

**Related functional requirements:** RFSN006, RFSN007.

#### RTSN010 — No message storage

The backend must retrieve email messages directly from the IMAP server when requested and deliver the requested data to the authorized client. **It must not store email messages in SQLite or in any other persistent local message repository.**

Message data may be processed in memory as needed to fulfill a request; this does not authorize local storage of a message archive.

**Related functional requirements:** RFSN007, RFSN018.

### Disconnections and recovery

#### RTSN011 — Detecting IMAP disconnections

The backend must detect when the persistent IMAP monitoring connection terminates or fails and mark it unavailable. Detection must not depend on the user issuing a new operation.

**Use TCP Keepalive as the initial mechanism for detecting silently broken persistent IMAP monitoring connections**, in addition to handling connection-close notifications and transport read/write errors. Its applicable timing parameters must be administrator-configurable through the backend's layered configuration, within the capabilities of the target operating system and Go TCP stack. Verify their effective support in the deployment environment rather than assuming identical behavior on all platforms.

The absence of IMAP notifications does not itself indicate failure. No separate periodic IMAP command (such as `NOOP`) is required solely for connection-health polling in the initial implementation.

When an established monitoring connection is confirmed unusable, mark it unavailable and initiate the existing IMAP recovery procedure in `RTSN012`. **Defer choosing specific TCP Keepalive timing values and defaults until implementation testing** with Go and the target deployment operating system, where actual failure-detection behavior and platform support can be verified; do not fix arbitrary values in advance.

**Related functional requirements:** RFSN011.

#### RTSN012 — IMAP reconnection and subscription restoration

After an unexpected IMAP disconnection, the backend must make **up to three reconnection attempts**.

The backend must **start the first IMAP reconnection attempt immediately** after detecting an unexpected monitoring-connection failure, without an initial waiting interval. If the first attempt fails, the backend must use the **same fixed waiting interval only before the second and third attempts**, without exponential backoff. The interval must be configurable by the administrator through the backend's layered configuration; it is **independent of the frontend WebSocket reconnection interval** defined in `RTSN014` and is not a user-editable preference or part of `server_config`. Configure this fixed interval through `[imap].reconnect_interval_ms`. Its approved initial default is 2000 milliseconds (subject to live IMAP interoperability testing). **Each reconnection attempt must also have one administrator-configurable overall timeout**, spanning connection establishment, authentication, enabling `CONDSTORE`, and restoring the `NOTIFY PERSONAL` subscription. If any of these steps fails or the overall timeout expires, treat the attempt as failed, stop the unfinished attempt, and continue according to the same fixed interval and three-attempt maximum; an expired attempt must not continue running concurrently with the next attempt. Configure this overall timeout through `[imap].reconnect_timeout_ms`. Its approved initial default is 10000 milliseconds (subject to live IMAP interoperability testing).

For each successful network reconnection, the backend must authenticate again, enable `CONDSTORE`, and reestablish the `NOTIFY PERSONAL` subscription with the events defined in RTSN003.

Monitoring may be considered restored only after these steps succeed. A failure during authentication or subscription restoration does not count as restored monitoring; the backend must respect the same three-attempt limit.

**Related functional requirements:** RFSN012, RFSN013.

#### RTSN013 — Final IMAP reconnection failure

After all three IMAP reconnection attempts fail, the backend must **invalidate every affected session** that relies on the failed shared account-monitoring connection, whether or not its WebSocket is currently connected.

- **Connected affected sessions:** close each established WebSocket with the definitive application close code `4002` defined in `RTSN015`, identifying the mail-server connectivity failure. The receiving frontend must end its local session, inform the user of the IMAP connectivity failure, and **must not begin another WebSocket reconnection cycle**.
- **Disconnected affected sessions:** invalidate the session directly without attempting to send a close frame or notification to a nonexistent WebSocket. If such a client later attempts to establish a WebSocket using the invalidated session, the backend must reject the handshake. Because the browser cannot rely on receiving a `4002` close frame for an unestablished WebSocket, the frontend follows the existing `RTSN014` retry policy and then returns to login under `RTSN016` if reconnection fails.

This behavior does not add a separate endpoint, notification message, or recovery mechanism. No notification delivery to a disconnected client is guaranteed.

**Related functional requirements:** RFSN014, RFSN016.

#### RTSN014 — WebSocket reconnection

The client application is responsible for reconnecting its WebSocket after an unexpected interruption, with **a maximum of three attempts**. The allowed number of attempts, waiting interval, and per-attempt connection timeout are **administrator-configured by the backend** and communicated in the successful HTTPS login response as `server_config.reconnect_attempts`, `server_config.reconnect_interval_ms`, and `server_config.connect_timeout_ms` under `RTCA015`. The user must not be able to override these administrative settings via account or client preferences.

Use the **same fixed interval before each reconnection attempt, including the first**; **do not increase the delay exponentially**. A successful reconnection resets the attempt counter. The client uses the configuration received at login even when the backend is temporarily unreachable.

If the connection is restored and the session remains valid, the client may resume without asking the user to enter credentials again. The backend derives the disconnected-session retention period from this retry budget plus a small fixed margin, as specified in `RTCA020`.

After three unsuccessful attempts, apply the definitive frontend failure handling in `RTSN016`. A received definitive close code under `RTSN015` suppresses reconnection instead. The explicit user-requested logout case defined in `RTCA021` also suppresses automatic reconnection.

Configure the WebSocket reconnection policy through `[websocket].reconnect_attempts` (default `3`, positive integer no greater than three), `[websocket].reconnect_interval_ms`, and `[websocket].connect_timeout_ms`. The approved initial administrative defaults are 2000 milliseconds for the fixed interval and 5000 milliseconds for the connection-attempt timeout, subject to end-to-end WebSocket testing. The backend must coordinate session retention with the configured retry budget as specified in `RTCA020`.

**Related functional requirements:** RFSN015.

#### RTSN015 — Identifying intentional WebSocket closure

**Identify definitive intentional WebSocket terminations using application-defined close codes in the private range `4000`–`4999`.** The frontend must interpret a reliably received definitive close code to determine the reason and **suppress automatic reconnection**, including when the session was terminated or the mail-monitoring connection failed definitively.

Do **not** require a separate JSON notification before closing solely to communicate this reason: the WebSocket close code is the protocol signal. A short close reason may supply technical context, but the client must identify the condition using the close code, not by parsing reason text.

If the client does **not** receive a reliably identifiable definitive close code (for example, because of an abrupt network interruption), it must follow the unexpected-disconnection retry policy in `RTSN014`, except for a user-requested logout under `RTCA021`. Do not infer intentional termination solely from a broken connection.

**Approved definitive WebSocket close codes:**

| Close code | Meaning | Required frontend behavior |
| --- | --- | --- |
| `4001` | Authenticated session expired or was invalidated | Do not reconnect automatically; require new authentication |
| `4002` | Definitive IMAP monitoring connectivity failure after the allowed retries (`RTSN013`) | Do not reconnect automatically; end the affected session and inform the user of the mail-server connectivity failure |
| `4003` | Intentional backend shutdown (`RTCA040`) | Do not reconnect automatically; end the local session and inform the user that the service was intentionally interrupted |

The standard WebSocket close code `1009` (Message Too Big) under RTCD029 is not a definitive application disconnection. Inform the user of the oversized message and follow the existing reconnection policy without invalidating the authenticated session solely for this reason or automatically resending the rejected request.

The standard WebSocket close code `1011` (Internal Error), used for outbound queue saturation under RTCA034, does not indicate definitive session termination. Follow the existing reconnection policy without automatically resending pending requests; recover only pending state updates under RTSN017.

These three codes identify **definitive** intentional disconnections. Unknown or absent definitive codes do not, on their own, justify suppressing the unexpected-disconnection retry policy. Do not introduce additional application close codes without a concrete reason.

**Related functional requirements:** RFSN014, RFSN016.

#### RTSN016 — Final WebSocket reconnection failure

After three unsuccessful WebSocket reconnection attempts, the client must clear its local authenticated session and return to the login screen, **without attempting to reauthenticate automatically**. It must **not immediately display a definitive backend-connectivity error** merely because WebSocket reconnection failed; that failure alone does not establish whether the backend is unreachable or the session has expired.

If the user then initiates a new HTTPS login and the backend cannot be reached, the client must display a backend-connectivity error for that login attempt. Other HTTPS login failures must be handled according to their respective authentication or protocol errors.

A client-side logout after reconnection failure must **not require successfully notifying the backend**. The backend independently expires the disconnected session after its configured retention period under `RTCA020`; a successful explicit logout request, when deliverable, retains its immediate invalidation semantics under `RTCA021`.

**Related functional requirements:** RFSN017.

#### RTSN017 — Restoring state after reconnection

After IMAP or WebSocket connectivity is successfully restored, Postela must recover the affected client state **without requesting credentials again while the session remains valid**. WebSocket and IMAP disconnections are distinct: a WebSocket disconnection does not by itself imply a change in mail-server state.

Preserve all context flags and the effective parameters of the active folder listing throughout a temporary IMAP or WebSocket disconnection, as long as the authenticated session remains valid. Reconnection of an existing session must not reset its context to the defaults for a newly authenticated session. The client need not resend an unchanged context; if its context changes, it communicates the new context using the existing `context` message under `RTSN008`.

**WebSocket reconnection:** While the shared IMAP monitoring connection remains operational, record a pending-update indicator per affected context of each disconnected but still-valid authenticated session. Relevant detected IMAP changes mark the corresponding affected contexts as pending; an automatic state update whose delivery is uncertain when the WebSocket disconnects also marks its context as pending. Do not retain a queue of missed events, serialized response payloads, or intermediate snapshots. On successful WebSocket reconnection, retrieve and deliver current data only for pending contexts that remain enabled and applicable to the session's current view. If no context requires a pending update, do not initiate an automatic data retrieval or send replacement state merely because the WebSocket reconnected. Apply the existing stale-view protections and automatic-refresh error handling under `RTSN008`–`RTSN009`. Other sessions and account monitoring are unaffected.

**IMAP reconnection:** Because mailbox changes may have gone undetected during the interruption of shared IMAP monitoring, once monitoring is successfully restored under `RTSN012`, mark all enabled contexts of the affected valid account sessions as pending. Reuse the same pending-update mechanism as for WebSocket reconnection: refresh the complete folder tree including counters for `folder_tree`, the current visible individual-message or grouped-conversation page for `folder_list` when an active folder is established, and storage usage and limit for `quota`. Deliver current data only to sessions whose corresponding context remains enabled and applicable; sessions whose WebSocket remains disconnected retain their pending indicators until reconnection. Do not query solely for disabled contexts. Preserve the existing context-independent account processing and cache invalidation rules. Recovery must not download all messages or replay an incremental history of missed events.

**Pending-update completion:** After a pending recovery update succeeds or fails after its applicable retries, clear the corresponding pending indicator. On complete failure, send only the asynchronous error notification with the specific operation error code under `RTSN008`, without replacement data or additional scheduled retries. A complete hierarchy with partial STATUS failures is delivered with its independent warning under RTSN005, and completes the recovery attempt. Keep the context enabled for future updates. Clearing an indicator for a completed attempt must not discard a newer independent pending change. When the frontend disables a context, discard its pending-update indicator, including when `data: null` disables every context. Subsequent reactivation must not recover discarded pending updates or initiate retrieval solely because the flag was enabled, as defined in `RTSN008`.

**Related functional requirements:** RFSN018.

## Compatibility verified

The core monitoring mechanism was tested against **Dovecot 2.3.21.1** using **Go 1.24.4** and `github.com/kiliant/go-imap` **v1.3.1** as a candidate library.

The tests confirmed STARTTLS authentication, `ENABLE CONDSTORE`, `NOTIFY PERSONAL`, and asynchronous `STATUS` and `LIST` notifications for new messages, read/unread changes, moves between folders, folder creation, subscriptions, renames with `OLDNAME`, and deletions with `\\NonExistent`.

These tests establish compatibility for the tested environment. **They do not constitute a final decision to adopt the library**, nor do they verify resilience during prolonged network outages or automatic reconnections.

## Requirements status and deferred decisions

**RTSN001–RTSN017 are complete for the approved requirements scope.** The synchronization, context-dependent delivery, error handling and connection recovery requirements are agreed. This closes requirements definition, not implementation or functional validation.

Initial IMAP and WebSocket reconnection delays and timeouts are defined in RTSN012 and RTSN014 and remain subject to functional validation. TCP Keepalive timing values remain deferred to implementation testing. Outstanding operation-specific WebSocket payload details will be defined in the corresponding operation requirements. Disconnected-session retention is derived from the WebSocket retry budget under `RTCA020`. TCP Keepalive is the selected initial idle IMAP monitoring-connection detection mechanism under `RTSN011`. The definitive WebSocket close codes `4001`–`4003` are defined in `RTSN015`. Deferred details must preserve the approved functional behavior in the related `RFSN` requirements.

**Deferred optimization idea — IMAP event bursts:** Do not implement batching, debouncing, or an intentional delay for IMAP-driven client-state refreshes initially. If real usage demonstrates excessive repeated refreshes for a folder, consider an inactivity-based debounce: as an illustrative possibility, wait about **2 seconds after the most recent event**, restarting that wait whenever another event for the same folder arrives within the window, and then refresh the latest state. The duration, grouping scope, effects on user-facing new-mail notifications, and behavior under sustained activity would require separate review. This is **only a future idea, not an approved implementation requirement**.
