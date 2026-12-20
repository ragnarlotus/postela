# Message flags and moves

**Group:** `RTRM`

Part of [Reading and management](./reading-and-management.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTRM010 — Explicitly set or clear message flags](#rtrm010--explicitly-set-or-clear-message-flags)
- [RTRM011 — Move messages between existing folders](#rtrm011--move-messages-between-existing-folders)

## Technical requirements

### Message flag operations

#### RTRM010 — Explicitly set or clear message flags

**Message flag update request:** Use a single `set_message_flags` operation for explicitly setting or clearing the read and/or flagged state of one or more physical messages. Require `params.messages` (a nonempty array of message identities, each containing `folder`, `uidvalidity`, and `uid`) and `params.flags` (a nonempty object containing `read`, `flagged`, or both, with boolean values). Each supplied property specifies its independent target state: `true` sets the corresponding IMAP flag, and `false` clears it. Map `read` to IMAP Seen and `flagged` to IMAP Flagged. Apply the same requested flag states to every target message. Preserve omitted flags and all unrelated flags and keywords; do not allow direct modification of `answered` or `draft` through this operation. The frontend also uses this operation when applying its automatic `mark_as_read` preference under RTRM008–RTRM009, supplying only `flags.read: true`.

```json
{
  "type": "request",
  "operation": "set_message_flags",
  "params": {
    "messages": [
      {
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uid": 12583
      }
    ],
    "flags": {
      "read": false,
      "flagged": true
    }
  }
}
```

**Successful message flag update response:** When every requested flag state is confirmed for every target message, `set_message_flags` returns `result.type: "success"` using the standard response envelope. Messages already in the requested state also count as successful. Do not repeat the message identities or requested flag names and values in this successful response. Partial and uncertain outcomes are defined separately.

```json
{
  "type": "response",
  "operation": "set_message_flags",
  "result": {
    "type": "success"
  }
}
```

**Partial message flag update response:** When some but not all requested flag states are confirmed across the target messages, including partial completion on a single message, return `result.type: "warning"`, `result.code: "message-flags-update-incomplete"`, and `result.data.updated_messages`. Each entry contains the full physical identity (`folder`, `uidvalidity`, `uid`) and a `flags` object containing exclusively the requested flag states confirmed for that message, including states already matching the request. Include only messages with at least one confirmed requested state. Do not include unconfirmed or failed flag states, omitted flags, or messages with no confirmed requested state. The successful response remains unchanged when all requested states are confirmed for every target.

```json
{
  "type": "response",
  "operation": "set_message_flags",
  "result": {
    "type": "warning",
    "code": "message-flags-update-incomplete",
    "data": {
      "updated_messages": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "uid": 12583,
          "flags": {
            "read": false
          }
        }
      ]
    }
  }
}
```

**Message flag update errors:** When no requested flag state can be confirmed for any target message, use the standard request-bound error response under RTCA027 and RTCA029 with the following codes:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The requested folder does not exist. |
| `folder-not-selectable` | The requested folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the folder's current UIDVALIDITY. |
| `message-not-found` | The requested message does not exist in the folder. |
| `message-flags-update-failed` | The flag update is confirmed to have failed. |
| `message-flags-update-uncertain` | The outcome of the flag update cannot be established reliably. |

When an update outcome is uncertain, attempt to verify the current requested flag states before returning an error. If at least one but not all requested message/flag states are confirmed, use the approved `result.type: "warning"` partial-result response instead. If every requested flag state is confirmed for every target, use the successful response. Never present an unconfirmed update as successful.

**Mark one or multiple messages as read or unread (`\Seen`):**

The following rules apply to the `read` property of `params.flags`, whether supplied alone or together with `flagged`.

1. Accept one or multiple message identities, each including **folder, `UIDVALIDITY`, and UID**, and the explicitly requested target read state. This operation must be available independently of the account's automatic `mark_as_read` preference.
2. Group selected messages by mailbox; validate the current `UIDVALIDITY` for each selected mailbox before modifying any UID belonging to it. Respect server permissions for changing message flags.
3. To mark messages as read, issue UID-targeted `UID STORE +FLAGS.SILENT (\Seen)`; to mark them as unread, use `UID STORE -FLAGS.SILENT (\Seen)`.
4. Where multiple messages reside in the same mailbox, batch their UIDs into a UID set instead of sending a separate `STORE` for each message.
5. The read-state change modifies only `\Seen`. Preserve all unrelated flags and custom keywords, including `\Answered` and `\Draft`; modify `\Flagged` only if independently requested in the same `params.flags` object.
6. Report permission, identity, missing-message, or other IMAP failures without claiming that failed operations succeeded. Notify the other authorized sessions through the existing IMAP synchronization mechanism so affected individual message states, folder unread counters, and conversation unread counters are refreshed.

**Flag or unflag one or multiple messages (`\Flagged`):**

The following rules apply to the `flagged` property of `params.flags`, whether supplied alone or together with `read`.

1. Accept one or multiple message identities containing **folder, `UIDVALIDITY`, and UID** and the explicit target flagged state.
2. Group target messages by mailbox and validate the corresponding `UIDVALIDITY` and server flag-modification permissions before applying updates.
3. To flag messages, execute `UID STORE +FLAGS.SILENT (\Flagged)`; to remove the flag, execute `UID STORE -FLAGS.SILENT (\Flagged)`.
4. Batch multiple UIDs belonging to the same mailbox into a single UID set where possible; reuse the flag-update mechanism already established for `\Seen` rather than duplicating its implementation.
5. The flagged-state change modifies only `\Flagged`. Preserve `\Answered`, `\Draft`, other IMAP flags, and custom keywords; modify `\Seen` only if independently requested in the same `params.flags` object. This explicit operation is independent of the `mark_as_read` preference.
6. Respect IMAP server permissions and report failed or partial operations accurately. Notify other authorized sessions and refresh affected message flags and `thread.flagged` counters through the existing synchronization mechanism.
7. A change to `\Flagged` must not invalidate or alter the cached conversation-membership structure, although affected flag-derived counters or views must be refreshed.

**Mark-folder-as-read request:** Use the `mark_folder_as_read` operation with the single required parameter `params.path`, containing the full IMAP folder path. Affect only unread messages in the specified folder, without including subfolders. The backend determines the target UIDs using `UID SEARCH UNSEEN` and preserves all other flags; the frontend does not supply message UIDs.

```json
{
  "type": "request",
  "operation": "mark_folder_as_read",
  "params": {
    "path": "INBOX"
  }
}
```

**Successful mark-folder-as-read response:** When the operation completes successfully, return `result.type: "success"` using the standard response envelope. A folder with no unread messages also counts as a successful operation. Do not return affected message UIDs or counters; use the established synchronization mechanisms to deliver updated state.

```json
{
  "type": "response",
  "operation": "mark_folder_as_read",
  "result": {
    "type": "success"
  }
}
```

**Partial mark-folder-as-read response:** If the requested state is confirmed for some but not all targeted unread messages, return `result.type: "warning"` and `result.code: "message-flags-update-incomplete"` in the same response. Do not return individual UIDs or counters; synchronize the actual state through the existing mechanisms. When no requested change can be confirmed, return the applicable error under RTCA029.

```json
{
  "type": "response",
  "operation": "mark_folder_as_read",
  "result": {
    "type": "warning",
    "code": "message-flags-update-incomplete"
  }
}
```

**Mark-folder-as-read errors:** Return `result.type: "error"` and the applicable `result.code`, without `result.data`, when the operation fails without any confirmed successful update. Reuse the following codes:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The requested folder does not exist. |
| `folder-not-selectable` | The requested folder does not permit selecting messages. |
| `message-flags-update-failed` | The set of unread messages could not be obtained or updated. |
| `message-flags-update-uncertain` | The update outcome cannot be established reliably. |

```json
{
  "type": "response",
  "operation": "mark_folder_as_read",
  "result": {
    "type": "error",
    "code": "message-flags-update-failed"
  }
}
```

If a partial update is confirmed, use the already approved `result.type: "warning"` with code `message-flags-update-incomplete` instead.

**Mark all unread messages in one folder as read:**

1. Provide an explicit operation for a **single selected mailbox**. Select that IMAP mailbox and verify that the current session has permission to modify the `\Seen` flag.
2. Run `UID SEARCH UNSEEN` against **only that selected mailbox** to obtain the UIDs currently lacking `\Seen`. Do not traverse or include subfolders.
3. If no unread UIDs are returned, complete without issuing a `UID STORE` command.
4. Otherwise, run `UID STORE +FLAGS.SILENT (\Seen)` on the returned UID set, splitting into UID batches if necessary to avoid excessively large commands. Modify only `\Seen`, preserving all other standard and custom flags.
5. Do not retrieve message bodies, attachments, or full message metadata to perform this operation.
6. Report failures, including partial failures across batches, without representing the entire operation as successful. After successful changes, synchronize the affected folder's unread count, individual message read flags, and any affected `thread.unread` conversation counters with other authorized account sessions.
7. Changing read flags does **not** change conversation membership or invalidate the cached `THREAD=REFS` structure, although cached or displayed flag-derived counters must be refreshed.

**Open-conversation read-state request:** Reuse the existing `set_message_flags` operation for explicitly marking an open conversation as read or unread. The frontend supplies the complete set of physical message identities returned by `read_thread` in `params.messages`, and `params.flags` containing only `read: true` or `read: false`, respectively. Reuse its existing success, partial-result and error contracts without defining a separate operation. Do not repeat conversation discovery. This scope remains independent of `thread_multifolder` and `mark_as_read`.

```json
{
  "type": "request",
  "operation": "set_message_flags",
  "params": {
    "messages": [
      {
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uid": 12583
      },
      {
        "folder": "Sent",
        "uidvalidity": 1742638900,
        "uid": 321
      }
    ],
    "flags": {
      "read": true
    }
  }
}
```

**Explicitly mark an open conversation as read or unread (independent of `thread_multifolder`):**

1. When the user requests an explicit whole-conversation read/unread action from the conversation opened with `read_thread`, accept the **complete set of related physical-message identities** already returned by `read_thread` (folder, `UIDVALIDITY`, and UID for each message). The scope is **all those discovered messages across the account**, regardless of `thread_multifolder` and `mark_as_read`.
2. Reuse those identities without repeating conversation discovery when they remain valid. Group UIDs by mailbox, validate each mailbox's current `UIDVALIDITY`, and respect the server's permission to modify `\Seen`. Report invalid or missing identities rather than applying changes to unintended messages.
3. **Mark as read:** obtain the currently unread UIDs in each relevant mailbox using `UID SEARCH UNSEEN`, intersect them with the conversation's UID set for that mailbox, and issue `UID STORE +FLAGS.SILENT (\Seen)` only for the matching UIDs.
4. **Mark as unread:** issue `UID STORE -FLAGS.SILENT (\Seen)` for all supplied conversation UIDs in their respective mailboxes.
5. Batch IMAP operations by mailbox and use UID sets (splitting into batches if required). Do not download message bodies or attachments, and do not change flags other than `\Seen`.
6. Propagate successful changes to individual message states, mailbox unread counters, and affected conversation `thread.unread` counters across authorized account sessions. Report partial failures accurately without indicating that an unsuccessful mailbox or message update completed.

**Grouped-list conversation flag update request:** Use the `set_thread_flags` operation to mark one or more conversations selected from a grouped folder listing as read or unread. Require `params.messages`, a nonempty array of full physical identities (`folder`, `uidvalidity`, `uid`) of the selected conversation representatives, and `params.flags`, a nonempty object supporting only the boolean `read` property for the currently approved functional scope. The requested value applies to all selected conversations. The backend resolves the affected physical messages according to the effective `thread_multifolder` preference: only related messages in the selected folder when false, or related messages across all accessible account folders when true. The frontend does not supply the complete conversation membership for this operation. Preserve the existing discovery, validation, batching, and synchronization rules below.

```json
{
  "type": "request",
  "operation": "set_thread_flags",
  "params": {
    "messages": [
      {
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uid": 12583
      }
    ],
    "flags": {
      "read": true
    }
  }
}
```

**Successful grouped-list conversation flag update response:** When complete conversation membership has been determined within the effective scope for every selected conversation and every affected physical message is confirmed to have the requested read state, return `result.type: "success"` using the standard response envelope. Messages already in the requested state also count as successful. Do not return affected message identities or conversation counters; deliver updated state through the existing synchronization mechanisms.

```json
{
  "type": "response",
  "operation": "set_thread_flags",
  "result": {
    "type": "success"
  }
}
```

**Partial grouped-list conversation flag update response:** When at least one requested message state is confirmed but the operation cannot confirm the requested state for every affected message, including cases where the complete membership of a selected conversation cannot be determined, return `result.type: "warning"` and `result.code: "message-flags-update-incomplete"`. Do not include `result.data`, individual message identities, or conversation counters. Deliver the actual updated listing and counters through the established synchronization mechanisms. If no requested message state can be confirmed, return the applicable error instead.

```json
{
  "type": "response",
  "operation": "set_thread_flags",
  "result": {
    "type": "warning",
    "code": "message-flags-update-incomplete"
  }
}
```

**Grouped-list conversation flag update errors:** When no requested message state can be confirmed, return `result.type: "error"` and the applicable `result.code`, without `result.data`. Reuse the following codes:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The requested folder does not exist. |
| `folder-not-selectable` | The requested folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the folder's current UIDVALIDITY. |
| `message-not-found` | The representative message does not exist in its folder. |
| `thread-not-supported` | The IMAP server does not support THREAD=REFS. |
| `message-flags-update-failed` | The related messages could not be determined or their flags could not be updated. |
| `message-flags-update-uncertain` | The flag update outcome cannot be established reliably. |

If some but not all requested states are confirmed, including incomplete membership discovery, use the approved warning response with code `message-flags-update-incomplete` instead. Reuse the existing flag-state verification rules for uncertain outcomes.

**Explicit conversation read/unread actions from a grouped folder listing when `thread_multifolder = false`:**

1. Accept the folder, `UIDVALIDITY`, and UID of the conversation's representative message supplied by the grouped folder listing.
2. Validate that representative's mailbox identity and determine its related physical messages **only within the selected folder**, reusing the cached `THREAD=REFS` structure when valid. Do not include messages from other folders.
3. **Mark as read:** identify which of the conversation's UIDs are still unread (using `UID SEARCH UNSEEN` in the selected mailbox) and issue `UID STORE +FLAGS.SILENT (\Seen)` only for those UIDs.
4. **Mark as unread:** issue `UID STORE -FLAGS.SILENT (\Seen)` for all conversation UIDs found in the selected mailbox.
5. Use UID sets and batched commands when appropriate. Do not retrieve message bodies or attachments, and preserve every flag other than `\Seen`.
6. Synchronize affected individual flags, mailbox unread counts, and `thread.unread` counters. Respect IMAP permissions, report failed or partial operations accurately, and keep cached conversation membership unchanged.
7. This **grouped-list action** uses the effective `thread_multifolder` scope; it is distinct from the already approved read/unread operation on an **open conversation**, which always covers all its discovered related messages.

**Explicit conversation read/unread actions from a grouped folder listing when `thread_multifolder = true`:**

1. Accept the **folder, `UIDVALIDITY`, and UID** of the representative message supplied by the grouped folder listing and validate its identity.
2. Resolve the related physical messages across **all accessible folders of the account**, reusing the approved `RTRM009` cross-folder discovery mechanism **without retrieving bodies or attachments**.
3. Reuse related-message identities already available in the current session cache where they remain valid, avoiding redundant discovery when possible.
4. **Mark as read:** identify which discovered related messages remain unread and apply `UID STORE +FLAGS.SILENT (\Seen)` to only those messages in their respective mailboxes.
5. **Mark as unread:** apply `UID STORE -FLAGS.SILENT (\Seen)` to all discovered related messages in their respective mailboxes.
6. Group operations by mailbox, use UID sets and batches as appropriate, and validate each selected mailbox's `UIDVALIDITY` and IMAP permissions. Preserve all other flags.
7. Synchronize the resulting individual message flags, affected folder unread counters, and `thread.unread` counters across other authorized account sessions. Report permission failures and partial updates accurately.
8. This grouped-list action respects `thread_multifolder`; **open-conversation** read/unread actions remain account-wide regardless of that preference.

**Synchronization and cache behavior for flag changes:**

1. Return an operation result that distinguishes flag updates confirmed to have succeeded from known failures, including partial success when a batch or cross-folder action cannot be fully completed. Do not present unconfirmed updates as successful.
2. Reuse the existing **per-session WebSocket** and account-authorized notification routing defined in `RTSN007–RTSN008`; do not introduce a separate flag-notification connection or parallel synchronization mechanism.
3. When a changed folder's message listing needs refreshing, follow `RTSN009`: on the client's refresh request, retrieve **only its currently visible page** through IMAP rather than maintaining a local per-message change history or refreshing unrelated pages.
4. Synchronize affected folder counters and the grouped-conversation counters `thread.unread` and `thread.flagged` using current IMAP server state. For non-open folders, update only the relevant folder state and counters rather than their message pages.
5. Preserve the cached `THREAD=REFS` **conversation membership** after changes limited to `\Seen` or `\Flagged`; these flags do not change conversation membership. Refresh or invalidate only the affected flag-derived counters and displayed states.
6. When some message updates fail, propagate only the changes that actually succeeded and refresh affected states from the IMAP server. Never assume that every requested change was applied.

**RTRM010 is complete for the approved scope.** Further flag-sync protocol details may be specified later if needed without adding another synchronization mechanism.

**Related requirements:** RFRM028–RFRM032, RFRM058, RFRM062; RTRM008–RTRM009; RTSN.

### Moving messages

#### RTRM011 — Move messages between existing folders

**Message move request:** Use the `move_messages` operation to move one or more physical messages from a single source mailbox to an existing destination mailbox. Require `params.source`, an object containing `folder` (full source IMAP mailbox path), `uidvalidity` (source mailbox UIDVALIDITY), and `uids` (a nonempty array of selected message UIDs), and `params.destination`, the full path of a different existing destination mailbox. All these fields are required. Apply the same request contract to archive and unarchive actions without defining separate operations.

```json
{
  "type": "request",
  "operation": "move_messages",
  "params": {
    "source": {
      "folder": "INBOX",
      "uidvalidity": 1742638800,
      "uids": [12583, 12584]
    },
    "destination": "INBOX/Archivo"
  }
}
```

**Successful message move response:** When the move of every requested message has been confirmed, return `result.type: "success"` using the standard response envelope. Do not return destination UIDs or other additional data; synchronize the actual source and destination folder listings and counters through the established mechanisms.

```json
{
  "type": "response",
  "operation": "move_messages",
  "result": {
    "type": "success"
  }
}
```

**Partial message move response:** When some requested moves or intermediate copy stages are confirmed but the operation is not completely successful, return `result.type: "warning"`, `result.code: "message-move-incomplete"`, and `result.data` with `moved_uids` (messages whose complete move is confirmed), `copied_uids` (messages confirmed copied to the destination but whose removal from the source has not been confirmed), and `uncertain_uids` (messages whose outcome cannot be established reliably). All UIDs refer to the source mailbox. Distinguish confirmed complete moves, confirmed copies without confirmed source removal, and otherwise uncertain outcomes; do not report an unconfirmed move as completed. Preserve the existing prohibition on automatically repeating a completed or uncertain move or copy stage. Synchronize actual source and destination state through the existing mechanisms.

```json
{
  "type": "response",
  "operation": "move_messages",
  "result": {
    "type": "warning",
    "code": "message-move-incomplete",
    "data": {
      "moved_uids": [12583],
      "copied_uids": [12584],
      "uncertain_uids": [12585]
    }
  }
}
```

**Message move errors:** When no complete move or intermediate copy stage is confirmed, return `result.type: "error"` and the applicable `result.code`:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The source folder does not exist. |
| `folder-not-selectable` | The source folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the source folder's current UIDVALIDITY. |
| `message-not-found` | A requested message does not exist in the source folder. |
| `folder-destination-not-found` | The destination folder does not exist. |
| `invalid-folder-destination` | The destination is the source folder or does not permit storing messages. |
| `message-move-not-supported` | Neither of the approved move mechanisms is supported by the server. |
| `message-move-failed` | The move is confirmed to have failed without confirmed changes. |
| `message-move-uncertain` | The move outcome cannot be established reliably. |

Only `message-move-uncertain` includes `result.data`, containing `uncertain_uids` with the source UIDs whose outcome cannot be confirmed. All other errors omit `result.data`. When at least one complete move or intermediate copy is confirmed but the operation is incomplete, use the approved `message-move-incomplete` warning response instead. Preserve the existing verification and no-automatic-retry rules for uncertain outcomes.

```json
{
  "type": "response",
  "operation": "move_messages",
  "result": {
    "type": "error",
    "code": "message-move-uncertain",
    "data": {
      "uncertain_uids": [12583, 12584]
    }
  }
}
```

**Primary mechanism: `UID MOVE` (RFC 6851):**

1. Accept the **source folder, its `UIDVALIDITY`, and the selected message UIDs** from the client, together with the destination folder. The destination must be a different, existing mailbox capable of storing messages.
2. Validate the source message identities against the selected mailbox's current `UIDVALIDITY`, and verify that the source and destination folders are available and permit the requested move.
3. When the IMAP server advertises the `MOVE` capability, issue **`UID MOVE`** for the selected UID set. Use the server-side IMAP operation rather than downloading and re-uploading message bodies or attachments.
4. Preserve message contents, attachments, and flags to the extent supported by the IMAP server.
5. Synchronize affected source and destination folder listings and counters through the established IMAP notification architecture, and invalidate affected cached conversation structures because moving messages changes folder membership.

**Fallback when the server does not support `MOVE`:**

1. If the server does not advertise `MOVE` but does advertise **`UIDPLUS`**, use a guarded IMAP sequence for the selected source UIDs rather than downloading the messages.
2. First, use `UID COPY` to copy the selected messages into the destination mailbox. **Do not mark or remove the source messages unless the copy is confirmed successful.**
3. After a confirmed copy, issue `UID STORE +FLAGS.SILENT (\Deleted)` for the selected source UIDs, then **`UID EXPUNGE` with that UID set** to expunge only those selected source messages.
4. If neither `MOVE` nor `UIDPLUS` is available, **reject the move as unsupported**. Do not substitute an unrestricted `EXPUNGE`, which could expunge other messages already marked `\Deleted`.
5. The fallback is **not atomic**. Report the operations' known outcome and any partial failures, including a copy that completed but whose source cleanup failed. **Do not automatically repeat an already completed copy or destructive step**, avoiding unintended duplicates or additional changes.
6. Synchronize actual server state for the source and destination and invalidate affected conversation-membership caches when folder membership changes, as with `UID MOVE`.

**Archive and unarchive through the generic message-move operation:**

1. **Do not introduce separate backend archive or unarchive operations.** A client may expose dedicated UI actions, but both must invoke the same `move_messages` operation used for moving messages between existing folders.
2. For **archive**, the client uses the effective `archive` special-folder assignment already supplied by the backend under RTGS014–RTGS017 and passes its full IMAP mailbox name as `params.destination`. Do not assume a literal folder name.
3. For **unarchive**, use the same move operation to move the selected messages from the archive mailbox to `INBOX` or another existing destination chosen by the user.
4. Apply the already-approved `RTRM011` identity validation, destination validation, `UID MOVE` primary mechanism, and `UIDPLUS` fallback equally to archive and unarchive operations.
5. If no valid effective `archive` assignment is available, the client must disable its archive action. The backend treats `move_messages` identically regardless of the client's intended action and validates the supplied destination under the generic move contract. Do not introduce an archive-specific parameter, destination validation, or error code; do not create or substitute a destination mailbox.

**Move results, partial failures, and uncertain outcomes:**

1. If the IMAP server **confirms completion** of the move, report the operation as successfully completed.
2. For a batch of messages, distinguish confirmed successful moves from failed ones **when the server provides enough evidence to identify them individually**; do not invent per-message success or failure where only a batch-level outcome is known.
3. If the connection drops before the server's completion response arrives, treat the outcome as **unknown**, not as a confirmed failure or success.
4. Refresh and inspect the actual server state of both source and destination mailboxes to determine which changes can be verified. Disappearance from the source alone **does not prove** that a message arrived in the destination.
5. When the state of one or more selected messages cannot be established reliably, return an explicit **uncertain outcome** for those messages rather than claiming success or failure.
6. **Never automatically repeat a move whose outcome is uncertain**, or repeat previously completed copy/deletion stages of the `UIDPLUS` fallback, since doing so may cause duplicates or unintended changes.
7. Synchronize source and destination folder listings, counters, and conversation-membership caches according to the state actually observed on the IMAP server, including after partial or uncertain outcomes.

**RTRM011 is complete for the approved scope.** Further implementation details may be specified separately if needed.

**Related requirements:** RFRM033–RFRM034, RFRM039, RFRM062; RTRM007; RTSN.

