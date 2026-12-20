# Message deletion and spam classification

**Group:** `RTRM`

Part of [Reading and management](./reading-and-management.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTRM012 — Delete messages under the account deletion policy](#rtrm012--delete-messages-under-the-account-deletion-policy)
- [RTRM013 — Classify messages and conversations as spam or not spam](#rtrm013--classify-messages-and-conversations-as-spam-or-not-spam)

## Technical requirements

### Message deletion

#### RTRM012 — Delete messages under the account deletion policy

**Message deletion request:** Use the `delete_messages` operation to delete one or more explicitly selected physical messages from one or more source mailboxes. Require `params.sources`, a nonempty array of source mailbox objects, each containing `folder` (full source IMAP mailbox path), `uidvalidity` (source mailbox UIDVALIDITY), and `uids` (a nonempty array of selected message UIDs), reusing the individual source structure of `move_messages` under RTRM011. All these fields are required. Do not require a destination or deletion-mode parameter. Apply the effective `delete_to_trash` preference per source mailbox, permanently deleting messages already in the resolved Trash mailbox, following the rules below. Reuse this request for open-conversation deletion using the physical identities already returned by `read_thread`, grouped by source mailbox, without repeating discovery. This does not change `move_messages` or grouped-list `delete_thread`.

```json
{
  "type": "request",
  "operation": "delete_messages",
  "params": {
    "sources": [
      {
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uids": [12583, 12584]
      },
      {
        "folder": "Sent",
        "uidvalidity": 1742638900,
        "uids": [321]
      }
    ]
  }
}
```

**Successful message deletion response:** When deletion of every requested message is confirmed, whether by moving the messages to Trash or by permanently deleting them according to the effective deletion policy, return `result.type: "success"` using the standard response envelope. Omit `result.data`. Synchronize affected folder listings and counters through the established mechanisms.

```json
{
  "type": "response",
  "operation": "delete_messages",
  "result": {
    "type": "success"
  }
}
```

**Partial message deletion response:** When some requested deletions or intermediate copy stages are confirmed but the operation is not completely successful, return `result.type: "warning"`, `result.code: "message-deletion-incomplete"`, and `result.data.sources`, grouping the results by source mailbox. Each source group identifies its `folder` and `uidvalidity` and contains `deleted_uids` (messages whose deletion is confirmed, whether by complete movement to Trash or permanent deletion), `copied_uids` (messages confirmed copied to Trash but whose removal from the source has not been confirmed), and `uncertain_uids` (messages whose outcome cannot be established reliably). All UIDs refer to their respective source mailbox. Include all three arrays in each returned group; `copied_uids` is empty for permanent deletion. Unlike `delete_thread`, do not include `failed_uids`: the frontend already knows the complete set of requested physical identities and can determine failed messages by exclusion. Preserve the existing prohibition on automatically repeating completed or uncertain destructive operations and synchronize actual server state through the established mechanisms.

```json
{
  "type": "response",
  "operation": "delete_messages",
  "result": {
    "type": "warning",
    "code": "message-deletion-incomplete",
    "data": {
      "sources": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "deleted_uids": [12583],
          "copied_uids": [12584],
          "uncertain_uids": []
        },
        {
          "folder": "Sent",
          "uidvalidity": 1742638900,
          "deleted_uids": [],
          "copied_uids": [],
          "uncertain_uids": [321]
        }
      ]
    }
  }
}
```

**Message deletion errors:** When no requested deletion or intermediate copy stage is confirmed, return `result.type: "error"` and the applicable `result.code`:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The source folder does not exist. |
| `folder-not-selectable` | The source folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the source folder's current UIDVALIDITY. |
| `message-not-found` | A requested message does not exist in the source folder. |
| `trash-unavailable` | The Trash mailbox is unavailable or ineligible to store messages. |
| `message-deletion-not-supported` | The server does not support the deletion mechanism required by the effective policy. |
| `message-deletion-failed` | Deletion failed without confirmed deletions or copies. |
| `message-deletion-uncertain` | The deletion outcome cannot be established reliably. |

Only `message-deletion-uncertain` includes `result.data`, containing `sources`, an array of source mailbox groups with `folder`, `uidvalidity`, and `uncertain_uids` identifying the messages whose outcome cannot be confirmed. Include only source groups and UIDs with uncertain outcomes. All other errors omit `result.data`. When at least one requested deletion or intermediate copy is confirmed but the operation is incomplete, use the approved `message-deletion-incomplete` warning response instead. Preserve the existing rules for verification and avoiding automatic retries of uncertain destructive operations.

```json
{
  "type": "response",
  "operation": "delete_messages",
  "result": {
    "type": "error",
    "code": "message-deletion-uncertain",
    "data": {
      "sources": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "uncertain_uids": [12583, 12584]
        },
        {
          "folder": "Sent",
          "uidvalidity": 1742638900,
          "uncertain_uids": [321]
        }
      ]
    }
  }
}
```

**Delete selected messages when `delete_to_trash = true`:**

1. Provide the `delete_messages` operation accepting **one or more source mailboxes, their respective `UIDVALIDITY` values, and the client-selected UIDs per mailbox**. Validate these message identities before acting. Apply the following deletion rules per source mailbox.
2. Resolve the account's effective `delete_to_trash` preference using the existing `RTGS022` rules. When its value is **`true`**, deletion of selected messages outside the Trash mailbox must be implemented by moving them into Trash, not permanently deleting them.
3. Resolve the effective special-folder role **`trash`** through the existing `RTGS` priority: explicit user preference, administrator-defined mapping, then IMAP `SPECIAL-USE`. Validate that the destination mailbox exists and is eligible to store messages.
4. **Reuse the generic `move_messages` behavior from `RTRM011`** with the resolved Trash mailbox as destination, including its `UID MOVE` primary mechanism, approved `UIDPLUS` fallback, message-identity checks, and partial/uncertain-result handling. Do not download message bodies or attachments.
5. If the Trash mailbox cannot be resolved or is unavailable or ineligible, **fail the operation without permanently deleting any selected messages**. Do not create a replacement folder or silently choose another destination.
6. Synchronize the affected folder listings and counters through the approved IMAP notification mechanism, and invalidate affected conversation-membership caches after confirmed membership changes.

**Permanently delete selected messages:**

1. Use `delete_messages` with the requested source groups, each identifying its folder, `UIDVALIDITY`, and selected UIDs. Validate message identities and IMAP permissions before acting. Apply permanent deletion rules per source mailbox.
2. Perform **permanent deletion** when the effective `delete_to_trash` preference is `false`, or when the selected messages are **already in the resolved Trash mailbox** regardless of the preference.
3. Require the IMAP server to support **`UIDPLUS`** for permanent deletion of selected messages. If `UIDPLUS` is unavailable, reject the operation as unsupported instead of using an unrestricted `EXPUNGE` that could also delete other messages already carrying `\Deleted`.
4. Use `UID STORE +FLAGS.SILENT (\Deleted)` to mark **only the selected UIDs** for deletion, followed by `UID EXPUNGE` with **the same UID set** to permanently expunge only the selected messages.
5. Synchronize the affected folder's message listing, counters, and conversation-membership cache after confirmed deletions. Report partial or uncertain outcomes accurately; do not automatically replay uncertain destructive commands.

**Folder emptying request:** Use the `empty_folder` operation with `params.path` as its sole required parameter, containing the full path of the target IMAP mailbox. The backend determines the initial UID set and applies the effective deletion policy according to the rules below. Do not include subfolders or messages arriving after the initial UID set is obtained. Emptying Trash always requires permanent deletion, regardless of `delete_to_trash`.

```json
{
  "type": "request",
  "operation": "empty_folder",
  "params": {
    "path": "INBOX/Archivo"
  }
}
```

**Successful folder emptying response:** When deletion of every message in the initial UID set is confirmed, or the initial UID set is empty, return `result.type: "success"` using the standard response envelope. Omit `result.data`. Synchronize affected folder listings and counters through the established mechanisms.

```json
{
  "type": "response",
  "operation": "empty_folder",
  "result": {
    "type": "success"
  }
}
```

**Partial folder emptying response:** When at least one requested deletion or intermediate copy to Trash is confirmed but the operation is not completely successful, return `result.type: "warning"` and `result.code: "message-deletion-incomplete"`, without `result.data`. The frontend does not know the initial UID set determined by the backend, so do not return individual UIDs. Synchronize actual affected folder listings and counters through the established mechanisms. Preserve the existing prohibition on automatically retrying uncertain destructive operations.

```json
{
  "type": "response",
  "operation": "empty_folder",
  "result": {
    "type": "warning",
    "code": "message-deletion-incomplete"
  }
}
```

**Folder emptying errors:** When no requested deletion or intermediate copy to Trash is confirmed and the operation fails or its outcome is uncertain, return `result.type: "error"` and the applicable `result.code`, without `result.data`:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The target folder does not exist. |
| `folder-not-selectable` | The target folder does not permit selecting messages. |
| `trash-unavailable` | The required Trash mailbox is unavailable or ineligible to store messages. |
| `message-deletion-not-supported` | The server does not support the deletion mechanism required by the effective policy. |
| `folder-emptying-failed` | The messages in the target folder could not be obtained or deleted. |
| `folder-emptying-uncertain` | The folder emptying outcome cannot be established reliably. |

Do not return individual UIDs because the initial UID set is determined by the backend. When at least one requested deletion or intermediate copy is confirmed but the operation is incomplete, use the approved `message-deletion-incomplete` warning response instead. Preserve the existing verification and no-automatic-retry rules for uncertain destructive operations.

**Empty a selected folder without explicit message selection:**

1. Provide a separate `empty_folder` operation accepting **only the target mailbox**; do not require client-supplied message UIDs or use the selected items from a paginated client listing.
2. Select the target IMAP mailbox and execute **`UID SEARCH ALL`** to obtain the UIDs of messages currently present **in that mailbox only**, without traversing its subfolders.
3. If the result is empty, complete successfully without issuing message-modification commands.
4. Apply the effective deletion policy to this set of UIDs: when `delete_to_trash = true`, move messages to the resolved Trash mailbox using the approved `RTRM011` mechanism; when `delete_to_trash = false`, permanently delete them using the approved `UIDPLUS`-based procedure. **Emptying Trash always uses permanent deletion**, regardless of `delete_to_trash`.
5. If the policy requires moving messages into Trash and that destination is unavailable or ineligible, **fail without substituting permanent deletion**.
6. Use UID sets and batches when appropriate; do not retrieve message bodies or attachments. Messages arriving after the `UID SEARCH ALL` result are **not automatically added** to this operation.
7. Synchronize the affected mailbox listings, counters, and conversation-membership caches according to confirmed server changes. Report partial or uncertain results accurately, and do not automatically retry an uncertain destructive operation.

**Grouped-list conversation deletion request:** Use the `delete_thread` operation to delete one or more conversations selected from a grouped folder listing. Require `params.messages`, a nonempty array of full physical identities (`folder`, `uidvalidity`, `uid`) of the selected conversation representatives, reusing the representative identity structure of `set_thread_flags` without `params.flags`. The backend resolves the affected physical messages according to the effective `thread_multifolder` preference and applies the effective `delete_to_trash` policy per source mailbox, following the rules below.

```json
{
  "type": "request",
  "operation": "delete_thread",
  "params": {
    "messages": [
      {
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uid": 12583
      }
    ]
  }
}
```

**Successful grouped-list conversation deletion response:** When complete conversation membership has been determined within the effective `thread_multifolder` scope for every selected conversation and deletion of every affected physical message has been confirmed under the effective deletion policy, return `result.type: "success"` using the standard response envelope. Omit `result.data`. Synchronize affected folder listings and counters through the established mechanisms.

```json
{
  "type": "response",
  "operation": "delete_thread",
  "result": {
    "type": "success"
  }
}
```

**Partial grouped-list conversation deletion response:** When at least one requested deletion or intermediate copy to Trash is confirmed, but deletion or discovery of related messages is incomplete, return `result.type: "warning"`, `result.code: "message-deletion-incomplete"`, and `result.data.sources`. Group known individual outcomes by source mailbox, identifying each group by `folder` and `uidvalidity`. Each group contains `deleted_uids` (confirmed deletions under the effective policy), `copied_uids` (confirmed copies to Trash without confirmed removal from the source), `failed_uids` (confirmed failures), and `uncertain_uids` (outcomes that cannot be established reliably). Include only outcomes that can be identified with sufficient evidence; do not invent identities for undiscovered messages. Preserve the existing prohibition on automatically retrying uncertain destructive operations and synchronize actual server state through the established mechanisms.

```json
{
  "type": "response",
  "operation": "delete_thread",
  "result": {
    "type": "warning",
    "code": "message-deletion-incomplete",
    "data": {
      "sources": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "deleted_uids": [12583],
          "copied_uids": [],
          "failed_uids": [12584],
          "uncertain_uids": [12585]
        }
      ]
    }
  }
}
```

**Grouped-list conversation deletion errors:** When no requested deletion or intermediate copy to Trash is confirmed, return `result.type: "error"` and the applicable `result.code`:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The source folder does not exist. |
| `folder-not-selectable` | The folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the folder's current UIDVALIDITY. |
| `message-not-found` | The representative message does not exist in its folder. |
| `thread-not-supported` | The IMAP server does not support THREAD=REFS. |
| `trash-unavailable` | The required Trash mailbox is unavailable or ineligible to store messages. |
| `message-deletion-not-supported` | The server does not support the deletion mechanism required by the effective policy. |
| `message-deletion-failed` | The related messages could not be determined or deleted. |
| `message-deletion-uncertain` | The deletion outcome cannot be established reliably. |

Only `message-deletion-uncertain` includes `result.data`, containing `sources`, an array of source mailbox groups with `folder`, `uidvalidity`, and `uncertain_uids` identifying the messages whose outcome cannot be confirmed. All other errors omit `result.data`. When at least one requested deletion or intermediate copy is confirmed but the operation is incomplete, use the approved `message-deletion-incomplete` warning response instead. Preserve the existing verification and no-automatic-retry rules for uncertain destructive operations.

```json
{
  "type": "response",
  "operation": "delete_thread",
  "result": {
    "type": "error",
    "code": "message-deletion-uncertain",
    "data": {
      "sources": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "uncertain_uids": [12583, 12584]
        }
      ]
    }
  }
}
```

**Delete a conversation from a grouped folder listing when `thread_multifolder = false`:**

1. Provide `delete_thread` accepting the grouped-list representative's **source folder, `UIDVALIDITY`, and UID**, and validate that identity against the selected IMAP mailbox.
2. Resolve the conversation's physical member UIDs **only within that selected folder**, reusing the valid cached `THREAD=REFS` structure when available. Do not include related messages or copies residing in other folders.
3. Include **all identified physical copies** within the selected mailbox, even when they share a `Message-ID`. Apply the account's effective `delete_to_trash` policy to the resolved UID set using the already-approved `RTRM012` deletion mechanisms (move to Trash when required, or permanent deletion when required, including messages already in Trash).
4. Group UIDs into suitable batches and **do not fetch message bodies or attachments**. Do not rely on the client's current message selection or require the full conversation to have been opened.
5. Synchronize the affected folder lists, counters, and cached conversation membership after confirmed changes. Report partial failures or uncertain outcomes without automatically repeating uncertain destructive operations.

**Delete a conversation from a grouped folder listing when `thread_multifolder = true`:**

1. Accept the grouped-list representative's **source folder, `UIDVALIDITY`, and UID**, and validate the identity before discovering related messages.
2. Discover related messages **across all accessible account mailboxes**, using the approved `RTRM009` identifier-based cross-folder discovery mechanism without downloading bodies or attachments.
3. Include every discovered physical message identity, **even where multiple copies share the same `Message-ID`**. Group the resulting identities by source folder and validate each folder's `UIDVALIDITY` before modifying any message.
4. Apply the effective `delete_to_trash` policy **per source mailbox**: move eligible messages to the resolved Trash mailbox when the policy requires it; permanently delete messages already located in Trash or all selected messages when `delete_to_trash = false`. Reuse the approved `RTRM011` and `RTRM012` move and permanent-deletion mechanisms.
5. Batch IMAP operations by mailbox and UID set where practical; do not download message bodies or attachments.
6. Treat this cross-folder action as **non-atomic**. Return known per-message successes, failures, and uncertain outcomes where available; do not automatically repeat uncertain destructive operations.
7. Synchronize each affected mailbox's listings and counters and invalidate affected conversation-membership caches according to confirmed changes.

**Delete a conversation from an open `read_thread` view:**

1. Reuse `delete_messages` with `params.sources` containing the **full set of related physical-message identities** (folder, `UIDVALIDITY`, and UIDs) already returned by `read_thread`, grouped by source mailbox. This action affects **all discovered messages across the account**, regardless of the effective `thread_multifolder` preference.
2. Reuse those identifiers without rediscovering the conversation. Retain physically distinct copies even when they share a `Message-ID`, and group the identifiers by source mailbox.
3. Validate each mailbox's current `UIDVALIDITY`, each message identity, and the applicable IMAP permissions before modifying its messages.
4. Apply the account's effective `delete_to_trash` policy **per source mailbox** using the previously approved `RTRM012` mechanisms: move messages into the resolved Trash mailbox when required, and permanently delete messages already in Trash or when the preference is `false`.
5. Group UIDs by mailbox and use batched IMAP commands where possible; do not fetch message bodies or attachments or repeat thread discovery.
6. Synchronize the affected folder lists, counters, and conversation-membership caches according to confirmed IMAP changes. Report known per-message successes, failures, and uncertain outcomes without assuming cross-folder atomicity or automatically repeating uncertain destructive operations.
7. As established by `RFRM038`, the **client** decides whether and how to ask for confirmation before deletion; the backend must not require an additional confirmation workflow.

**RTRM012 is complete for the approved scope.**

**Related requirements:** RFRM035–RFRM039, RFRM062; RTGS011–RTGS015, RTGS022; RTRM007, RTRM011; RTSN.

### Spam classification

#### RTRM013 — Classify messages and conversations as spam or not spam

**Explicit message spam-classification request:** Use `mark_as_spam` with `params.sources`, a nonempty array of source mailbox groups, each requiring `folder`, `uidvalidity`, and a nonempty array `uids`, reusing the multi-source request structure of `delete_messages` under RTRM012. Use this same request for explicitly selected physical messages and for all physical identities already returned by `read_thread` when classifying an entire open conversation. Do not require a destination or whole-conversation parameter, repeat conversation discovery, or apply `thread_multifolder` to explicit source groups. Resolve the effective special folders on the backend and automatically omit messages physically located in the effective `sent` or `junk` mailboxes, even if explicitly selected. The grouped-list whole-conversation request is defined separately below.

```json
{
  "type": "request",
  "operation": "mark_as_spam",
  "params": {
    "sources": [
      {
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uids": [12583, 12584]
      }
    ]
  }
}
```

**Grouped-list conversation spam-classification request:** Use `mark_thread_as_spam` with `params.messages`, a nonempty array of full physical identities (`folder`, `uidvalidity`, `uid`) of the selected conversation representatives, reusing the request structure of `delete_thread` under RTRM012. Support one or more selected conversations. Resolve related physical messages according to the effective `thread_multifolder` preference. Resolve and validate both the effective `sent` and `junk` mailboxes before modifying messages, reject the action if either required mapping is unavailable or ineligible for its role, exclude messages physically stored in the effective Sent or Junk mailboxes, and move the remaining eligible messages into Junk under the existing rules below.

```json
{
  "type": "request",
  "operation": "mark_thread_as_spam",
  "params": {
    "messages": [
      {
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uid": 12583
      }
    ]
  }
}
```

**Successful spam-classification response:** For both `mark_as_spam` and `mark_thread_as_spam`, return `result.type: "success"` in the standard response envelope, using the requested operation name and omitting `result.data`, when all eligible messages are confirmed moved into Junk, or when all affected messages are excluded because they are already in the effective Sent or Junk mailboxes and no movement is necessary. For grouped-list requests, the applicable conversation membership must have been determined completely within the effective scope. Intentional Sent and Junk exclusions are neither failures nor partial results. The required special-folder validations remain applicable. Synchronize affected listings and counters through the established mechanisms.

```json
{
  "type": "response",
  "operation": "mark_as_spam",
  "result": {
    "type": "success"
  }
}
```

**Partial spam-classification response:** For both `mark_as_spam` and `mark_thread_as_spam`, when a confirmed move or intermediate copy to Junk exists but the operation is incomplete, return `result.type: "warning"`, `result.code: "message-move-incomplete"`, and `result.data.sources`. Use the requested operation name. Group known outcomes by original source mailbox, identifying each group by `folder` and `uidvalidity`. Include `moved_uids` (confirmed complete moves), `copied_uids` (confirmed copies to Junk without confirmed removal from the source), `failed_uids` (confirmed failures), and `uncertain_uids` (outcomes that cannot be reliably established). Include all four arrays in each returned group. The same schema applies to both operations, and explicit failures distinguish unsuccessful moves from intentional exclusions. Messages omitted because they are physically in the effective Sent or Junk mailbox must not appear in any of these arrays. Do not invent identities for undiscovered messages. Preserve the existing prohibition on automatically repeating completed or uncertain destructive operations, and synchronize actual source and destination state through the established mechanisms.

```json
{
  "type": "response",
  "operation": "mark_as_spam",
  "result": {
    "type": "warning",
    "code": "message-move-incomplete",
    "data": {
      "sources": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "moved_uids": [12583],
          "copied_uids": [12584],
          "failed_uids": [12585],
          "uncertain_uids": [12586]
        }
      ]
    }
  }
}
```

**Spam-classification errors:** For both `mark_as_spam` and `mark_thread_as_spam`, when no complete move or intermediate copy to Junk is confirmed and the operation fails or its outcome is uncertain, return `result.type: "error"` and the applicable `result.code`, using the requested operation name.

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The source folder does not exist. |
| `folder-not-selectable` | The source folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the source folder's current UIDVALIDITY. |
| `message-not-found` | A requested message or conversation representative does not exist. |
| `sent-unavailable` | The required effective Sent mailbox is unavailable or ineligible for its role. |
| `junk-unavailable` | The required effective Junk mailbox is unavailable or ineligible for its role. |
| `thread-not-supported` | The server does not support THREAD=REFS; applies only to `mark_thread_as_spam`. |
| `message-move-not-supported` | Neither approved move mechanism is supported by the server. |
| `message-move-failed` | The affected messages could not be determined or moved. |
| `message-move-uncertain` | The move outcome cannot be established reliably. |

Only `message-move-uncertain` includes `result.data.sources`, grouping `uncertain_uids` by source `folder` and `uidvalidity`. Include only groups and UIDs whose move outcome is uncertain. All other errors omit `result.data`. When a confirmed move or intermediate copy exists but the operation is incomplete, use the approved `message-move-incomplete` warning contract. Preserve the existing verification and no-automatic-retry rules for uncertain destructive operations.

```json
{
  "type": "response",
  "operation": "mark_as_spam",
  "result": {
    "type": "error",
    "code": "message-move-uncertain",
    "data": {
      "sources": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "uncertain_uids": [12583, 12584]
        }
      ]
    }
  }
}
```

**Mark as spam by moving selected physical messages to Junk:**

1. Provide `mark_as_spam` and `mark_thread_as_spam`. Resolve and validate both effective special `sent` and `junk` mailboxes through `RTGS` (user override, administrator mapping, then IMAP `SPECIAL-USE`) before modifying any messages. Reject either operation if either required mailbox is unavailable or ineligible for its role.
2. **Individual-message listing:** take the explicitly selected message identities (folder, `UIDVALIDITY`, UID) and classify only those messages.
3. **Grouped folder listing:** use `mark_thread_as_spam` with the selected representative message identities and resolve related physical messages within the effective `thread_multifolder` scope: folder-local when `false`, account-wide discovery using the approved `RTRM009` mechanism when `true`.
4. **Open `read_thread` view:** reuse `mark_as_spam` with the explicitly selected physical identities or all previously discovered related physical-message identities, respectively, grouped in `params.sources`, irrespective of `thread_multifolder`, without repeating discovery.
5. For **all spam-classification actions**, automatically omit messages physically located in the effective special `sent` and `junk` mailboxes determined by `RTGS`, regardless of how the messages were selected or discovered. Do not identify Sent messages merely through the `From` header. Do not move messages already in Junk again.
6. Group all eligible message identities by source mailbox; validate each folder's `UIDVALIDITY` and permissions, and reuse the approved `RTRM011` generic message-move mechanism to move them into `Junk` (`UID MOVE` or the approved `UIDPLUS` fallback), without downloading bodies or attachments.
7. Apply the existing partial/uncertain-result rules and synchronize actual affected folder lists, counters, and cached conversation membership. Postela does not itself train or administer a spam-classification engine as a result of this operation; any server-side learning triggered by movement to Junk belongs to the mail server.

**Unavailable required special-folder mappings during spam classification:**

1. Both `mark_as_spam` and `mark_thread_as_spam` require valid effective `sent` and `junk` mappings. If either mapping cannot be resolved or validated as available and eligible for its role, reject the operation without moving any messages.
2. Return an identifiable error for the unavailable required special folder. Never guess a Sent mailbox from its name or a message's `From` header. The same validation applies regardless of selection context.

**Explicit not-spam classification request:** Use `mark_as_not_spam` with `params.sources`, a nonempty array of source mailbox groups, each requiring `folder`, `uidvalidity`, and a nonempty array `uids`, reusing the multi-source request structure of `mark_as_spam`. Use the same request for explicitly selected physical messages and for all physical identities already returned by `read_thread` when classifying an entire open conversation. Resolve and validate the effective `junk` mailbox and `INBOX` on the backend, move only messages physically located in Junk to INBOX, and automatically omit messages in every other mailbox. Do not require additional parameters, repeat conversation discovery, or apply `thread_multifolder` to explicit source groups. The grouped-list conversation request is defined separately below.

```json
{
  "type": "request",
  "operation": "mark_as_not_spam",
  "params": {
    "sources": [
      {
        "folder": "Junk",
        "uidvalidity": 1742638800,
        "uids": [12583, 12584]
      }
    ]
  }
}
```

**Grouped-list conversation not-spam classification request:** Use `mark_thread_as_not_spam` with `params.messages`, a nonempty array of full physical identities (`folder`, `uidvalidity`, `uid`) of the selected conversation representatives, reusing the request structure of `mark_thread_as_spam`. Support one or more conversations selected from the grouped listing in the effective Junk mailbox. Determine the related physical messages exclusively within Junk, regardless of `thread_multifolder`, and move them into INBOX. Do not modify messages in any other mailbox. Resolve and validate the effective `junk` mailbox and INBOX according to the existing rules below.

```json
{
  "type": "request",
  "operation": "mark_thread_as_not_spam",
  "params": {
    "messages": [
      {
        "folder": "Junk",
        "uidvalidity": 1742638800,
        "uid": 12583
      }
    ]
  }
}
```

**Successful not-spam classification response:** For both `mark_as_not_spam` and `mark_thread_as_not_spam`, return `result.type: "success"` in the standard response envelope, using the requested operation name and omitting `result.data`, when all eligible messages are confirmed moved to INBOX, or when no eligible messages need to be moved because all selected messages are outside the effective Junk mailbox. For grouped-list requests, the applicable conversation membership within Junk must have been determined completely. Intentional exclusions of messages outside Junk are neither failures nor partial results. The required Junk and INBOX validations remain applicable. Synchronize affected listings and counters through the established mechanisms.

```json
{
  "type": "response",
  "operation": "mark_as_not_spam",
  "result": {
    "type": "success"
  }
}
```

**Partial not-spam classification response:** For both `mark_as_not_spam` and `mark_thread_as_not_spam`, reuse the approved partial spam-classification response schema and conditions, with INBOX as the destination and the requested operation name. When a confirmed move or intermediate copy exists but the operation is incomplete, return `result.type: "warning"`, `result.code: "message-move-incomplete"`, and `result.data.sources`. Preserve the common source-group structure (`folder`, `uidvalidity`, `moved_uids`, `copied_uids`, `failed_uids`, `uncertain_uids`), including all four outcome arrays, even though only the effective Junk mailbox can be a source of affected messages. Messages intentionally omitted because they are outside Junk must not appear in any outcome array. Preserve the existing verification, no-automatic-retry, and actual-state synchronization rules.

```json
{
  "type": "response",
  "operation": "mark_as_not_spam",
  "result": {
    "type": "warning",
    "code": "message-move-incomplete",
    "data": {
      "sources": [
        {
          "folder": "Junk",
          "uidvalidity": 1742638800,
          "moved_uids": [12583],
          "copied_uids": [12584],
          "failed_uids": [12585],
          "uncertain_uids": [12586]
        }
      ]
    }
  }
}
```

**Not-spam classification errors:** For both `mark_as_not_spam` and `mark_thread_as_not_spam`, when no complete move or intermediate copy to INBOX is confirmed and the operation fails or its outcome is uncertain, return `result.type: "error"` and the applicable `result.code`, using the requested operation name.

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The source folder does not exist. |
| `folder-not-selectable` | The source folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the source folder's current UIDVALIDITY. |
| `message-not-found` | A requested message or conversation representative does not exist. |
| `junk-unavailable` | The required effective Junk mailbox is unavailable or ineligible for its role. |
| `inbox-unavailable` | INBOX is unavailable or does not permit storing messages. |
| `thread-not-supported` | The server does not support THREAD=REFS; applies only to `mark_thread_as_not_spam`. |
| `message-move-not-supported` | Neither approved move mechanism is supported by the server. |
| `message-move-failed` | The affected messages could not be determined or moved. |
| `message-move-uncertain` | The move outcome cannot be established reliably. |

Only `message-move-uncertain` includes `result.data.sources`, grouping `uncertain_uids` by source `folder` and `uidvalidity`. Include only groups and UIDs whose move outcome is uncertain. All other errors omit `result.data`. Preserve the same partial-result precedence, verification and no-automatic-retry rules as for spam classification. Only the effective Junk mailbox can be the source of a not-spam move.

```json
{
  "type": "response",
  "operation": "mark_as_not_spam",
  "result": {
    "type": "error",
    "code": "message-move-uncertain",
    "data": {
      "sources": [
        {
          "folder": "Junk",
          "uidvalidity": 1742638800,
          "uncertain_uids": [12583, 12584]
        }
      ]
    }
  }
}
```

**Mark messages as not spam by moving them from Junk to INBOX:**

1. Provide `mark_as_not_spam`. Resolve the effective special `junk` source mailbox using `RTGS` and use the existing `INBOX` mailbox as destination. Validate that the source and destination are available and permit the operation; if the necessary destination is unavailable, do not move messages.
2. **Individual-message listing in Junk:** accept and move only the explicitly selected physical messages. **Grouped conversation listing in Junk:** use `mark_thread_as_not_spam` with the selected representative identities and resolve the conversations' related physical members **in Junk only**; do not expand the move to other folders even when `thread_multifolder = true`.
3. **Open `read_thread` view, individual message:** move only the selected message if physically located in Junk. **Whole open conversation:** use the physical message identities already discovered by `read_thread`, selecting **only those located in Junk**, independently of `thread_multifolder` and without repeating conversation discovery.
4. Leave messages in `INBOX`, `Sent`, and every other non-Junk mailbox **unchanged**. This operation does not use `thread_multifolder` to widen the affected set beyond Junk.
5. Validate each selected message's source-folder `UIDVALIDITY` and UID, and reuse the generic `move_messages` implementation from `RTRM011` (primary `UID MOVE`, approved `UIDPLUS` fallback). Use UID sets and batching where appropriate; do not retrieve bodies or attachments.
6. Apply the existing partial/uncertain-result rules and synchronize the affected message listings, counters, and cached conversation membership via the established account-session mechanisms.

**RTRM013 is complete for the approved scope.**

**Related requirements:** RFRM040–RFRM043, RFRM055, RFRM059, RFRM062; RTGS011–RTGS016; RTRM009, RTRM011; RTSN.

