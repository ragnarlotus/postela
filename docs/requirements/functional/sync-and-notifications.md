# Sync and notifications

**Group:** `RFSN`

**Numbering:** `RFSN001`, `RFSN002`, `RFSN003`…

**Implementation details:** [Sync and notifications — technical requirements](../technical/sync-and-notifications.md).

## Scope

This group specifies **what Postela must do** to detect mail changes, keep a client application's state up to date, and recover from interrupted connections. It does not prescribe a frontend framework or a particular implementation protocol.

**Postela does not store email messages.** Messages remain on the mail server and are retrieved when needed.

Reading, modifying, and sending messages, as well as initial authentication and general session management, are covered by their respective requirements groups.

## Functional requirements

### Change monitoring

#### RFSN001 — Continuous mail monitoring

While an account session is active, Postela must detect changes to the account's mail without requiring the user to refresh manually.

#### RFSN002 — Monitoring all personal folders

Postela must monitor changes in all personal folders of an account, including folders that the user is not currently viewing.

#### RFSN003 — Detecting message arrivals and removals

Postela must detect when messages appear in or disappear from a folder, including changes caused by receiving, deleting, or moving messages between folders.

#### RFSN004 — Detecting message flag changes

Postela must detect changes to message flags, such as read and unread status, regardless of which folder contains the message.

#### RFSN005 — Detecting folder changes

Postela must detect folder creation, deletion, renaming, and subscription changes.

### Client state updates

#### RFSN006 — Updating folder counters

When a folder's contents or state changes its counters, Postela must retrieve the complete current folder tree including total and unread message counters, and deliver it to authorized connected clients whose context requires the folder tree using the existing `folder_tree` contract. No separate counter-only message or subsequent client request is required.

#### RFSN007 — Refreshing the visible message page

When the contents or message state of the folder currently being viewed change and the session has enabled `folder_list`, Postela must reload **only the page of messages currently visible to the user**, preserving that session's complete folder-list presentation context, and proactively send the refreshed result for the client to replace its displayed list. This refresh must not depend on a subsequent request from the client after being notified of the change. For individual-message folder pages, successful explicit retrieval and automatic refresh both use `type: "message_list"` and the same `data` schema; there is no separate update-specific message format. For grouped-conversation folder pages, both use `type: "thread_list"` and the same grouped-list `data` schema. If grouping is unavailable and an individual-message page is delivered instead, use `message_list`.

Postela must track the current presentation context separately for each session, including the currently viewed folder, page, effective page size, sorting field and direction, quick filters, and effective listing mode when a folder listing is active. The context is not limited to folder listings. Concurrent sessions for the same account receive updates appropriate to their respective contexts. Every newly authenticated session starts with all context flags disabled until the client communicates its requirements. This does not establish a reset rule for reconnection of an existing session. Requests establishing or changing the folder listing must update that session's full view context automatically. The client communicates its context through `type: "context"` with an active context object or `data: null`. The initial context object contains independent boolean flags `folder_tree`, `folder_list`, and `quota`, allowing the client to enable or disable automatic updates of the complete folder hierarchy and counters, the visible individual-message or grouped-conversation page, and storage usage and limit independently and in any combination. Each valid context message replaces all previous context flags. An object must contain all supported flags with boolean values; `data: null` is equivalent to all flags being `false`. Successfully applying the context requires no acknowledgement from Postela; processing failures use the existing asynchronous error notification mechanism. Invalid context messages must be rejected in full with the `invalid-context` error notification, preserving the previous context without partial changes. Enabling a context flag does not itself retrieve data. Initial retrieval uses the corresponding explicit query operation. Existing listing requests establish the effective listing parameters. Advanced-search regeneration and context-independent preferences and special-folder synchronization retain their existing rules. A null context suspends context-dependent automatic data updates for that session, including folder-tree, message-page, and quota refreshes, while preserving authentication, shared account monitoring and context-independent notifications. Other sessions and explicit requests are unaffected.

For a folder that is not currently being viewed, Postela must deliver the refreshed folder tree including counters only to sessions whose context requires it, without refreshing an unrelated message list. User-facing events, such as a new-mail notification, may be sent separately from the refreshed data.

If Postela cannot retrieve usable information needed for an automatic state update, it must send **only an asynchronous error notification with the same specific error code as the equivalent explicit retrieval failure**, without sending replacement data or requiring the frontend to clear its existing display. When the complete folder hierarchy is available but some folder status queries fail, send the complete tree with unavailable counters set to `null` and a separate `folder-status-incomplete` warning identifying the affected folders, as specified in RTRM001 and RTSN005. The error must not claim a new message, deletion, or other specific cause unless it is actually established. This applies to automatic message-page, folder-counter, folder-tree, and quota refresh failures.

#### RFSN008 — Updating the folder tree

The folder tree presented to the user must reflect folder creation, deletion, renaming, and subscription changes without a manual refresh. When Postela detects such a change, it must retrieve the **complete current folder tree** and proactively send it to authorized clients whose current context requires it using **`type: "folder_tree"` and the same underlying hierarchy data structure as `result.data` of successful explicit folder-tree retrieval**. The frontend must not need to request a refresh in response to a change-only event; Postela must not calculate or transmit differences between trees. **For confirmed creations, deletions and renames**, Postela must additionally send the corresponding `folder_created` (new folder `path`), `folder_deleted` (deleted `path`), or `folder_renamed` (`old_path` and `new_path`) event to **every authorized session whose current context requires the folder tree**, regardless of its currently viewed folder. Only emit `folder_created` when the creation is actually confirmed, not merely because the server sent an unsolicited `LIST` response. These events complement the complete tree, without replacing it or introducing a client-side fetch. **Once the complete tree has been retrieved successfully, Postela must send the specific folder-change event first and the full `folder_tree` message second, in that order over each receiving session's WebSocket.** If the complete updated hierarchy cannot be retrieved, Postela sends **only** the asynchronous error notification identifying the actual retrieval failure, neither the specific folder event nor replacement tree data. Partial folder status failures do not invalidate a successfully retrieved complete hierarchy.

Changing a folder's subscription status must be communicated **only through the complete refreshed folder tree**, without any supplemental subscription-change event, and **must not automatically invalidate an active view**. Keep the active folder and its complete listing context if the folder still exists and is accessible. Absence from a list of subscribed folders alone is not proof of deletion.

If the successfully refreshed tree confirms that a folder open in one or more sessions has been deleted, Postela must clear the active-folder view for **those sessions only**, avoid retrieving messages from the deleted folder, and deliver the updated tree only to sessions with `folder_tree` enabled. This confirmed deletion is not, by itself, a synchronization error.

If the backend detects and confirms a **rename** of a folder currently open in one or more sessions, it must update those sessions' active-folder references to the new name **without resetting any other listing-context parameter**, send the refreshed folder tree only to sessions with `folder_tree` enabled, and retrieve and deliver the visible message page using the new name only to affected sessions with `folder_list` enabled. The same applies when a **parent folder is renamed** and an active descendant can be reliably identified at its corresponding new path in the refreshed tree. If that correspondence cannot be established with confidence, Postela must invalidate the affected session's active-folder view rather than assume a new path or fetch unrelated messages. The user must not have to reopen a folder whose new identity is confirmed. Sessions that have already navigated elsewhere must not have their newer view overwritten.

### Real-time communication

#### RFSN009 — Bidirectional communication

Postela must allow a client application to submit requests, receive responses, and obtain real-time change notifications throughout an active session.

#### RFSN010 — Notification isolation

Changes to an account must be delivered only to sessions authorized to access that account. A session must never receive notifications for an account it is not authorized to access.

### Disconnections and recovery

#### RFSN011 — Detecting loss of mail-server connectivity

Postela must detect when the connection used to monitor the mail server is no longer available.

#### RFSN012 — Reconnecting to the mail server

After an unexpected interruption of the mail-monitoring connection, Postela must make **up to three reconnection attempts** before considering the mail server unavailable.

#### RFSN013 — Resuming mail monitoring

After successfully reconnecting to the mail server, Postela must resume monitoring changes in all personal folders.

#### RFSN014 — Mail-server reconnection failure

If all three mail-server reconnection attempts fail, Postela must invalidate all affected sessions associated with the failed shared monitoring connection. For affected sessions whose WebSocket remains connected, Postela must communicate the definitive mail-server connectivity failure so the client can end its local session and inform the user without further WebSocket reconnection attempts.

For affected sessions whose WebSocket is already disconnected, Postela must invalidate the session without attempting to notify an unavailable client. If the client later attempts to reconnect, the invalidated session must be rejected; the client then follows the agreed WebSocket reconnection-failure behavior and returns to login if its attempts fail. Do not promise delivery of the original IMAP failure reason to a disconnected client.

#### RFSN015 — Reconnecting a client to the backend

If a client application's connection to the Postela backend is interrupted unexpectedly, the client must make **up to three reconnection attempts** before considering the backend unavailable.

#### RFSN016 — Handling intentional connection closure

When Postela intentionally closes a connection and communicates the reason, the client must act on that reason and must not attempt to reconnect if the session has been definitively terminated.

If the connection closes without a received indication of intentional termination, the client must treat the interruption as unexpected, except when the user has requested logout. If communication is interrupted before positive logout confirmation, the client ends its local session without reconnecting and without treating the remote logout as confirmed, as defined in `RTCA021`.

#### RFSN017 — Backend reconnection failure

If all three attempts to reconnect to the backend fail, the client must end its local authenticated session and return to the login screen **without automatically attempting a new login**. Exhausting WebSocket reconnection attempts alone must not be presented as a confirmed backend-connectivity failure.

If the user subsequently attempts to log in and the backend cannot be reached via HTTPS, the client must then explain the connectivity failure. The backend separately invalidates the disconnected session after its configured retention period; this cleanup must not depend on the client being able to send a logout request.

#### RFSN018 — Restoring client state after reconnection

After connectivity to the mail server or backend is successfully restored, Postela must recover the affected client state without requesting credentials again if the session remains valid. A WebSocket disconnection does not itself mean that mailbox data changed.

During temporary disconnections, preserve all context flags and the active listing parameters of the existing authenticated session. Reconnection must not reset them, and the client need not communicate an unchanged context again. If its context changes, it sends the new context using the existing message.

After a temporary WebSocket disconnection with IMAP monitoring still operational, refresh only enabled contexts affected by changes detected during the disconnection or by automatic updates whose delivery was uncertain. If no update is pending, do not retrieve or send replacement data simply because the WebSocket reconnected. Postela records pending updates per affected context rather than storing and replaying missed events or intermediate data.

After shared IMAP monitoring is restored, treat all enabled contexts of the affected valid sessions as pending because changes may have been missed. Reuse the pending-update mechanism to recover current folder-tree, visible folder-list, and storage-quota data according to the enabled contexts. Sessions still disconnected from WebSocket retain pending updates until reconnection. Do not retrieve data solely for disabled contexts or retrieve every message in the account.

Clear a pending-update indicator when its recovery attempt succeeds or fails after the applicable retries. On failure, send only the asynchronous error notification with the corresponding specific operation code; do not send replacement data or schedule additional retries. Keep the context enabled for future updates. A newer independent pending change must not be discarded. When the frontend disables a context, discard its pending-update indicator. Reactivating that context does not recover discarded updates or trigger retrieval solely because it was reactivated.
