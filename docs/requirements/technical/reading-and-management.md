# Reading and management

**Group:** `RTRM`

**Numbering:** `RTRM001`, `RTRM002`, `RTRM003`…

**Related requirements:** [Functional reading and management](../functional/reading-and-management.md) (`RFRM`), [Technical general settings](./general-settings.md) (`RTGS`), [Core architecture](./core-architecture.md) (`RTCA`), and [Sync and notifications](./sync-and-notifications.md) (`RTSN`).

## Scope

This document specifies the technical implementation of mailbox reading and management through IMAP, following the functional requirements in `RFRM`.

The requirements are introduced incrementally as their behavior is agreed. `RTRM001` covers folder hierarchy retrieval and status counters; `RTRM002` covers on-demand account storage usage and limit; `RTRM003` covers creation of individual mailboxes and subfolders; `RTRM004` covers folder renaming and movement; `RTRM005` covers folder deletion. `RTRM006` covers filtered, sorted, paginated individual-message listings. `RTRM007` covers grouped-conversation listings and their session cache. `RTRM008` covers individual-message reading, headers, and downloads. `RTRM009` covers conversation reading. `RTRM010` covers explicit IMAP flag updates, bulk read-state actions, and reuse of the established synchronization mechanisms. `RTRM011` covers message moves, archive/unarchive reuse, and safe handling of confirmed, partial, and uncertain outcomes. `RTRM012` covers selected-message deletion, permanent deletion, emptying folders, and deleting conversations from both grouped listings and open conversation views. `RTRM013` covers spam and not-spam classification using IMAP message moves and the approved conversation-scoping rules. `RTRM014` defines the approved advanced IMAP search contract, processing, result pagination, and session-cache lifecycle. Cross-cutting error transport and notification presentation are specified separately; remaining operations, if needed, belong in subsequent requirements.

## Technical requirements

### Folder inventory and status

#### RTRM001 — Retrieve folder hierarchy and status safely

Postela must obtain the complete hierarchy of available IMAP mailboxes for the authenticated account, **including unsubscribed and non-selectable folders**, without assuming a fixed namespace, hierarchy separator, or mailbox naming convention.

The backend must preserve each mailbox's full server-provided name, hierarchy separator, parent-child relationships, subscription information where provided, and attributes relevant to mailbox selectability and special-folder discovery. It must resolve effective special-folder roles according to `RTGS`, not infer them from folder names.

**Folder-tree request contract:** `get_folder_tree` requires no parameters and retrieves the complete folder hierarchy of the authenticated account.

```json
{
  "type": "request",
  "operation": "get_folder_tree"
}
```

**Folder-tree response contract:** Explicit `get_folder_tree` returns `type: "response"`, `operation: "get_folder_tree"`, and `result.type: "success"` (or `"warning"` for partial STATUS failures) with the complete hierarchy in `result.data`. Backend-initiated refreshes retain `type: "folder_tree"` and `data` with the same hierarchy schema. Retrieve the current inventory for each refresh; no folder-tree cache is maintained between retrievals in the initial implementation. Explicit failures use `result.type: "error"` under RTCA027–RTCA029.

**Nested hierarchy representation:** `data.folders` must be an array of root-level folder objects. Each folder object has a `path` containing its **full server-provided mailbox name**, a `name` containing its **individual mailbox component** (derived using the server-provided hierarchy separator, or the full name for a root mailbox), a required boolean `selectable` indicating whether the mailbox is marked `\\Noselect`, a required `subscribed` field of type `boolean | null`, and a `children` array containing its **direct subfolder objects recursively**; folders with no children have `children: []`. Do **not** include a redundant `parent` path field: parent-child relationships are expressed by nesting. Preserve the server's actual hierarchy and separator rather than deriving paths by joining names with an assumed `/` separator. Each folder retains the applicable status, subscription, selectability, and special-folder metadata specified here. The backend must use the actual IMAP hierarchy separator internally, but the initial `folder_tree` payload does not expose a separate `separator` property; the client already receives `path`, `name`, and `children`.

**Folder role:** Each folder object must contain a required `role` property whose value is `inbox`, `sent`, `drafts`, `trash`, `junk`, `archive`, or `null`. `inbox` identifies the protocol-defined INBOX mailbox (case-insensitive); it is not a configurable `SPECIAL-USE` mapping. The other five values represent the effective, distinct special-folder assignments resolved according to RTGS011–RTGS017, not raw IMAP attributes or guesses based on names. A mailbox without an effective assigned role has `role: null`. Unavailable mappings, including unresolved automatic discovery, remain subject to the existing RTGS reporting rules.

**Folder counters:** Each folder object must contain a `counters` object with required `messages` and `unseen` properties, each a non-negative integer or `null` when unavailable. Map IMAP `MESSAGES` to `counters.messages` and `UNSEEN` to `counters.unseen`. For non-selectable mailboxes both values are `null`; for partial status failures preserve independently established values. Do not include `flagged`, `deleted`, or additional counters in the initial contract, and do not issue extra IMAP queries to obtain them. `UIDVALIDITY` and `UIDNEXT` are technical status values, not counters.

**Subscription state:** Set `subscribed: true` only when the mailbox's subscription is confirmed; set `subscribed: false` only when its unsubscribed status is confirmed; otherwise use `subscribed: null` when the available IMAP information does not establish either state. Do not equate missing subscription information with an unsubscribed mailbox. Subscription status is independent of `selectable`, and unsubscribed mailboxes must still appear in the complete folder hierarchy.

Illustrative hierarchy fragment (other folder metadata omitted):

```json
{
  "type": "folder_tree",
  "data": {
    "folders": [
      {
        "path": "INBOX",
        "name": "INBOX",
        "role": "inbox",
        "selectable": true,
        "subscribed": true,
        "counters": {"messages": 120, "unseen": 8},
        "children": [
          {
            "path": "INBOX/Proyectos",
            "name": "Proyectos",
            "role": null,
            "selectable": false,
            "subscribed": true,
            "counters": {"messages": null, "unseen": null},
            "children": [
              {
                "path": "INBOX/Proyectos/Cliente A",
                "name": "Cliente A",
                "role": null,
                "selectable": true,
                "subscribed": false,
                "counters": {"messages": 12, "unseen": 2},
                "children": []
              }
            ]
          }
        ]
      },
      {
        "path": "Sent",
        "name": "Sent",
        "role": "sent",
        "selectable": true,
        "subscribed": null,
        "counters": {"messages": 45, "unseen": 0},
        "children": []
      }
    ]
  }
}
```

The example's `/` is illustrative, not a required IMAP hierarchy separator.

**Folder status retrieval:**

1. When the server supports `LIST-STATUS`, prefer `LIST` with `RETURN (STATUS (...))` to retrieve the hierarchy and the requested status values together.
2. Otherwise, retrieve the hierarchy with `LIST` and request `STATUS` individually for each selectable mailbox.
3. The requested status values are `MESSAGES`, `UNSEEN`, `UIDVALIDITY`, and `UIDNEXT`. `MESSAGES` and `UNSEEN` supply the folder's total and unread message counts. Missing status values must **never** be fabricated or interpreted as zero.
4. If `LIST-STATUS` completes but omits some requested status values for a selectable mailbox, issue a separate `STATUS` for **that mailbox** to retrieve the missing values, without repeating successful status requests for other mailboxes.

**Non-selectable mailboxes:**

- A mailbox marked `\Noselect` must remain visible in the returned hierarchy, including its descendant mailboxes.
- Set `selectable: false` for a mailbox carrying `\\Noselect`; otherwise set `selectable: true`, meaning the mailbox is eligible for an IMAP `SELECT` attempt, **not** guaranteeing that `SELECT` will succeed if server permissions or state prevent it. The field does not determine whether the mailbox can be renamed, deleted, moved, or used as a parent; those operations retain their independent server-side restrictions.
- Its `MESSAGES` and `UNSEEN` counters must be `null` rather than zero; their absence is **not itself an error**.
- Postela must not issue recovery `STATUS` requests for `\Noselect` mailboxes to fill in these counters.

**Partial `STATUS` failures:**

- Apply the already agreed connection-recovery policy: **up to three retries for temporary connection failures** affecting a status query. A definitive IMAP `NO` or `BAD` response must be reported without retrying it as a connection failure.
- If the status cannot be recovered, still return the complete hierarchy obtained by `LIST` and retain status information successfully obtained for other mailboxes.
- The affected unavailable counters must be returned as `null`. Values successfully received must not be overwritten with fabricated zeroes.
- A status failure must not turn an otherwise successfully retrieved hierarchy into a failed folder-list operation. For an explicit `get_folder_tree` query, return `result.type: "warning"` and `result.code: "folder-status-incomplete"`. Include the complete hierarchy in `result.data.folders` using the existing folder schema, and `result.data.failed_folders` as an array of full IMAP paths of the selectable mailboxes whose STATUS retrieval failed or remained incomplete after applicable recovery. Do not list individual failed counters: unavailable counters are represented by `null`. Do not include non-selectable mailboxes solely because their counters are unavailable. For an automatic refresh, send the complete `folder_tree` state update with the same folder schema and unavailable counters set to `null`, followed by the independent `type: "warning"`, `code: "folder-status-incomplete"` notification with `data.failed_folders` under RTSN005 and RTSN008. Omit `failed_folders` from the state update itself.

**`LIST` failures:**

- Apply up to **three retries** for temporary connection failures while retrieving the hierarchy; do not retry definitive IMAP `NO` or `BAD` responses as connection failures.
- If a complete folder inventory cannot be obtained after the applicable retries, use the stable code `folder-tree-retrieval-failed`. For explicit `get_folder_tree`, return the standard response with `result.type: "error"` and `result.code: "folder-tree-retrieval-failed"`, omitting `result.data`. For automatic refresh, send only the independent notification with root `type: "error"` and `code: "folder-tree-retrieval-failed"`, omitting `data`, under RTSN005–RTSN008. Do not send a replacement tree or present an incomplete hierarchy as complete. This differs from a complete hierarchy with partial STATUS failures.

```json
{
  "type": "response",
  "operation": "get_folder_tree",
  "result": {
    "type": "error",
    "code": "folder-tree-retrieval-failed"
  }
}
```

```json
{
  "type": "error",
  "code": "folder-tree-retrieval-failed"
}
```
- A client that already holds a previously retrieved hierarchy may keep it visible, but must identify it as **not refreshed**; this does not make the failed response a successful refresh.

Folder inventory changes and refreshes must follow the existing account-wide monitoring and special-folder resolution rules in `RTSN` and `RTGS`. This requirement does not introduce separate polling or per-client persistent IMAP monitoring connections.

**Related requirements:** RFRM001–RFRM002, RFRM005, RFRM011; RTGS011–RTGS021; RTSN003–RTSN006.

### Storage quota

#### RTRM002 — On-demand storage usage and limit through IMAP

Postela must expose only two storage-quota values to clients: **used space** (`used`) and **storage limit** (`limit`). Each value must be expressed in **bytes**, or be `null` if it cannot be established. Other IMAP quota resources, including `MESSAGE`, are outside the initial implementation scope.

**Quota request contract:** `get_quota` requires no parameters and retrieves storage quota information for the authenticated account under the retrieval and scope rules below.

```json
{
  "type": "request",
  "operation": "get_quota"
}
```

**Quota delivery contract:** Explicit `get_quota` returns the standard response with `result.type: "success"` and `result.data` containing `used` and `limit` in bytes (or `null` when unavailable). Automatic quota refresh retains `type: "quota"` and the same underlying `data` schema, scoped to the enabled quota context under RTSN008 and RTSN017. Explicit retrieval remains independent of that flag.

```json
{
  "type": "quota",
  "data": {
    "used": 524288000,
    "limit": 1073741824
  }
}
```

A successful retrieval with unavailable values still uses `result.type: "success"` and quota values in `result.data` for an explicit request, or the `quota` state-update message for an automatic refresh. Actual retrieval failures use only the applicable error contract below.

**Retrieval and interpretation:**

1. Retrieve fresh quota information on each explicit client request, independently of the session's context flags. Do not query quotas as part of routine folder inventory or message-list loading. Automatic retrieval follows the enabled quota contexts and reconnection rules below.
2. Start with the IMAP `GETQUOTAROOT INBOX` command. Postela must **not query every mailbox** solely to construct a full account quota overview.
3. Read the usage and limit of the `STORAGE` resource returned by the server and convert both values from IMAP's **1024-byte units** into bytes.
4. Do not treat an absent value, missing `STORAGE` resource, or lack of supported quota information as a numerical zero. Return `null` for any value that cannot be determined reliably.
5. A quota returned for `INBOX` must **not be labeled or presented as the account-wide quota unless its scope is established by the server information**. If multiple quota roots or insufficient scope information prevent establishing one account-wide used/limit pair, Postela must not choose a root arbitrarily, sum independent or overlapping roots, or invent totals. Unverifiable account-wide values remain `null`.

**Context-dependent automatic refresh (no quota result cache):**

- Do not cache quota results between retrievals or maintain a separate first-request or tracking flag. Each explicit quota request retrieves current values from IMAP.
- Relevant message or mailbox changes detected through shared account monitoring, or performed successfully through Postela, trigger a single quota retrieval per affected account when at least one connected authorized session has enabled its `quota` context. Distribute that result to the corresponding sessions whose context remains enabled. Do not query solely for automatic quota delivery when no connected session requires it.
- Related changes may be coalesced to avoid duplicate queries within the existing automatic refresh mechanism. Do not retain the result for later requests.
- Refresh from server-reported quota values; do not calculate usage or limits by guessing the storage effects of mailbox operations.
- Preserve the pending-update mechanism for disconnected valid sessions and IMAP monitoring recovery under `RTSN017`. Recover quota through a fresh IMAP retrieval when the relevant pending update is processed. Enabling the quota context does not itself trigger retrieval under `RTSN008`.

**Failures and recovery:**

- For temporary connection failures during `GETQUOTAROOT INBOX`, apply the previously agreed policy of **up to three retries**.
- Definitive IMAP `NO` and `BAD` responses must be reported without retrying them as transient connection failures.
- If quota retrieval fails after the applicable retries, use the stable code `quota-retrieval-failed`. For explicit `get_quota`, return the standard response with `result.type: "error"` and `result.code: "quota-retrieval-failed"`, omitting `result.data`. For automatic refresh, send only the independent notification with root `type: "error"` and `code: "quota-retrieval-failed"`, omitting `data`, under RTCA027, RTCA029, and RTSN008. Do not send a `quota` message or replacement values for a failed retrieval. A query failure must not be presented as a confirmed absence of quotas.

```json
{
  "type": "response",
  "operation": "get_quota",
  "result": {
    "type": "error",
    "code": "quota-retrieval-failed"
  }
}
```

```json
{
  "type": "error",
  "code": "quota-retrieval-failed"
}
```
- If quota retrieval is unsupported or the required values are not provided, return successful quota data in the applicable response or state-update envelope, with `null` for each unavailable value, retaining any reliably established value. Distinguish such unavailability from a failed query and from a genuine zero.

**Related requirements:** RFRM003–RFRM004, RFRM063; RTCA023–RTCA025; RTSN003–RTSN006.


### Folder creation

#### RTRM003 — Create an individual IMAP mailbox or subfolder

Postela must expose an operation that creates **exactly one folder per request**. The client supplies the new folder's name and either:

- **Root placement:** create the new folder at the applicable account mailbox root.
- **Child placement:** identify an existing parent folder in which the new folder will be created.

The backend must validate that a specified parent exists in the current IMAP folder inventory. It must construct the target **full IMAP mailbox name** from the server-reported hierarchy separator, namespace, and selected parent, without assuming that the separator is `/` or automatically creating additional intermediate folders.

**Folder creation request:** `create_folder` requires `params.name`, the new folder's name. The optional `params.parent` identifies the existing parent by its full IMAP mailbox path. If omitted, create the folder at the applicable account mailbox root. The backend constructs the full target path using the server-provided hierarchy separator and namespace.

```json
{
  "type": "request",
  "operation": "create_folder",
  "params": {
    "name": "Proyectos",
    "parent": "INBOX"
  }
}
```

**Parent eligibility:**

- An existing folder with `\Noselect` may be used as a parent when the server allows children beneath it: message selectability is separate from the ability to contain subfolders.
- A folder marked `\Noinferiors` must **not** be offered or accepted as a parent.
- Other server-side restrictions still apply; the backend must not assume that a parent is writable solely because it lacks `\Noinferiors`.

**Name validation and creation:**

1. Reject an empty new-folder name.
2. Reject any new-folder name containing the hierarchy separator announced by the IMAP server, preventing one request from creating multiple hierarchy levels through an embedded separator.
3. Do not impose arbitrary additional character restrictions; defer the server-specific definitive name validation to IMAP.
4. If a mailbox with the requested full name already exists in the selected hierarchy level, return an explicit duplicate-name error. Do **not** silently rename it, append a numeric suffix, or otherwise modify the requested name.
5. Issue **one IMAP `CREATE` command** for the validated full mailbox name. Postela must not proactively create missing intermediate parent mailboxes.
6. A successfully created folder must not automatically be assigned a Postela special-folder role. The resulting inventory and any server-advertised `SPECIAL-USE` information remain subject to the existing `RTGS` special-folder resolution rules.

**Connection loss and uncertain completion:**

- A `CREATE` command modifies server state. If the connection is lost after sending it and Postela cannot determine whether the server completed it, **do not blindly repeat the command**.
- First attempt a fresh, reliable `LIST` check for the specific requested full mailbox name, validating the actual returned name rather than treating an unrelated wildcard match as confirmation.
- If a reliable check confirms that the requested folder exists, return the same successful creation response as for a confirmed `CREATE`, regardless of whether the interrupted command itself can be established as the cause. This recovery rule does not change the duplicate-name rejection before `CREATE`.
- If a reliable check confirms the folder does not exist, Postela may retry `CREATE`, subject again to the same validation and uncertainty-handling rules.
- If the outcome cannot be verified, return an identifiable **uncertain-result error**, not an invented success or a definitive creation failure.
- Report definitive IMAP `NO` or `BAD` responses as failures rather than retrying them as connection errors.

**Folder creation response:** When creation is confirmed, or the requested folder's existence is reliably verified following uncertain completion of `CREATE`, return `result.type: "success"`. Do not include the folder path in the response. The requesting frontend will explicitly retrieve the current folder hierarchy using `get_folder_tree` after successful creation.

```json
{
  "type": "response",
  "operation": "create_folder",
  "result": {
    "type": "success"
  }
}
```

**Folder creation errors:** Use the standard error contract under RTCA029 without `data`, with the following codes:

| Code | Condition |
| --- | --- |
| `invalid-folder-name` | Empty or invalid new-folder name. |
| `folder-parent-not-found` | The specified parent folder does not exist. |
| `folder-parent-not-allowed` | The specified parent folder does not permit subfolders. |
| `folder-already-exists` | The target folder already exists before attempting creation. |
| `folder-creation-failed` | Confirmed creation failure. |
| `folder-creation-uncertain` | The creation outcome cannot be verified. |

Following a confirmed creation, refresh or propagate the affected folder inventory, counters, and relevant special-folder state to active sessions of that account using the existing shared synchronization architecture. Do not establish an additional persistent IMAP monitoring connection for this operation.

**Related requirements:** RFRM001–RFRM002, RFRM006, RFRM011; RTGS011–RTGS021; RTSN003–RTSN006.

### Folder renaming and movement

#### RTRM004 — Rename or move existing IMAP folders

Postela must expose **two distinct operations**, `rename_folder` and `move_folder`, both implemented using the IMAP `RENAME` command:

- **Rename:** replace the selected folder's final name component while retaining the existing parent and namespace.
- **Move:** keep the selected folder's final name component while changing its parent, or moving it to the applicable mailbox root.

The backend must use the full IMAP folder names and hierarchy separators obtained from the server. Both operations must preserve the original mailbox's messages and descendant hierarchy as the server allows. The server's `RENAME` semantics, not a sequence of client-side folder-copy operations, are authoritative.

**Folder renaming request:** `rename_folder` requires `params.path`, the full IMAP path of the existing folder, and `params.name`, its new final name component. The backend retains the existing parent and namespace.

```json
{
  "type": "request",
  "operation": "rename_folder",
  "params": {
    "path": "INBOX/Proyectos",
    "name": "Trabajo"
  }
}
```

**Folder renaming response:** On confirmed successful renaming, or when the requested name already matches the existing name (success with no changes), return `result.type: "success"`. The requesting frontend will explicitly retrieve the current folder hierarchy using `get_folder_tree` after a successful response.

```json
{
  "type": "response",
  "operation": "rename_folder",
  "result": {
    "type": "success"
  }
}
```

**Folder movement request:** `move_folder` requires `params.path`, the full IMAP path of the existing folder. The optional `params.parent` identifies the destination parent by its full IMAP path. If omitted, move the folder to the applicable mailbox root. The backend retains the folder's existing final name component.

```json
{
  "type": "request",
  "operation": "move_folder",
  "params": {
    "path": "INBOX/Proyectos",
    "parent": "INBOX/Trabajo"
  }
}
```

**Folder movement response:** On confirmed successful movement, or when the folder is already in the requested location (success with no changes), return `result.type: "success"`. The requesting frontend will explicitly retrieve the current folder hierarchy using `get_folder_tree` after a successful response.

```json
{
  "type": "response",
  "operation": "move_folder",
  "result": {
    "type": "success"
  }
}
```

**Validation before `RENAME`:**

1. The source must be an existing folder. **`INBOX` itself must never be renamed or moved**, even if the server permits it; its subfolders may be renamed or moved where eligible.
2. For a move to a parent folder, verify that the destination parent exists. Allow an existing `\Noselect` parent when the server permits subfolders, but reject a parent with `\Noinferiors`. Other server restrictions remain authoritative.
3. Reject moving a folder into **itself or any of its descendants**, preventing circular or self-nesting hierarchies.
4. Reject a target full mailbox name already occupied by **another folder**. Do not overwrite, merge, or silently generate an alternative name. The same restriction applies to conflicting descendants where they can be determined before execution.
5. Reject invalid requested final folder names under the single-component naming restrictions established for creation in RTRM003, including empty names and embedded hierarchy separators. The server performs definitive validation.
6. If the requested name and parent already match the current state, return **success with no changes** and do not issue `RENAME`. This is distinct from a destination occupied by another folder.

**Connection loss and uncertain outcome:**

- Because `RENAME` changes server state, do **not** blindly repeat it after a lost connection when its completion is unknown.
- Obtain a reliable refreshed `LIST` inventory covering the source, target, and affected descendants. Check full mailbox names and hierarchy relationships to distinguish a completed move/rename from no change or a partial/uncertain result.
- If the entire expected rename or move is confirmed, treat the IMAP change as completed and proceed with the special-folder mapping updates described below.
- If the inventory reliably confirms that **no change occurred**, Postela may retry `RENAME`, subject to the same validation and failure-handling safeguards.
- If the observed result is **partial or uncertain**, return the applicable uncertain-result error without `data` and do not attempt additional modifications or automatic rollback. Keep the verification state internal to the backend. Definitive IMAP `NO` or `BAD` responses must be reported as failures, not automatically retried as connection errors.

**Folder renaming and movement errors:** Use the standard error contract under RTCA029 without `data`, with the following codes as applicable to each operation:

| Code | Condition |
| --- | --- |
| `folder-not-found` | The source folder does not exist. |
| `invalid-folder-name` | The requested new folder name is invalid. |
| `folder-parent-not-found` | The destination parent does not exist. |
| `folder-parent-not-allowed` | The destination parent does not permit subfolders. |
| `folder-already-exists` | The target path is occupied by another folder. |
| `folder-protected` | An attempt is made to rename or move INBOX itself. |
| `invalid-folder-destination` | An attempt is made to move a folder into itself or one of its descendants. |
| `folder-rename-failed` | Confirmed renaming failure. |
| `folder-move-failed` | Confirmed movement failure. |
| `folder-rename-uncertain` | The renaming outcome cannot be confirmed. |
| `folder-move-uncertain` | The movement outcome cannot be confirmed. |

**Preserve account special-folder assignments:**

Following a confirmed IMAP rename or move, Postela must determine which explicit special-folder mappings refer to the renamed/moved folder or descendants whose full names have changed.

- For existing **user overrides**, update each affected full mailbox name in the account's `special_folders` preference while preserving unrelated assignments.
- For affected **administrator-defined mappings**, leave TOML unchanged and create the appropriate account-specific user override with the new full mailbox name.
- For **automatically discovered `SPECIAL-USE` mappings**, refresh discovery from the server; do not create an unnecessary explicit override.
- The account's effective mappings must continue to respect the precedence and validation rules in RTGS. Changes to the `special_folders` preference must use the agreed SQLite atomic-update semantics.

**If SQLite updating the mappings fails after successful IMAP `RENAME`:**

1. **Do not automatically reverse or repeat the successful IMAP rename/move.**
2. Report partial success in the operation response with `result.type: "warning"`, `result.code: "special-folders-update-failed"`, and `result.data.roles` containing only roles whose assignments could not be updated. The rename or move is confirmed; do not retry or reverse it solely because the SQLite update failed.
3. Preserve enough source/destination and affected-mapping information to retry the **mapping update only**, without executing `RENAME` again. Do not silently mark the saved mappings as corrected when the SQLite transaction failed.
4. Refresh the actual folder hierarchy and special-folder availability and notify other active sessions of the same account of the real observed state, distinguishing committed mappings from unavailable/stale ones.

All operation failures must follow RTCA036–RTCA037's cross-cutting structured logging and sensitive-data protections. Following successful or partially successful server changes, use the existing shared IMAP monitoring and session notification mechanisms rather than creating additional persistent connections.

**Related requirements:** RFRM007–RFRM011; RTGS013–RTGS021, RTGS027; RTCA036–RTCA037; RTSN003–RTSN006.

### Folder deletion

#### RTRM005 — Delete IMAP folders under administrator policies

Postela must support deleting a single existing IMAP folder, optionally including its descendants, under the three administrator-controlled policies defined in RTGS027:

- `allow_delete_nonempty_folders` (default `false`): whether to empty mailboxes containing messages before deleting them.
- `allow_recursive_folder_deletion` (default `false`): whether to delete descendant mailboxes.
- `allow_delete_special_folders` (default `false`): whether to delete folders resolved as special-use roles.

**`INBOX` itself must never be deleted** regardless of these settings. Subfolders of INBOX may be deleted when independently permitted. IMAP `DELETE` does not delete descendant mailboxes; recursive deletion must process **deepest descendants first, parent last**, using separate IMAP operations.

**Folder deletion request:** `delete_folder` requires only `params.path`, the full IMAP path of the existing folder to delete. No additional operation parameters are needed: the scope and permitted deletion behavior are determined by the three administrator policies above and the existing validation rules.

```json
{
  "type": "request",
  "operation": "delete_folder",
  "params": {
    "path": "INBOX/Proyectos"
  }
}
```

**Folder deletion success response:** When deletion of the requested folder and, where applicable, all its descendants is confirmed, return `result.type: "success"`. The requesting frontend will explicitly retrieve the current folder hierarchy using `get_folder_tree` after a successful response.

```json
{
  "type": "response",
  "operation": "delete_folder",
  "result": {
    "type": "success"
  }
}
```

**Full preflight before any modification:**

1. Obtain a sufficiently current server folder hierarchy, including descendants, and determine the scope of the requested operation. If descendants exist but `allow_recursive_folder_deletion = false`, reject the operation without deleting anything.
2. Identify all affected special-folder roles. If `allow_delete_special_folders = false` and any affected mailbox is special, or if the operation targets `INBOX` itself, **reject the complete operation** and identify the blocking mailboxes before changing anything.
3. Retrieve `MESSAGES` via `STATUS` for each affected selectable mailbox where the count is needed for validation or emptying. Non-selectable `\Noselect` hierarchy nodes do not require message-count recovery solely to determine whether they contain selectable messages.
4. If `allow_delete_nonempty_folders = false` and any affected mailbox has messages, reject the whole operation and identify the nonempty mailboxes. If any required status is unavailable, **do not assume a `null` count means empty**.
5. On temporary connection failures during required `STATUS` queries, apply **up to three retries**. Definitive IMAP `NO` or `BAD` responses are errors, not transient connection failures. If the count still cannot be reliably determined, reject the **entire operation before emptying or deleting any folder** and return the affected mailbox and error.
6. Resolve the effective `delete_to_trash` setting and Trash mapping. If `delete_to_trash = true` and the currently configured Trash mailbox is **within the deletion subtree**, reject the entire operation as incompatible, even when `allow_delete_special_folders = true` and even when the requested folder is Trash itself. To permit deletion, the user must first choose an existing Trash mailbox **outside** the subtree. Postela must never remap Trash automatically.
7. Where moving messages to Trash will be required, validate that the resolved Trash destination is available before beginning. If not, reject rather than silently switching to permanent deletion.

These validations are not an isolation guarantee against concurrent changes by another IMAP client. The backend must respect actual IMAP permissions and the current results of each operation.

**Emptying before folder deletion:**

- If `allow_delete_nonempty_folders = true`, empty each affected mailbox containing messages before executing IMAP `DELETE` for that mailbox, following `delete_to_trash`.
- With `delete_to_trash = true`, move messages into the configured Trash mailbox. With `delete_to_trash = false`, permanently delete messages.
- Messages deleted **from Trash itself** follow the pre-existing permanent-delete rule when deleting that folder is permitted under the effective settings; this does not bypass the incompatibility check above.
- A failure during emptying must **stop the entire remaining operation**, leaving the affected folder undeleted, and report any message changes already completed and the error. Do not automatically reverse completed moves or deletions.
- Do not empty descendants when performing a nonrecursive folder deletion.

**Execution and partial results:**

- After preflight, process folders deepest-first. A completed deletion of one child is not rolled back when a later child fails.
- At the **first failure** to empty or delete a folder, stop immediately; do not process remaining siblings or ancestors.
- Report separately the mailboxes confirmed deleted, any confirmed message changes before failure, the step where the operation stopped, and the error. Never claim that a partially successful recursive deletion was atomic or complete.
- Refresh the actual server folder inventory and special-folder availability, and notify affected sessions of the same account through the existing IMAP monitoring architecture.

**Folder deletion partial-result response (basic contract):** When deletion is incomplete but some folders or message changes have been confirmed, return `result.type: "warning"`, `result.code: "folder-deletion-incomplete"`, and `result.data` containing `deleted_folders` (confirmed deleted full paths, empty if none), `path` (folder at which execution stopped), `step` (`empty` or `delete`), and `code` (specific interruption code). Include `result.data.message_changes` only when message changes have been confirmed: an array of objects containing `path`, `moved` (number confirmed moved to Trash), and `deleted` (number confirmed permanently deleted). Do not include message UIDs or count uncertain changes.

```json
{
  "type": "response",
  "operation": "delete_folder",
  "result": {
    "type": "warning",
    "code": "folder-deletion-incomplete",
    "data": {
      "deleted_folders": [
        "INBOX/Proyectos/2024"
      ],
      "path": "INBOX/Proyectos/2025",
      "step": "delete",
      "code": "folder-deletion-uncertain"
    }
  }
}
```

**Unknown outcome after connection loss during IMAP `DELETE`:**

1. Do **not** automatically repeat a `DELETE` command when its outcome is uncertain.
2. Obtain a reliable fresh `LIST` inventory for the affected mailbox and hierarchy.
3. If the mailbox no longer exists, record the deletion as confirmed; do not attempt to delete it again.
4. If it still exists, verify its actual current state and permissions before a possible retry; its continued presence alone does not prove the previous attempt had no effects.
5. If a reliable determination is impossible, return an identifiable **uncertain-result error** and stop all remaining destructive operations.

**Folder deletion error codes:** Use the standard error contract under RTCA029 with the following codes as applicable when the operation cannot be completed:

| Code | Condition |
| --- | --- |
| `folder-not-found` | The requested folder does not exist. |
| `folder-protected` | An attempt is made to delete INBOX itself. |
| `recursive-folder-deletion-not-allowed` | The folder has descendants and recursive deletion is not permitted. |
| `special-folder-deletion-not-allowed` | Deletion of an affected special folder is not permitted. |
| `nonempty-folder-deletion-not-allowed` | Deletion of folders containing messages is not permitted. |
| `folder-status-unavailable` | The contents of an affected folder cannot be reliably determined. |
| `trash-in-deletion-scope` | Trash is within the deletion subtree and `delete_to_trash` is enabled. |
| `trash-unavailable` | No valid Trash destination is available for moving messages. |
| `folder-emptying-failed` | Confirmed failure during emptying. |
| `folder-emptying-uncertain` | The emptying outcome cannot be verified. |
| `folder-deletion-failed` | Confirmed failure during deletion. |
| `folder-deletion-uncertain` | The deletion outcome cannot be verified. |

**Folder deletion error details:** Include `result.data` only for `special-folder-deletion-not-allowed` (`folders`: array of full IMAP paths of the blocking special folders), `nonempty-folder-deletion-not-allowed` (`folders`: array of full IMAP paths of the nonempty folders), and `folder-status-unavailable` (`path`: full IMAP path of the folder whose contents could not be verified). All nine other folder deletion error codes above omit `data`.

**Special-folder mappings after confirmed deletions:**

- When Postela confirms deletion of a mailbox assigned to one or more special-folder roles, explicitly set every affected role to `null` in the account-wide `special_folders` property stored in `user_preferences`. This applies to affected descendants in recursive deletions as well.
- An **explicit `null`** means that the role is unassigned and takes precedence over administrator-defined mappings and IMAP `SPECIAL-USE` discovery. An **absent property** means there is no user override, so the usual RTGS resolution rules apply. Do not treat these states as interchangeable.
- Do not automatically choose, create, or assign a replacement special mailbox. Preserve all unaffected roles and preferences.
- Only update mappings for mailboxes **confirmed deleted**. In a partial recursive deletion, do not clear mappings for mailboxes still present or whose removal could not be verified. Use the established account-wide partial-update and SQLite transaction semantics.
- Notify all active sessions of the affected account about the confirmed folder changes and the resulting special-folder availability.

**SQLite failure after a successful IMAP deletion:**

1. Do **not** attempt to restore or repeat a mailbox deletion that has already succeeded on the IMAP server.
2. Record the SQLite failure as an `ERROR` under RTCA036–RTCA037. Return `result.type: "warning"` and code `special-folders-update-failed` with `result.data.roles` when deletion itself completed. If deletion is also incomplete, return `result.code` as the array `["folder-deletion-incomplete", "special-folders-update-failed"]` under RTCA029. Preserve the existing partial-deletion fields in `result.data` and add `roles` directly to that same object for the affected special-folder mappings. Neither warning code is primary; do not use a nested warnings array.
3. Preserve sufficient information about the confirmed deletions and affected roles to retry **only the SQLite preference update**, without executing IMAP `DELETE` again.
4. Refresh the actual folder hierarchy and notify account sessions of the server changes, distinguishing the confirmed IMAP result from stale or uncommitted preference mappings.
5. For recursive operations, update or retry mappings **only for mailboxes whose deletion has been confirmed**, regardless of whether other deletions failed or remain uncertain.

Failures and incomplete results must be logged in accordance with RTCA036–RTCA037, without exposing credentials or message content. This requirement does not create an additional per-client IMAP monitoring connection.

**Related requirements:** RFRM010–RFRM011, RFRM035–RFRM037; RTGS014–RTGS022, RTGS027; RTCA036–RTCA037; RTSN003–RTSN006.

### Individual-message listing, filtering, and pagination

#### RTRM006 — Server-side filtering, sorting, and paginated individual-message listings

When the effective `thread_view` preference is `false`, or conversation grouping is unavailable, Postela must retrieve **individual-message** folder listings using the server's IMAP search and sorting facilities wherever supported. **Filtering precedes sorting, and sorting precedes pagination.** Apply `[pagination].max_number_pages` under `RTGS004` to the accessible page range for both explicit page retrieval and automatic refresh. Preserve actual result counts; report the accessible page count, and clamp requests exceeding that count to the last accessible page. The backend must not download all messages or all their metadata merely to construct a page.

**Folder listing request (required parameters):** The common `get_folder_messages` operation requires `params.path` (the full IMAP folder path, string) and `params.page` (the requested page, integer, using one-based page numbering). Other listing parameters are optional; when omitted, use the effective user preferences and apply no quick filters.

```json
{
  "type": "request",
  "operation": "get_folder_messages",
  "params": {
    "path": "INBOX",
    "page": 1
  }
}
```

**Optional pagination and sorting parameters:** `params.page_size` and `params.sort` are independent optional temporary overrides. `page_size` uses the existing integer page-size bounds under RTGS004; `sort` uses the existing object structure with `by` and `direction` under RTGS006. If omitted, use the corresponding effective user preference. If supplied, validate and apply the value to the requested listing without modifying stored preferences. Automatic refreshes retain these values while that listing remains active.

```json
{
  "type": "request",
  "operation": "get_folder_messages",
  "params": {
    "path": "INBOX",
    "page": 1,
    "page_size": 50,
    "sort": {
      "by": "date",
      "direction": "desc"
    }
  }
}
```

**Folder selection and effective options:**

1. Select or examine the requested selectable mailbox using a non-persistent, on-demand IMAP connection. Obtain its current `UIDVALIDITY` and validate it against any cached UID results for that folder.
2. Determine the effective `page_size` and `sort` from `RTGS`, subject to valid temporary request overrides. Changing the listing's sorting or quick filters must not modify stored `user_preferences`.
3. Consult the account's existing IMAP capability cache under `RTCA`; do not issue a fresh `CAPABILITY` before every page request solely for this purpose.
4. Expose the effective available sorting criteria, direction, and any fallback to the client through the agreed capability and response contract, without exposing raw IMAP extension names as product-level features.

**Optional quick-filter request parameter:** `params.filters` is an optional object containing the independent optional boolean properties `unread` and `flagged`, each defaulting to `false`. Omitting `filters` applies no quick filters. When both properties are `true`, apply the approved AND semantics. Automatic refreshes retain the active listing's filters. This contract applies to both individual-message and grouped-conversation listings.

```json
{
  "type": "request",
  "operation": "get_folder_messages",
  "params": {
    "path": "INBOX",
    "page": 1,
    "filters": {
      "unread": true,
      "flagged": true
    }
  }
}
```

**Folder-local quick filters:**

- No quick filter: use the equivalent of IMAP `ALL`.
- Unread: use IMAP `UNSEEN`.
- Flagged: use IMAP `FLAGGED`.
- Unread **and** flagged: combine the IMAP search keys with **AND** semantics (`UNSEEN FLAGGED`).
- Apply these criteria **only to the selected mailbox**, never to its descendants or to related messages in other folders, irrespective of `thread_multifolder`.
- Supply the search criteria directly to `SORT` when sorting is available; otherwise use `UID SEARCH`. Do not fetch complete messages or evaluate these filters against downloaded message bodies.

**Server-side sorting and pagination strategy:**

1. **`CONTEXT=SORT` available:** prefer extended `UID SORT` with `RETURN (PARTIAL start:end)`, passing the sorting criteria and IMAP search keys in the same operation. Retrieve only the UID interval for the requested page from the server; no Postela ordered-UID result cache is required for this strategy.
2. **`SORT` available without `CONTEXT=SORT`:** use `UID SORT` with the applicable search keys so the server performs both filtering and sorting. This returns the complete ordered UID result; Postela extracts the requested page's UID range. Reuse the session's ordered-UID cache as defined below.
3. **No usable `SORT`:** apply quick filters with `UID SEARCH`, paginate the server-provided results, and **do not sort locally**. Inform the client that the requested sorting is unavailable. In particular, do not retrieve an entire folder's metadata to emulate sorting.
4. `ESORT` by itself does **not** establish support for `PARTIAL` on sorted results; choose the partial sorted-result strategy only when the required capability is actually available.
5. Apply the previously agreed sorting fallbacks: if `sender_name` is unavailable, prefer `sender_email` with the same direction; for other unavailable criteria, prefer date descending and then another server-supported criterion if applicable. If no usable sorting criterion exists, use the unsorted server-provided results. Preserve the saved preference during any temporary fallback.
6. A page must always be determined from the **entire matching result in the effective order**, not by sorting only the messages fetched for that page. If the selected criteria return no UIDs, return an empty page rather than making an invalid `FETCH` request.

**Native sorting criteria:** For both individual-message and grouped-conversation folder listings, map `date` to IMAP `DATE`, `sender_email` to `FROM`, and `subject` to `SUBJECT` when `SORT` is available. Expose `sender_name` using `DISPLAYFROM` only when both `SORT` and `SORT=DISPLAY` are advertised. Under RFC 5256, `FROM` sorts the first From address's mailbox (local part), not the full email address including its domain. This explicitly accepted limitation applies to the folder-list `sender_email` criterion; retain the native server ordering and do not fetch the complete folder metadata to emulate full-address ordering. Advanced-search sorting under RTRM014 continues to use the complete sender email address. Preserve the existing preference identifiers and fallback semantics.

**Ordered-UID cache (only for the `UID SORT` fallback):**

- Maintain **at most one ordered-UID cache per authenticated session**, independent of other sessions of the same account. Store UIDs as `[]uint32`, not message bodies, metadata, or a persistent message index.
- The cache represents a specific mailbox, its `UIDVALIDITY`, effective sorting criterion and direction, and active quick-filter combination. Replace it when the session requests a different mailbox, sorting, or filtering; do not reuse UID results for a different query.
- Use the administrator-configurable capacity defined in `RTGS007`, defaulting to automatic sizing under `RTCA007`. If a `UID SORT` result exceeds that limit, resolve the current page from the full returned UID list and then discard it **without retaining a truncated cache**. Later pages within the configured pagination limit must remain accessible and may require repeating `UID SORT`.
- Invalidate the affected session caches on relevant IMAP notifications, including message arrival, expunge or movement, changes that can affect filtering or ordering, and a changed `UIDVALIDITY`. Do not invalidate unrelated account sessions' caches unless their cached results are also affected.
- **Regenerate only on demand:** invalidation does not immediately launch another `UID SORT`. Rebuild the applicable cache the next time that session requests a listing.
- Keep the cache across transient WebSocket reconnections while the backend session remains valid. Release it immediately on logout or any session invalidation, including reconnection-period expiration and backend restart. Follow the existing session lifecycle; no additional persistent IMAP connection is introduced.

**Individual-message list delivery:** The common `get_folder_messages` operation requests a paginated folder listing; the backend selects individual-message or grouped-conversation delivery according to effective `thread_view` and capabilities. Explicit individual-message retrieval returns `result.type: "success"` and `result.data` with `mode: "message_list"` plus the established listing data. Automatic refresh retains `type: "message_list"` with its existing `data` schema, without the extra mode field. Explicit failures use `result.type: "error"` with the corresponding code.

**Common folder-list pagination response:** Both `message_list` and `thread_list` include `data.pagination` with `page` (effective returned page), `page_size` (effective page size), `total_items` (actual total matching messages or conversations, according to listing mode), and `total_pages` (number of accessible pages subject to the administrator's page-count limit under RTGS004). Use this same structure for explicit retrieval and automatic refresh under RTSN009.

```json
{
  "pagination": {
    "page": 2,
    "page_size": 50,
    "total_items": 7450,
    "total_pages": 100
  }
}
```

**Folder-list page bounds and empty results:** For both individual-message and grouped-conversation listings, clamp integer page requests below 1 to page 1 and requests above the last accessible page to that last page. Keep requests within the accessible range unchanged. If no results match, return page 1 with an empty list, `total_items: 0`, and `total_pages: 0`. Always report the effective page and page size. Apply these rules to explicit retrieval and automatic refresh, consistently with the advanced-search page-bound behavior in RTRM014.

**Common folder identity in listing responses:** Both `message_list` and `thread_list` include `data.path` (the full IMAP folder path) and `data.uidvalidity` (the current UIDVALIDITY of that folder). Each individual message or conversation representative is identified by its own `uid`, without repeating the shared folder path or UIDVALIDITY in every entry.

**Common effective sorting and quick filters in listing responses:** Both `message_list` and `thread_list` always include `data.sort` and `data.filters`. The `sort` object uses `by` and `direction`, reflecting the ordering actually applied, or is `null` when no configurable sorting criterion is available. The `filters` object always includes both boolean properties `unread` and `flagged`, reflecting the active quick filters, including when both are false. This identifies the effective listing context for explicit retrieval and automatic refresh under RTSN009 without modifying stored preferences.

```json
{
  "sort": {
    "by": "date",
    "direction": "desc"
  },
  "filters": {
    "unread": false,
    "flagged": true
  }
}
```

**Individual-message entry structure:** Each entry in the `data.messages` array of `message_list` uses the JSON structure below. Reuse the same message metadata for grouped-conversation representatives under RTRM007 and advanced-search entries under RTRM014 (with their separately required identity and conversation fields). `size` is the complete message size in bytes; `flags` includes the boolean fields `read`, `answered`, `flagged`, and `draft`; `has_attachments` indicates downloadable attachments. Do not include recipients, body previews, or attachment metadata in these listing entries.

```json
{
  "uid": 12583,
  "subject": "Reunión de proyecto",
  "from": {
    "name": "Pedro García",
    "email": "pedro@example.com"
  },
  "date_sent": "2026-12-12T10:30:00+01:00",
  "date_received": "2026-12-12T10:30:05+01:00",
  "size": 24580,
  "flags": {
    "read": true,
    "answered": false,
    "flagged": true,
    "draft": false
  },
  "has_attachments": true
}
```

**Unavailable message metadata:** Preserve the same JSON entry structure in individual-message listings, grouped-conversation representatives, and advanced-search results. Use `null` for absent or uninterpretable subject, sender name, sender email, or date values, retaining the `from` object and its `name` and `email` properties. Do not replace missing values with empty strings, alternative dates, or localized display placeholders. Presentation of missing metadata is the frontend's responsibility.

**Folder listing errors:** Both individual-message and grouped-conversation retrieval use the following error codes without `data`: `folder-not-found` when the requested folder does not exist; `folder-not-selectable` when the folder does not permit selecting messages; and `folder-list-failed` when the listing cannot be retrieved. Use the standard request-bound error response for explicit requests and the same codes in standalone error notifications for automatic refresh under RTSN008–RTSN009. Unavailable sorting or conversation-grouping capabilities are not errors; apply the established fallback rules. Partial counter failures use the warning result for explicit requests and an independent warning for automatic refresh under RTRM007.

**Metadata retrieval and response identity:**

Use `date_sent` for the date declared in the message's `Date` header and `date_received` for the IMAP `INTERNALDATE` value in individual-message listings and grouped-conversation representative metadata. Reuse these names in advanced-search results. `date_received` describes the server's internal message date, which need not equal actual SMTP delivery time for copied or imported messages.

1. Once the page's UIDs are known, retrieve their listing metadata using **one `UID FETCH` for that page**, requesting `UID`, `FLAGS`, `ENVELOPE`, `INTERNALDATE`, `RFC822.SIZE`, and `BODYSTRUCTURE`, as applicable.
2. Use the MIME structure to identify downloadable attachments without downloading attachment contents or message bodies. This listing operation must not itself mark messages as read.
3. Preserve the effective page order when assembling the response; do not assume that the order of individual `FETCH` responses necessarily matches the sorted UID sequence.
4. Include the full folder name and its **current `UIDVALIDITY` once at response level**, plus the message UID in each entry, rather than duplicating the folder identity in every entry. Provide the information needed to navigate pages and distinguish effective sorting/filtering from requested preferences.
5. If `UIDVALIDITY` changes while resolving a page, do not present cached results from the previous UID generation as valid. Follow the existing safe-identity and failure/recovery rules.

The grouped-conversation listing (`thread_view = true`) has separate threading, grouping, representative-message, aggregate-counter, sorting, and pagination requirements. It must not be implemented by simply relabeling this individual-message list.

**Related requirements:** RFRM012–RFRM016, RFRM053–RFRM060, RFRM062, RFRM064; RTGS003–RTGS007; RTCA session/capability-cache rules; RTSN003–RTSN006.

### Grouped conversation listings

#### RTRM007 — Grouped conversation structure and folder-local quick filters

**Grouped-conversation list delivery:** Reuse `get_folder_messages` under RTRM006. Explicit grouped retrieval returns the common response with `result.type: "success"` (or warning for incomplete counters) and `result.data.mode: "thread_list"` plus the established representative metadata, counters and effective view context. Automatic grouped refresh retains `type: "thread_list"` with its existing `data` schema. When grouping is unavailable, use the individual-message mode. Explicit failures use `result.type: "error"`.

When the effective account preference is `thread_view = true`, Postela must use **`UID THREAD REFS`** on the selected IMAP mailbox to obtain the server-provided conversation structure.

- Retrieve the **complete conversation structure of the selected folder**, including messages that do not match the currently active quick filters. Quick-filter application must not determine the initial membership of a conversation.
- Return at most one grouped entry for each conversation represented in that folder. A conversation may also be represented independently in the listing of another folder in which it has physical messages.
- If the IMAP server does **not** advertise `THREAD=REFS`, use the individual-message listing described in `RTRM006`. Preserve the saved `thread_view` preference and inform the client of the unavailable grouped-list capability.
- The conversation structure **may be cached temporarily per authenticated session** within the separate limits already defined in `RTGS025`, without persisting a message/conversation index. The conversation-structure cache lifecycle and invalidation rules are defined below.

**Folder-local quick filtering:**

1. Apply quick filters **only to messages physically present in the currently selected IMAP mailbox**, excluding its subfolders and all other mailboxes, regardless of `thread_multifolder`.
2. Use IMAP `UID SEARCH UNSEEN` for unread messages, `UID SEARCH FLAGGED` for flagged messages, and `UID SEARCH UNSEEN FLAGGED` when both filters are active (**AND** semantics). When no quick filter is active, every conversation in the selected folder is eligible.
3. Intersect the returned matching UIDs with the members of each conversation in the complete `UID THREAD REFS` structure for that folder, reusing the cached structure if available. **Do not rebuild the thread structure by running `THREAD REFS` only on filtered messages.**
4. Include a conversation in the filtered listing if **at least one of its messages belonging to the currently selected folder** matches every active filter. Do not search other folders to determine whether a conversation qualifies.
5. Filtering must not split a conversation, change its complete membership, or reduce its reported conversation counters to the subset of matching messages. Technical rules for counter calculation and representative selection are specified separately.

**Representative message when the IMAP server supports `SORT`:**

1. Determine each conversation's representative **only from its messages in the currently selected folder**. With no quick filters, select its most recent message; with `UNSEEN`, `FLAGGED`, or both, select its most recent message that satisfies all active filters.
2. Obtain the server's message-date ordering through `UID SORT` and cross-reference the resulting ordered UIDs with the complete folder-local `UID THREAD REFS` conversation structure. Where quick filters are active, use the folder-local matching UID set already obtained via `UID SEARCH` when selecting a representative.
3. Select the first eligible UID in the resulting most-recent-first order for each conversation. **Do not infer message recency from the numerically largest UID** and do not fetch metadata for the entire folder solely to choose representatives.
4. This representative-selection ordering is **independent of the user's requested sorting criterion for the conversation listing**. Grouped-list sorting and pagination are separate decisions.

**Representative message when the IMAP server lacks `SORT`:**

1. Obtain the full folder-local conversation structure through `UID THREAD REFS` and apply the approved folder-local quick filters.
2. **Do not sort the complete folder locally** or retrieve metadata for every message to emulate missing IMAP sorting. For the unsorted fallback, retain the conversation order provided by IMAP and determine the requested page of conversation entries first.
3. Only for conversations on that page, use `UID FETCH` to obtain the necessary message dates of their eligible member UIDs. When quick filters are active, restrict candidates for representative selection to members matching every active filter.
4. Choose the most recent eligible message in the selected folder as the representative of each listed conversation. This fallback must not query messages in other folders merely to choose representatives.
5. Keep this date retrieval limited to the page's conversations; do not download full message bodies or attachments. The backend must not claim that the **conversation listing itself** is sorted when the server supplies no usable sorting capability.

**Grouped-conversation sorting and pagination when `SORT` is available:**

1. Obtain or reuse the complete folder-local `UID THREAD REFS` conversation structure, apply approved folder-local quick filters, and determine one eligible representative UID for each matching conversation using the representative-selection rules above.
2. Use IMAP **`UID SORT`** to request message UIDs in the effective sorting criterion and direction chosen by the client, applying the previously agreed available-criterion fallbacks. The IMAP server performs the ordering; Postela must not retrieve every message's metadata to sort locally.
3. Cross-reference the server-ordered UIDs with the **representative UID of each eligible conversation**, retaining each representative only once to form an ordered list of **conversations**, not individual messages.
4. Apply `page_size` and the requested page to that ordered list of conversations **after** folder-local filtering and conversation ordering. `page_size` therefore counts conversations when `thread_view = true`. Apply the shared page-count limit, actual-count reporting, and page-bound handling from `RTGS004` and `RTRM006` to grouped lists.
5. Fetch only the listing metadata needed for the representative messages of the requested conversation page, without fetching full bodies or attachments. Preserve the computed conversation order in the response.
6. **Do not use `CONTEXT=SORT` `PARTIAL` directly to page conversations:** its range refers to message positions, which do not correspond to conversation positions. Even when partial results are supported, the grouping and deduplication of representative UIDs must precede pagination.

**Grouped-conversation entry structure:** Reuse the complete individual-message entry structure defined in RTRM006 for each conversation's representative, adding only the `thread` object containing `count`, `unread`, and `flagged`. Both `thread_list` and `message_list` carry their entries in `data.messages`; do not introduce a separate `data.threads` property. For explicit retrieval, `result.data.mode` distinguishes the listing modes; for automatic state updates, the outer message `type` distinguishes them. All other metadata and `flags` describe the representative message only, whereas `thread` contains aggregate conversation counters according to the effective `thread_multifolder` preference. Do not introduce an additional conversation identifier or a nested duplicate of the representative message. The representative's identity is established by its `uid` and the listing-level `path` and `uidvalidity`.

```json
{
  "uid": 12583,
  "subject": "Reunión de proyecto",
  "from": {
    "name": "Pedro García",
    "email": "pedro@example.com"
  },
  "date_sent": "2026-12-12T10:30:00+01:00",
  "date_received": "2026-12-12T10:30:05+01:00",
  "size": 24580,
  "flags": {
    "read": true,
    "answered": false,
    "flagged": true,
    "draft": false
  },
  "has_attachments": true,
  "thread": {
    "count": 8,
    "unread": 3,
    "flagged": 2
  }
}
```

**Folder-local conversation counters (`thread_multifolder = false`):**

1. Use the complete conversation membership returned by `UID THREAD REFS` for the selected mailbox (or the valid cached structure) to determine the physical UID members of each conversation.
2. For read and flagged state, request `UID SEARCH UNSEEN` and `UID SEARCH FLAGGED` in **that same mailbox**. Reuse compatible search results already retrieved for folder-local quick filters, rather than repeating queries unnecessarily.
3. Compute `thread.count` as the number of member UIDs in the conversation's folder-local structure; compute `thread.unread` and `thread.flagged` by intersecting those member UIDs with the respective `UNSEEN` and `FLAGGED` search results.
4. Calculate and include these counters **only for conversations on the requested conversation page**, even when an IMAP search returns matching UIDs from the whole selected mailbox.
5. These counters cover **all member messages physically in the selected folder**, regardless of which messages matched the active quick filters. Do not include related messages from other folders when `thread_multifolder = false`.
6. Do not use per-message `FETCH` solely to count unread or flagged messages; rely on the IMAP search results and the conversation structure.

**Cross-folder conversation counters (`thread_multifolder = true`):**

1. Determine the conversations included in the requested page using the **selected folder's** complete `UID THREAD REFS` structure, quick filters, representative selection, sorting, and pagination as agreed above. Do not expand the folder-local quick-filter scope or change which conversations appear on that page.
2. **Only for conversations on that page**, discover their related physical messages in other available account folders on demand, using explicit `Message-ID`, `In-Reply-To`, and `References` relationships. Do not treat a matching subject or sender alone as proof of conversation membership.
3. Track each discovered physical message with its source folder, `UIDVALIDITY`, and UID. Distinct physical copies sharing a `Message-ID` must still be counted separately.
4. Obtain the necessary read and flagged state from IMAP without downloading message bodies or attachments. Derive `thread.count` from the number of discovered physical messages, `thread.unread` from messages without `\\Seen`, and `thread.flagged` from those with `\\Flagged`.
5. If querying another folder fails, **preserve the folder-local listing and quick filters**. Apply the existing transient-connection retry policy. Return `null` for any affected aggregate counter that cannot be established reliably, together with identifiable error information; never present a partial value as an exact count. Counters that remain reliable may still be returned.
6. Do not persist a local message or conversation index. Cross-folder discovery is performed only for the page's conversations, not for conversations on other pages.

**Incomplete conversation counters warning:** When cross-folder counter retrieval under `thread_multifolder = true` encounters failures, preserve the available listing with affected unreliable counters set to `null`. For explicit `get_folder_messages`, return `result.type: "warning"`, `result.code: "thread-counters-incomplete"`, and `result.data` containing the listing, `mode: "thread_list"`, and `failed_folders` (full IMAP paths of failed folder queries). For automatic refresh, retain the available `thread_list` state update and its independent warning shown below, once per newly detected failure. Do not duplicate affected conversation identities or counter names; the null counters identify them.

```json
{
  "type": "warning",
  "code": "thread-counters-incomplete",
  "data": {
    "failed_folders": ["INBOX/Archivo", "Sent"]
  }
}
```

**Conversation-structure cache lifecycle:**

1. **Create on demand:** when a session first requests a grouped listing for a folder, obtain its complete `UID THREAD REFS` structure and retain it for potential reuse, subject to the cache capacity defined in `RTGS025` (automatic sizing by default, with an explicit positive integer override through TOML).
2. **Reuse:** preserve the same folder's structure when requesting other pages, applying different folder-local quick filters, or changing the conversation-list sort order. These changes do not, by themselves, modify the underlying conversation membership.
3. **Switch folders:** hold the structure for **at most one selected folder per session**. Discard the previous folder's cached structure when another folder's structure is needed. Keep caches separate for different authenticated sessions.
4. **Invalidate on membership changes:** invalidate the affected folder's cached structure after message arrival, expunge/deletion, or movement that changes its membership, or when `UIDVALIDITY` changes. Flag-only changes (`\\Seen`, `\\Flagged`) do not invalidate conversation relationships; refresh or invalidate the affected unread/flagged counters separately.
5. **Regenerate only on demand:** an invalidation must not immediately execute another `UID THREAD REFS`. Rebuild when the session next requests a grouped listing that needs the structure. Avoid duplicate concurrent reconstructions for the same session and folder.
6. **Handle disconnections:** retain a valid structure across transient client WebSocket disconnections while the backend session remains valid. Invalidate it if IMAP monitoring is interrupted and changes could have been missed.
7. **Release:** discard the cache on explicit logout, session expiration or invalidation, and backend restart, following the established session lifecycle.
8. **Exceeding capacity:** if a folder's complete thread structure exceeds the configured UID limit, process the requested page using that result, then discard the structure without retaining a truncated cache. Exceeding cache capacity must never prevent accessing a large folder or artificially reduce `page_size`.

This cache is temporary and session-scoped: it does not persist a message or conversation index and does not create a per-client persistent IMAP connection.



**Related requirements:** RFRM012, RFRM014–RFRM015, RFRM053–RFRM054, RFRM057; RTGS025; RTRM006.

### Individual-message reading

#### RTRM008 — Identify and fetch one message safely

The `read_message` operation must retrieve **only the message explicitly requested** by the client, independently of the account's `thread_view` preference:

1. Accept the selected message's **folder, `UIDVALIDITY`, and UID** as its complete identity.
2. Open/select the specified mailbox through an on-demand authenticated IMAP connection, following the existing connection and session-management rules.
3. Check the mailbox's current `UIDVALIDITY` against the client's supplied value **before attempting to fetch or modify the message**.
4. On a `UIDVALIDITY` mismatch, return a specific message-identity error and do not attempt to retrieve the UID from the changed mailbox.
5. When identity matches, use `UID FETCH` targeted to **that UID only** to retrieve the requested message.
6. If the specified UID no longer exists in the mailbox, return a specific message-unavailable error.
7. Do **not** discover related messages or perform conversation-thread searches as part of `read_message`. Conversation reading belongs to the separate `read_thread` operation.

**Message reading request:** `read_message` requires `params.folder` (full IMAP folder path), `params.uidvalidity` (the mailbox UIDVALIDITY), and `params.uid` (the message UID). All three parameters are mandatory and identify the physical message unambiguously within the authenticated account. No additional operation parameters are required. Apply relevant retrieval and display preferences according to the existing rules, but do not apply `mark_as_read` in the backend reading operation. The identity property names match the approved advanced-search and composition contracts.

```json
{
  "type": "request",
  "operation": "read_message",
  "params": {
    "folder": "INBOX",
    "uidvalidity": 1742638800,
    "uid": 12583
  }
}
```

**Message reading errors:** A failed `read_message` returns the standard request-bound error response under RTCA027 and RTCA029, using the following codes without `data`:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The requested folder does not exist. |
| `folder-not-selectable` | The requested folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the folder's current UIDVALIDITY. |
| `message-not-found` | The requested UID does not exist in the folder. |
| `message-read-failed` | The requested message could not be retrieved. |

The first four codes are reusable by other operations identifying a physical message by folder, UIDVALIDITY, and UID. Do not fetch a UID after detecting a UIDVALIDITY mismatch.

**Base message reading response:** A successful `read_message` returns the standard `type: "response"` envelope with `operation: "read_message"` and the message's full physical identity (`folder`, `uidvalidity`, `uid`) and shared listing metadata from RTRM006 directly in `result.data`. Include `size` from `RFC822.SIZE`. Preserve the existing flag, attachment-presence, and unavailable-metadata semantics. Additional recipient, body, attachment, and embedded-resource fields are specified separately.

```json
{
  "type": "response",
  "operation": "read_message",
  "result": {
    "type": "success",
    "data": {
      "folder": "INBOX",
      "uidvalidity": 1742638800,
      "uid": 12583,
      "subject": "Reunión de proyecto",
      "from": {
        "name": "Pedro García",
        "email": "pedro@example.com"
      },
      "date_sent": "2026-12-12T10:30:00+01:00",
      "date_received": "2026-12-12T10:30:05+01:00",
      "size": 24580,
      "flags": {
        "read": true,
        "answered": false,
        "flagged": true,
        "draft": false
      },
      "has_attachments": true
    }
  }
}
```

**Recipient and reply-address response fields:** Include `to`, `cc`, `bcc`, and `reply_to` directly in `result.data` of `read_message`. All four properties are required arrays of address objects with `name` and `email`, using `null` for an unavailable display name. Return an empty array when the corresponding header supplies no addresses. Expose only blind-copy addresses present in the stored message, and do not synthesize `reply_to` from `from` when the Reply-To header is absent. This uses the address structure already established for listing metadata and composition under RTCD002.

```json
{
  "to": [
    {
      "name": "Óscar",
      "email": "oscar@example.com"
    }
  ],
  "cc": [],
  "bcc": [],
  "reply_to": [
    {
      "name": null,
      "email": "contacto@example.com"
    }
  ]
}
```

**Initial metadata and MIME-structure retrieval:**

1. After validating the mailbox's `UIDVALIDITY`, use a `UID FETCH` request targeted to the selected message to obtain `ENVELOPE`, `FLAGS`, `INTERNALDATE`, `RFC822.SIZE`, `BODYSTRUCTURE`, and `BODY.PEEK[HEADER.FIELDS (REPLY-TO)]`.
2. Use `ENVELOPE` for the available sender, recipient, subject, and message-date information; `FLAGS` for the current IMAP flags; and `INTERNALDATE` for the date recorded by the IMAP server.
   Use the retrieved `Reply-To` header to establish whether that header is actually present: IMAP ENVELOPE may substitute From when Reply-To is absent. Return `reply_to: []` for an absent header, rather than that substituted address. Include the header-field fetch in the initial metadata request, without retrieving all headers or changing the read state.
   For messages carrying the `\Draft` flag, retrieve the `Postela-Draft-Context` header and expose the `composition` object according to `RTCD015` and `RTCD031`, including the compatibility behavior of `RFCD020`. Omit this object for non-draft messages.
3. Use `BODYSTRUCTURE` to determine the message's MIME hierarchy, available content types, attachment filenames and sizes where provided, and embedded-part `Content-ID` values. Expose metadata only when the underlying message provides it; do not invent missing names or sizes.
4. Do not download the contents of every attachment in order to construct the attachment listing. The exact body-section retrieval and individual-attachment download rules will be specified separately.

**HTML and plain-text MIME body retrieval:**

1. Use the already-fetched `BODYSTRUCTURE` hierarchy to identify available `text/html` and `text/plain` message body parts, respecting MIME nesting and `multipart/alternative` relationships.
2. Retrieve **only the required message-body sections** through targeted `UID FETCH BODY.PEEK[section]` requests. Do not fetch full downloadable attachments merely to render the message body.
3. Decode each retrieved part's `Content-Transfer-Encoding` and convert text into UTF-8 when its source character set is known.
4. Return the available HTML and/or plain-text representation to the client. Respect the effective account preference `RFGS010` (HTML by default) for the preferred display format; if that representation is absent, use the available safe alternative under `RFGS011`.
5. Use `BODY.PEEK` rather than a non-PEEK body fetch so that retrieving message content **does not implicitly set `\\Seen`**. Any automatic read-state change must be initiated separately by the frontend through the existing explicit read-state operation under RTRM010.
6. Sanitization of HTML before returning it to the client is defined below. Authorization/delivery of remote or CID-embedded resources is specified separately; choosing HTML does not grant permission to load unsafe active or remote content.

**Message body response fields:** Include both `html` and `text` directly in `result.data` of `read_message`, using the same property names as `send_message` and `save_draft`. Both properties are required. Return `null` when the corresponding representation does not exist and an empty string when it exists but is empty. Return HTML sanitized under the requirements below. Do not generate either representation artificially from the other. The frontend selects the available representation according to the effective user preference.

```json
{
  "html": "<p>Contenido del mensaje</p>",
  "text": "Contenido del mensaje"
}
```

**Read-state independence and frontend-controlled automatic marking:**

1. Retrieve message content using `BODY.PEEK` and never modify the message's read flag during `read_message`.
2. Return the actual retrieved IMAP flag state. The backend reading operation must not execute a read-state update, schedule one, or apply `mark_as_read`.
3. The frontend interprets the effective `mark_as_read` preference and determines when to request an independent read-state change through the explicit operation defined in RTRM010. Any future timer or its cancellation belongs to the frontend, not the backend. The existing preference remains unchanged; no delay setting is introduced here.
4. The explicit flag operation is responsible for identity checks, confirmed updates, synchronization, and error reporting. Reading success is independent of that operation's outcome.

**HTML sanitization and client-side resource authorization:**

1. Sanitize decoded HTML email **in the backend before returning it to clients**, without modifying the original RFC 5322/MIME message stored on the IMAP server.
2. Remove executable or unsafe elements, including `<script>`, `<iframe>`, and `<object>`, and remove JavaScript event-handler attributes such as `onclick` and `onload`.
3. Reject dangerous URL schemes, including `javascript:`, and prevent HTML attributes, styles, or embedded content from executing scripts or bypassing the email-content security restrictions.
4. Preserve useful visual formatting where safe, including tables, hyperlinks, images, colors, and supported styles. Visual fidelity must not override the safety restrictions.
5. The frontend controls whether externally hosted resources are loaded, following the existing default-blocking and trusted-sender policy. **Sanitization must not itself authorize remote resource loading**, and trusting a sender must not authorize active content.
6. Preserve access to the unmodified original message for the separate `.eml` download capability; sanitization applies only to the display representation.

**Inline CID images in the message response:**

1. Identify `cid:` image references in the sanitized HTML and resolve each referenced `Content-ID` against the message's existing `BODYSTRUCTURE` MIME hierarchy.
2. Retrieve **only the referenced inline image MIME sections** from IMAP, using `UID FETCH BODY.PEEK[section]`, alongside the message content within the same `read_message` operation. Do not proactively download unrelated downloadable attachments or unreferenced inline parts.
3. Decode each required MIME part, validate that its actual content type is an allowed passive image format, and exclude potentially active or unsafe formats such as SVG from direct embedding.
4. Encode each accepted image as Base64 and **replace its corresponding `cid:` reference in the sanitized HTML with a `data:image/...;base64,...` URL**. Return the resulting HTML in the single `read_message` response; the frontend need not create `Blob` URLs or make additional backend requests for these inline images. Under `RTCD030`, retain the original Content-ID in a backend-generated `data-postela-cid` attribute (discard any untrusted incoming attribute of that name) and provide the corresponding `inline_resources` metadata with IMAP source references, without duplicating image bytes.
5. The client-side content-security policy for displaying mail must permit the necessary **image-only `data:` URLs** without permitting active embedded content or automatically authorizing externally hosted resources.
6. Do not persist these extracted images or modify the original message stored on IMAP. The separate `.eml` download continues to preserve the original content.

**Inline resource metadata response fields:** Include the required `inline_resources` array directly in `result.data` of `read_message`, empty when there are no embedded resources returned. Each entry contains `name` (original filename, or `null` when unavailable), `cid` (the Content-ID identifying the resource within the HTML), and `source` using the IMAP reference structure in RTCD006. Reuse these references when replying, forwarding, or editing drafts according to RTCD030. Do not include `mime_type`, `size_encoded`, or duplicate binary content in this metadata; the validated image is already embedded in the returned HTML as a `data:` URL. This array provides composition reuse metadata, not a list of downloadable attachments.

```json
{
  "inline_resources": [
    {
      "name": "logo.png",
      "cid": "logo@example.com",
      "source": {
        "type": "imap",
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uid": 12583,
        "section": "2.2"
      }
    }
  ]
}
```

**Preventive blocking of remote resources:**

1. During backend HTML sanitization, identify externally hosted resources whose references may trigger automatic browser requests, including image sources, CSS background resources, and `srcset` entries.
2. Replace these fetch-triggering references with **inert placeholders**, retaining the original URLs as associated resource metadata. The HTML initially returned to the frontend must not contain active externally hosted references that could be loaded automatically.
3. The frontend initially renders the sanitized message **without activating remote references**, so displaying the message cannot accidentally initiate remote-resource downloads.
4. Only when the sender satisfies the **trusted-sender and DMARC authorization conditions specified below**, or when the user explicitly authorizes resources for that message, may the frontend restore the **specifically allowed remote references** for browser loading.
5. Inline CID images already embedded as validated `data:image/...;base64,...` URLs remain available immediately and are independent of the remote-sender trust decision.
6. Ordinary clickable links such as `<a href="https://...">` may remain available after sanitization because merely displaying them does not trigger automatic loading. Active content and dangerous URL schemes remain prohibited regardless of sender trust.

**Remote resource response fields:** Include the required `remote_resources` object directly in `result.data` of `read_message`. Its boolean `auto_load` expresses the backend's authorization for automatic loading under the trusted-sender and DMARC rules below. Its `items` array contains the identified remote resources, each with an `id` associating the resource with its inert HTML placeholder and a `url` containing the original remote URL. Return an empty `items` array when there are no external resources. When `auto_load` is false, the frontend must activate those resources only after explicit user authorization for that message. The returned HTML retains inert placeholders regardless of authorization, under the preventive-blocking rules above.

```json
{
  "remote_resources": {
    "auto_load": false,
    "items": [
      {"id": "r1", "url": "https://example.com/banner.png"},
      {"id": "r2", "url": "https://example.com/logo.png"}
    ]
  }
}
```

**Trusted-sender authorization for remote resources:**

1. Automatically authorize otherwise permitted remote resources only when the message's `From` email address matches an **exact address** in the authenticated account's trusted-sender list. A matching domain alone is insufficient.
2. In addition to the address match, require a **reliable DMARC `pass` result aligned with the `From` domain** when the receiving mail infrastructure provides trustworthy authentication results. A matching `From` address without such verification must not authorize automatic remote-content loading.
3. Under the centralized mail-server configuration defined by `RTCA009`, **the receiving mail infrastructure configured by the administrator is trusted**. Postela delegates SPF, DKIM, and DMARC verification to that infrastructure and consumes its authenticated results rather than repeating the cryptographic verification itself.
4. The configured receiving infrastructure **must strip or neutralize forged authentication-result headers** before recording its own results. Merely finding an `Authentication-Results` header in stored email does not establish that it originated from the receiving infrastructure; Postela must not treat unverifiable results as reliable. This is an **infrastructure security requirement**, not an additional list of trusted servers to maintain in Postela.
5. **Do not add `trusted_authserv_ids` configuration or a separate administrator-managed authentication-server allowlist.** The existing administrator-managed IMAP/server configuration is the trust boundary; no Postela-specific DKIM re-verification of full message bodies is required.
6. If the address is unlisted, authentication fails, or the DMARC result cannot be reliably attributed to the configured receiving infrastructure, **keep remote resources blocked automatically**. A listed address does not prove that the individual sender authored the message; DMARC authenticates aligned domains.
7. When automatic authorization cannot be established, allow the user to explicitly authorize remote content **for the currently displayed message only**, without adding or changing any trusted-sender entry.
8. Whether loading is automatic or manually authorized, only restore remote URLs otherwise permitted by the approved sanitization and resource-blocking rules. Never allow scripts, active content, or unsafe URL schemes.

**Header reading request:** Reuse the `read_message` identity parameters exactly: `params.folder`, `params.uidvalidity`, and `params.uid` are all mandatory. Retrieve only the original headers using `BODY.PEEK[HEADER]`, without retrieving the message body or modifying flags.

```json
{
  "type": "request",
  "operation": "read_headers",
  "params": {
    "folder": "INBOX",
    "uidvalidity": 1742638800,
    "uid": 12583
  }
}
```

**Complete original headers (`read_headers`):**

1. Provide a distinct `read_headers` operation accepting the message's **folder, `UIDVALIDITY`, and UID**.
2. Select the specified folder and validate its current `UIDVALIDITY` before reading; apply the same safe message-identity and missing-UID error handling as `read_message`.
3. Retrieve only the original header section using a UID-targeted `UID FETCH BODY.PEEK[HEADER]` operation.
4. Return the **complete original header text as received**, preserving header order, folding, and content without filtering, reconstructing, sanitizing, or rewriting it. Include any present `Received`, `Authentication-Results`, `DKIM-Signature`, and other headers.
5. Do not download the message body or attachments. `read_headers` must never alter `\\Seen`, regardless of the account's `mark_as_read` preference.
6. The client may display or copy the returned headers **as text**, never interpreting them as active HTML.

**Header reading response:** A successful `read_headers` returns the standard `type: "response"` envelope with `operation: "read_headers"` and a single `result.data.headers` string containing the complete original header text. Preserve original order, content, line endings, and folding; do not parse the headers into a JSON object or reconstruct them. The frontend displays the string as plain text. Do not repeat the message identity in the result.

```json
{
  "type": "response",
  "operation": "read_headers",
  "result": {
    "type": "success",
    "data": {
      "headers": "From: Pedro <pedro@example.com>\r\nSubject: Reunión\r\n..."
    }
  }
}
```

**Header reading errors:** A failed `read_headers` returns the standard request-bound error response without `data`, reusing the message-identity error codes `folder-not-found`, `folder-not-selectable`, `uidvalidity-mismatch`, and `message-not-found` defined above. Use `headers-read-failed` when the original headers cannot be retrieved. Do not fetch headers after detecting a UIDVALIDITY mismatch.

**Download transport:** Use authenticated HTTPS rather than WebSocket for both original-message (`.eml`) downloads and individual attachment downloads. Reuse the existing session credential transport under RTCA014 (session cookie for browser clients or `Authorization: Bearer` for native and other non-browser clients). Do not introduce download-specific tokens. Transfer the original message or decoded attachment bytes directly as binary HTTP response content, without Base64 encoding, supporting incremental transfer where possible and avoiding interference with WebSocket operations and notifications. Preserve the existing message-identity validation, authorization, read-state independence and non-persistence requirements. This decision does not change the transport of other operations.

**Successful HTTPS download responses:** Both download endpoints return HTTP `200 OK` with the binary content directly in the response body, without a JSON envelope. Set `Content-Type` to `message/rfc822` for the original message or the verified MIME type for an attachment. Set `Content-Disposition: attachment` with `filename` and `filename*` according to RFC 6266, supporting Unicode filenames. Suggest `message.eml` for original-message downloads (the client may choose another name) and the sanitized original filename for attachments. Both endpoints must send `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`. Include `Content-Length` only when the exact transferred byte count is known without buffering the complete content in memory. Preserve incremental transfer where possible.

**HTTPS download errors:** Before starting binary transfer, both download endpoints use the HTTP error envelope under RTCA029 (`{"error":{"code":"..."}}`), without `details`, according to the following mapping:

| HTTP status | Error code |
| --- | --- |
| 400 Bad Request | `invalid-download-request` |
| 401 Unauthorized | `invalid-session` |
| 404 Not Found | `folder-not-found` |
| 404 Not Found | `message-not-found` |
| 404 Not Found | `attachment-not-found` |
| 409 Conflict | `folder-not-selectable` |
| 409 Conflict | `uidvalidity-mismatch` |
| 500 Internal Server Error | `message-download-failed` |
| 500 Internal Server Error | `attachment-download-failed` |

Use the attachment-specific codes only for the attachment endpoint and the message-download failure code for the original-message endpoint. If a failure occurs after binary transfer has started, interrupt the transfer; do not append JSON to binary content or attempt to replace the already committed HTTP response.

**Original-message download request:** Use the authenticated HTTPS endpoint `GET /download/message` with the three required query parameters `folder` (full IMAP path), `uidvalidity`, and `uid`, using the established message identity contract. Example: `GET /download/message?folder=INBOX&uidvalidity=1742638800&uid=12583`. Use the session authentication defined under RTCA014 and the download transport above, rather than passing session credentials as query parameters. This retrieval does not modify message flags.

**Download the unmodified original message (`.eml`):**

1. Provide a separate original-message download operation that accepts the message's **folder, `UIDVALIDITY`, and UID**, and validates the selected mailbox's current `UIDVALIDITY` before accessing the UID, using the approved missing-message error behavior.
2. Retrieve only that message's **complete original RFC 5322/MIME representation**, including every header, MIME boundary, body part, and attachment, using a UID-targeted `UID FETCH BODY.PEEK[]`.
3. Deliver the original bytes to the requesting client **without modifying** headers, MIME encoding, boundaries, or contents. Prefer incremental/streamed transfer when supported by the selected client transport, so large messages need not be retained fully in application memory; the transport-level transfer mechanism will be specified separately if needed.
4. `BODY.PEEK[]` must not implicitly mark the message as read, and this download must **not** apply the `mark_as_read` preference or otherwise change `\\Seen`.
5. Allow the client to choose a safe download filename with the `.eml` extension. Do not store a persistent copy in SQLite or persistent temporary files.
6. Keep this operation independent of `read_message`, so simply opening a message does not require fetching the entire raw message and all of its attachments.

**Attachment metadata response fields:** Include the required `attachments` array directly in `result.data` of `read_message`, empty when there are no downloadable attachments. Each entry contains `name` (original filename), `mime_type` (declared MIME type, not yet verified against decoded binary content), `size_encoded` (the size in bytes of the transfer-encoded content reported by IMAP BODYSTRUCTURE, not the decoded file size), and `source` using the IMAP reference structure in RTCD006. Return `null` for unavailable name, declared MIME type, or encoded size; the source identifies the actual downloadable part and must remain usable. Reuse this source reference for downloading, forwarding, or including the attachment in a draft. Do not fetch attachment contents merely to obtain metadata. Actual content-type verification remains part of the applicable binary retrieval and composition operations.

```json
{
  "attachments": [
    {
      "name": "documento.pdf",
      "mime_type": "application/pdf",
      "size_encoded": 154820,
      "source": {
        "type": "imap",
        "folder": "INBOX",
        "uidvalidity": 1742638800,
        "uid": 12583,
        "section": "2.1"
      }
    }
  ]
}
```

**Attachment download request:** Use the authenticated HTTPS endpoint `GET /download/attachment` with the four required query parameters `folder` (full IMAP path), `uidvalidity`, `uid`, and `section` (the MIME section identifier). Example: `GET /download/attachment?folder=INBOX&uidvalidity=1742638800&uid=12583&section=2.1`. Reuse the same session authentication and message identity validation as the original-message download endpoint. Before retrieving the attachment content, validate against the current MIME structure that the specified section identifies a downloadable attachment of the requested message.

**Download one selected attachment on demand:**

1. During `read_message`, use the retrieved `BODYSTRUCTURE` to identify downloadable attachment parts and provide the client with their MIME section identifiers and available attachment metadata.
2. The client requests a specific attachment by supplying its **folder, `UIDVALIDITY`, UID, and MIME section identifier**.
3. Select the mailbox, validate its current `UIDVALIDITY` against the supplied identity, confirm that the message still exists, and **verify against its current MIME structure** that the requested section identifies a downloadable attachment of that message. Reject missing, invalid, or non-attachment sections.
4. Retrieve **only that MIME part** using a UID-targeted `UID FETCH BODY.PEEK[section]`. Do not fetch other attachments or the entire original message.
5. Decode the part's `Content-Transfer-Encoding`, including Base64 or quoted-printable when applicable, to recover the attachment's original file bytes.
6. Return the attachment bytes with its validated MIME type and its original filename where safely usable; sanitize filenames to prevent unsafe paths or names. The frontend handles download presentation and optional preview.
7. This operation must not modify `\Seen` or apply `mark_as_read`. Do not store attachments persistently in SQLite or on disk; prefer incremental transfer for large files when the chosen transport supports it.

This completes the approved initial technical decisions for `RTRM008`; implementation details not yet specified (such as an exact transport framing for large binary transfers) remain subject to later validation.

**Related requirements:** RFRM017–RFRM018, RFRM022–RFRM027, RFRM062; RFGS010–RFGS012; RTCA session and connection rules.

### Conversation reading

#### RTRM009 — Open a conversation from a selected message

The distinct `read_thread` operation must open a complete discoverable conversation from an **explicitly selected message**, rather than changing the behavior of `read_message`:

1. Require the selected message's **folder, `UIDVALIDITY`, and UID** as the entry-point identity. Open the specified mailbox and validate its current `UIDVALIDITY` and the existence of that UID before determining conversation membership.
2. Require the connected IMAP server to advertise **`THREAD=REFS`** for `read_thread` in the initial release. If that capability is unavailable, inform the client that conversation reading is unsupported and make the separate `read_message` operation available; do not overwrite or change the saved `thread_view` preference.
3. Use the identified message only as the **starting point** for discovering its conversation. It is not a permanent conversation root, and discovery must not depend on the continued presence or original folder of any arbitrarily chosen root message.
4. Search for related messages across **all accessible folders of the authenticated account**, including `Sent`, `Archive`, and other available mailboxes, not just the selected folder.
5. The scope of `read_thread` is **independent of `thread_multifolder`**. That preference controls grouped-list counters and group-wide actions, not the scope of conversation reading.
6. The discoverable set of related physical messages must not depend on which existing member of that conversation was selected as the entry point. The detailed IMAP cross-folder discovery strategy is subject to a separate approved decision.

**Conversation reading request:** Reuse the `read_message` request identity parameters exactly: `params.folder` (full IMAP path), `params.uidvalidity`, and `params.uid` are all mandatory. No additional operation parameters are needed. The selected message is the entry point, not a permanent conversation root. Discover related messages across all accessible account folders independently of `thread_multifolder`, without modifying any flags.

```json
{
  "type": "request",
  "operation": "read_thread",
  "params": {
    "folder": "INBOX",
    "uidvalidity": 1742638800,
    "uid": 12583
  }
}
```

**On-demand discovery of related messages across folders:**

1. Starting from the validated entry-point message, use UID-targeted `FETCH` to obtain its `Message-ID`, `In-Reply-To`, `References`, and `Date` headers together with `INTERNALDATE`, without retrieving its body or attachments.
2. Search **all accessible folders of the authenticated account** using IMAP `UID SEARCH HEADER` criteria for the known message identifiers in the relevant threading headers (`Message-ID`, `In-Reply-To`, and `References`). Do not treat a shared subject or sender as evidence of a conversation relationship.
3. Treat search results as **candidates**, not confirmed members: retrieve their threading headers and `Date` header together with `INTERNALDATE`, and verify their explicit identifier relationships, since `SEARCH HEADER` may match substrings rather than whole message identifiers. **Batch candidate UID FETCH requests by selected folder and sets of UIDs** rather than issuing one request per message.
4. Expand the set of known identifiers and repeat searches as needed until no new related physical messages can be discovered. Relationships preserved in `References` can connect surviving messages through identifiers of intermediate messages that were moved or deleted.
5. Retain each discovered physical message separately, identified by **folder, `UIDVALIDITY`, and UID**, even when multiple physical copies share the same `Message-ID`. Do not deduplicate physical copies by message identifier.
6. Discover membership using only the necessary message headers; **do not download bodies or attachments** in this phase. Do not persist a local account-wide message or conversation index.
7. Return the related messages actually discovered; do not claim that the absence of additional results proves that no other related messages exist.

**Chronological ordering without an extra date-fetch phase:**

1. During the same `UID FETCH` operations used to discover and validate conversation candidates, request `Date` via `BODY.PEEK[HEADER.FIELDS (MESSAGE-ID IN-REPLY-TO REFERENCES DATE)]` and request `INTERNALDATE` as an additional FETCH item. Each request can target a UID set in its selected mailbox; a single FETCH cannot span multiple selected mailboxes.
2. Retain the retrieved date information alongside each discovered physical message. Do not perform a separate second round of IMAP requests solely to retrieve message dates.
3. After discovery has finished, order **only the discovered related messages**, across all their folders, by the parsed `Date` header in ascending chronological order (oldest first), accounting for time-zone offsets. If `Date` is missing or cannot be parsed, fall back to `INTERNALDATE`.
4. Preserve **all distinct physical copies** of messages in the returned result, even when they have the same `Message-ID`. Each entry retains its source folder, `UIDVALIDITY`, and UID. Do not deduplicate by `Message-ID`.

**Retrieve conversation message contents without duplicating `read_message`:**

1. After identifying and chronologically ordering the related physical messages, reuse the already-approved `RTRM008` rules for each message's metadata, MIME structure, available HTML/plain-text bodies, HTML sanitization, and referenced CID images. `read_thread` must not introduce an independent message-decoding or HTML-security implementation.
2. Group retrievals **by source IMAP folder**, batching `UID FETCH` commands for sets of related UIDs when compatible with the required attributes and MIME sections. Do not issue one server request per message when several messages in the same selected folder can be retrieved together.
3. Retrieve only the message-body MIME sections required for viewing. Do not fetch the full raw message through `BODY.PEEK[]` or proactively download other downloadable attachment contents. Return attachment metadata so individual attachments can be requested separately using `RTRM008`.
4. Include each physical message's own folder, `UIDVALIDITY`, UID, current IMAP flags, and MIME metadata in the returned result, preserving distinct copies even when `Message-ID` values match.
5. Return the discovered messages **in the approved chronological order, oldest first**, independently of their source folders or the selected entry-point message.
6. Sanitize the HTML and apply embedded-CID and externally hosted resource restrictions **separately for each message**. A conversation can contain multiple senders; an authorization applicable to one sender must not implicitly authorize remote content in another sender's message.
7. Body retrieval must not implicitly alter `\Seen`: use the `BODY.PEEK` behavior agreed in `RTRM008`. Any automatic read-state update is requested separately by the frontend and must affect only the explicitly selected entry-point message.

**Conversation reading errors:** A failed `read_thread` returns the standard request-bound error response under RTCA027 and RTCA029, without `data`, using the following codes:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The selected message's folder does not exist. |
| `folder-not-selectable` | The selected message's folder does not permit selecting messages. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY differs from the selected folder's current UIDVALIDITY. |
| `message-not-found` | The selected message no longer exists in its folder. |
| `thread-not-supported` | The IMAP server does not support THREAD=REFS. |
| `thread-read-failed` | The conversation could not be retrieved. |

These codes apply to failures preventing completion of the operation. Partial failures while retrieving related messages are governed by a separate contract.

**Conversation reading response:** A successful `read_thread` uses the standard `type: "response"` envelope with `operation: "read_thread"` and `result.data.messages`, an array whose entries each use the complete `read_message` result.data structure defined in RTRM008, including the full physical message identity, recipients, flags, body content, attachments, and inline and remote resources. Return messages oldest first according to the agreed chronological ordering, preserving every distinct physical copy. Remote-resource authorization remains independent for each message. Do not introduce a separate conversation identifier or aggregate conversation counters in the result.

The response has the following envelope (the empty array illustrates the field structure only):

```json
{
  "type": "response",
  "operation": "read_thread",
  "result": {
    "type": "success",
    "data": {
      "messages": []
    }
  }
}
```

**Partial conversation retrieval:** If failures occur while discovering or retrieving related messages, return `result.type: "warning"`, `result.code: "thread-read-incomplete"` and `result.data.messages` containing all successfully retrieved messages in chronological order. Do not include missing-message identifiers because they may be unknown. If the originally selected message cannot be retrieved, return `result.type: "error"` with the applicable code instead. Do not represent a conversation affected by retrieval failures as complete.

**Read-state independence when opening a conversation:**

1. Retrieve all discovered conversation message bodies using `BODY.PEEK` without modifying any message flags. Return their actual IMAP flag states.
2. The backend `read_thread` operation must not apply `mark_as_read`, modify read state, or schedule a flag update.
3. The frontend applies the effective preference and, when appropriate, requests the independent read-state operation under RTRM010 for **only the explicitly selected entry-point message**, identified by folder, UIDVALIDITY, and UID. Do not mark other related messages as read solely because their contents were retrieved.
4. The independent flag operation handles confirmed changes, synchronization and errors. The conversation-reading result does not depend on that operation's outcome.

This completes the initially approved technical behavior for `RTRM009`; any additional implementation decisions remain subject to separate validation.

**Related requirements:** RFRM017–RFRM021, RFRM053–RFRM055, RFRM062; RTRM008.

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

### Message search

#### RTRM014 — On-demand IMAP message search

**Mailbox scope supplied as an explicit array of IMAP folders:**

1. Reuse the server-derived IMAP mailbox inventory from `RTRM001` to validate the names and selectable status of folders specified by the client, including unsubscribed and non-selectable folders.
2. **Single required scope representation:** every new advanced search must include a **nonempty array of concrete IMAP mailbox names**. The client produces this array for **one folder, multiple folders, or all folders**; the backend must not support a separate entire-account scope flag, a default scope, or an implicit fallback. If the array is absent or empty, return an identifiable **search-scope-required** error **before executing IMAP searches**, without caching a result.
3. **Exact target folders:** validate **every supplied mailbox name** against the current server-derived IMAP inventory before executing the search. If any requested mailbox is absent, return the approved **folder-not-found** error, without executing or caching the search. **Deduplicate repeated mailbox names**, and search only the resulting set of explicitly provided physical folders. Do **not** implicitly expand descendants or discover additional search targets. When a frontend selection includes descendants, the frontend must enumerate their mailbox names in this array.
4. **All-folder selection is client-side:** when the user selects all folders, the client sends the same mailbox-name array containing all relevant available folders, including `Trash`, `Junk`, and unsubscribed folders. The backend treats this identically to any other multi-folder array, without special flags or implicit exclusions.
   **Fixed scope for the active search:** retain this explicit, deduplicated mailbox-name array as part of the session's active search definition. **Never recalculate it from the current mailbox inventory** during cache reuse or regeneration. Newly created mailboxes outside the original array are not searched or added automatically, even if the frontend originally selected all folders. Including them requires a new explicit search request with the updated array.
5. For every **selectable mailbox** in the supplied array, perform a server-side **`UID SEARCH`** using an on-demand IMAP connection. Do not download message bodies or attachments merely to evaluate the search. Do not attempt `UID SEARCH` on non-selectable (`\Noselect`) folders; they do not cause their descendants to be searched unless those descendants are separately listed in the array.
6. Preserve the containing **mailbox, its current `UIDVALIDITY`, and each matching UID** as the identity of every result, including results spanning several mailboxes.
7. Distinguish successful searches with no matches from failed mailbox queries. Report which mailboxes failed and do not present partial multi-mailbox results as exhaustive; retain valid results from successfully queried mailboxes when possible.

**Text and message-flag search criteria:**

1. Support sender searches with IMAP `FROM`; recipient searches with `TO`, `CC`, and `BCC`. An all-recipients criterion matches any of these recipient fields.
2. Support subject searches with `SUBJECT`, message-body searches with `BODY`, and searches across message headers and body with `TEXT`. Keep body-only and headers-plus-body searches distinct.
3. Support message-state searches using IMAP `SEEN`/`UNSEEN` (read/unread), `FLAGGED`/`UNFLAGGED` (flagged/unflagged), and `ANSWERED`/`UNANSWERED` (answered/unanswered). Do **not** introduce standalone `DRAFT`/`UNDRAFT` search filters; drafts can be accessed through their mailbox.
4. Evaluate these criteria on the IMAP server through `UID SEARCH`, without downloading messages to examine their content, persisting a local message index, or duplicating IMAP flag state.
5. Preserve the containing mailbox, `UIDVALIDITY`, and matching UID for each result, as already required by the approved search-scope behavior.

**JSON representation of text search criteria:**

1. Represent text predicates as `{ "field": "<name>", "value": "<nonempty string>" }`, where `<name>` is `from`, `to`, `cc`, `bcc`, `recipients`, `subject`, `body`, or `text`. Do not require a separate comparison operator.
2. Map `from` to IMAP `FROM`, `to` to `TO`, `cc` to `CC`, `bcc` to `BCC`, `subject` to `SUBJECT`, `body` to `BODY`, and `text` to `TEXT`. Translate `recipients` to a grouped logical OR across `TO`, `CC`, and `BCC` so its internal grouping remains intact when nested under other operators.
3. Reject empty or non-string values and unsupported fields. Use the IMAP server's standard substring-matching semantics; do not claim to support SQL `LIKE` wildcards or regular expressions.
4. Encode and quote input safely as data in IMAP queries, including the appropriate character-set handling, and never splice client values as raw IMAP syntax. Allow these conditions within the approved `AND`/`OR`/`NOT` criteria tree.

**Received-date search criteria:**

1. Date filtering uses **only `date_received`** (the IMAP message `INTERNALDATE`), with optional calendar-date **start** and **end** fields. Do not expose a `date_sent` date filter or a date-type selector.
2. Translate an inclusive start date to IMAP `SINCE <date>`; translate an inclusive end date to `BEFORE <next-calendar-date>` because `BEFORE` is exclusive. Calculate the following **calendar day**, rather than adding a fixed duration in hours.
3. When start and end are the **same calendar date**, apply both `SINCE` for that date and `BEFORE` for the following date. Do not use `ON` or introduce a separate exact-date parameter.
4. Encode a date condition in the JSON criteria tree as `{ "field": "date_received", "start": "YYYY-MM-DD", "end": "YYYY-MM-DD" }`, with `start` or `end` individually optional but at least one required. Validate strict calendar dates without time or timezone, and reject absent/empty bounds, invalid dates, and intervals where `start` is later than `end`. An omitted date filter contributes no date search key; an explicit date-condition object with neither bound is invalid.
5. Run the date criteria server-side via `UID SEARCH` for each in-scope mailbox, according to IMAP's internal-date calendar-day comparison, without downloading messages to inspect timestamps.

**Nested boolean composition of search criteria:**

1. Accept search criteria and their **logical grouping** from the client application, supporting nested combinations of **AND**, **OR**, and **NOT**. Do not restrict searches to a single global AND/OR operator.
2. Translate each requested condition and group into the equivalent server-side IMAP `UID SEARCH` search-key expression: juxtaposed keys for AND, IMAP's binary `OR` for alternatives (nested where necessary), and `NOT` for negation, preserving group precedence.
3. Preserve grouped semantics when a condition is itself composite, such as an all-recipients match over `TO`, `CC`, and `BCC`. Validate the requested criteria and structure and construct IMAP commands safely rather than passing arbitrary client-provided IMAP syntax through to the server.
4. Use the approved **JSON search request format** specified below; the frontend search interface is independently designed by each client.

**JSON logical-group structure and validation:**

1. Encode every logical group as `{ "operator": "AND" | "OR" | "NOT", "conditions": [...] }`, allowing individual condition objects or other nested logical groups as children.
2. Require **one or more** children for `AND` and `OR`; a single child is permitted. Require **exactly one** child for `NOT`, which may itself be a nested group. Reject empty groups, unknown operators, malformed `conditions`, and incompatible structures before querying IMAP.
3. Support nested groups, including a `NOT` around a nested group; preserve the exact logical precedence when building safe IMAP search-key expressions.
4. Do not impose an arbitrary nesting-depth limit as a functional restriction; apply reasonable technical safety limits to prevent excessive resource usage.
5. Example: `{ "operator": "AND", "conditions": [{ "operator": "OR", "conditions": [{ "field": "from", "value": "pepe" }, { "field": "from", "value": "juan" }] }, { "operator": "NOT", "conditions": [{ "field": "flagged", "value": true }] }] }`.

**Initial advanced-search request envelope:** Use `operation: "search"` in the standard WebSocket request envelope under RTCA027. Supply required `params.folders` and `params.criteria`, and optional `params.sort` (`by`, `direction`), as defined below. Do not include `page`, `page_size`, or `search_id`. The request replaces the session's active search and returns its first results page under the established search lifecycle and pagination rules.

```json
{
  "type": "request",
  "operation": "search",
  "params": {
    "folders": ["INBOX", "Archive"],
    "criteria": {
      "operator": "AND",
      "conditions": [
        {
          "field": "subject",
          "value": "factura"
        },
        {
          "field": "read",
          "value": false
        }
      ]
    },
    "sort": {
      "by": "date",
      "direction": "desc"
    }
  }
}
```

**Client-to-backend JSON request for an advanced search:**

1. Accept a JSON object with `folders` (required array of concrete IMAP mailbox names), `criteria` (required tree of supported simple conditions and nested logical groups), and optional `sort` (`by` criterion and `direction`). No separate all-folders flag or implicit mailbox scope is permitted.
2. Represent a logical group by an `operator` (`AND`, `OR`, or `NOT`) and nested `conditions` where appropriate, and a simple text condition by its supported `field` and `value`. Groups can be nested. Do not impose an arbitrary depth limit; enforce reasonable technical safety limits.
3. For example, an expression matching messages with subject containing either "almuerzo" or "comida" and sender containing "pepe" can be represented as:

   ```json
   {
     "folders": ["INBOX", "INBOX.Personal"],
     "criteria": {
       "operator": "AND",
       "conditions": [
         {
           "operator": "OR",
           "conditions": [
             {"field": "subject", "value": "almuerzo"},
             {"field": "subject", "value": "comida"}
           ]
         },
         {"field": "from", "value": "pepe"}
       ]
     },
     "sort": {"by": "date", "direction": "desc"}
   }
   ```

4. Validate folder names, supported criteria, fields, operators, values, and tree structure before generating safe backend-controlled IMAP search commands. Reject arbitrary IMAP syntax supplied by the client. Preserve the previously agreed `invalid-search-criteria` and `search-scope-required` handling.
5. Continue applying established search defaults when `sort` is omitted. A search-specific sort override does not modify saved account preferences. Later pagination requests reuse the active session search definition and cached ordered identities rather than resubmitting the full JSON criteria.
6. The approved three-part request structure is complemented by the criterion-specific encodings and page and error response contracts defined in this requirement.

**Boolean field encoding in JSON search criteria:**

1. Represent each boolean condition as `{ "field": "<name>", "value": true|false }`, where `<name>` is one of `read`, `flagged`, `answered`, or `has_attachments`. Require actual JSON booleans; do not interpret strings or numbers as boolean flags.
2. Translate `read: true/false` to IMAP `SEEN`/`UNSEEN`, `flagged: true/false` to `FLAGGED`/`UNFLAGGED`, and `answered: true/false` to `ANSWERED`/`UNANSWERED`. Evaluate `has_attachments: true/false` using the already approved MIME `BODYSTRUCTURE` inspection, not an unsupported IMAP flag.
3. Allow all these simple conditions anywhere in the approved nested `AND`/`OR`/`NOT` criteria tree. A separate comparison operator is unnecessary for boolean conditions; retain the previously approved search validation, resource limits, and safe IMAP-expression construction.

**JSON representation of size criteria:**

1. Use simple condition objects with `field = "size"`, `operator = "gt"` or `"lt"`, and an integer `value` measured in bytes. These comparisons are strict: `gt` maps to IMAP `LARGER` and `lt` maps to IMAP `SMALLER`.
2. Require non-negative integer values; reject incompatible JSON types, unsupported operators, and invalid thresholds before querying IMAP. Unit display and conversion remain client responsibilities.
3. To express an interval, combine two size conditions in an `AND` group; for example `{ "operator": "AND", "conditions": [{ "field": "size", "operator": "gt", "value": 1048576 }, { "field": "size", "operator": "lt", "value": 10485760 }] }` matches messages strictly between 1 MiB and 10 MiB. Reuse the existing general nested logical-group structure; do not add a separate size-range operator.

**Message-size search criteria:**

1. Support strictly **larger than** and strictly **smaller than** byte thresholds using the standard IMAP `LARGER <n>` and `SMALLER <n>` search keys, respectively.
2. Interpret `<n>` as the **entire message size in bytes** (`RFC822.SIZE`), not the size of its attachments or rendered body.
3. Accept only non-negative integer byte values, validating input before generating IMAP commands. The client is responsible for any user-friendly display or unit conversion.
4. Allow size conditions to participate in the already approved nested `AND`/`OR`/`NOT` search expressions, and evaluate them server-side via `UID SEARCH` without downloading messages to calculate size.

**Attachment-presence search criterion:**

1. Support a **boolean attachment-presence condition** (`true` for messages containing downloadable attachments, `false` for messages without them) according to `RFRM048`. Reuse the MIME-part metadata interpretation and attachment-identification rules from `RTRM008`, rather than using an unrelated definition for searches.
2. Because standard IMAP `SEARCH` has no portable predicate with this attachment definition, evaluate this criterion in Postela using **`UID FETCH BODYSTRUCTURE`** for the messages requiring examination. Group requests by mailbox and UID sets and batch them when appropriate. **Do not download message bodies or attachment content** for this search.
3. Run all other server-supported predicates through `UID SEARCH` as already approved. Compose their results with attachment-presence checks according to the **full nested AND/OR/NOT expression**; never prefilter on one OR branch in a way that excludes messages which could match the attachment branch. This can require inspecting the MIME structure of many messages, including messages without matches on other branches.
4. Respect the `RFRM048` distinction between **downloadable files** (including previewable files) and **inline CID images used only to render message content**; the presence of an additional MIME part by itself does not establish an attachment.
5. Preserve each matching message's folder, `UIDVALIDITY`, and UID, and retain the existing per-mailbox failure/partial-result reporting. Do not introduce persistent message indexes.

**Attachment classification from MIME metadata (without retrieving HTML):**

1. Treat MIME parts explicitly declaring `Content-Disposition: attachment` as **downloadable attachments**, including files whose type would also allow a preview.
2. **Exclude images with a `Content-ID` that are declared `inline` within `multipart/related`**, treating them as content-rendering resources for the purposes of attachment-presence search. Do not require inspecting the message HTML to confirm a `cid:` reference.
3. Classify all other potentially downloadable parts using the existing `RTRM008` MIME metadata and attachment-identification rules; neither the mere presence of a separate MIME part nor an arbitrary `Content-ID` alone establishes a downloadable attachment.
4. Use this **metadata-based approximation consistently for search results**. `BODYSTRUCTURE` does not prove whether an inline CID image is actually referenced in HTML; do not claim to have verified that fact or download HTML to check it.

**Global ordering rules for search results:**

1. Support temporary **ascending and descending** sorting of advanced-search matches by `date` (message date), `folder`, `sender_name` (sender display name), `sender_email` (sender email address), or `subject`, as required by `RFRM061`.
2. If a request does not override sorting, use administrator-overridable Postela TOML defaults, initially `[search].sort_by = "date"` and `[search].sort_direction = "desc"`. Keep these defaults separate from the account's ordinary folder-listing sort preference. A search-specific override must **not persist** changes to account preferences.
3. Sort the **single combined result set across all searched mailboxes**, then apply **global pagination**. Never sort and paginate each mailbox independently before combining the results.
4. Report the effective sorting criterion and direction to the client only when the applied ordering differs from the requested ordering or, when omitted, the configured default ordering, using the conditional `result.data.sort` field defined below. If `sender_name` metadata is unavailable, prefer `sender_email` with the requested direction; otherwise follow the metadata-availability fallbacks of `RFRM061` (available descending date, then another available criterion). The absence of an IMAP server-side sorting extension does **not** prevent sorting search results.
5. Execute the search via IMAP in every in-scope mailbox, then **fetch in batches only the metadata required to sort the complete matching result set** (`ENVELOPE`, `INTERNALDATE`, or other required header metadata according to the sort field). Do not download message bodies or attachments, and do not introduce a persistent search index.
6. Combine all matches across mailboxes, **sort them in Postela memory**, and use a stable, deterministic tie-break based on physical message identity (mailbox, `UIDVALIDITY`, UID). Apply **global pagination only after ordering** the combined matches; never paginate per mailbox before merging or sort only the requested page.
7. Fetch any additional listing metadata **only for the resulting page**; reuse sorting metadata already available rather than repeating the same fetch unnecessarily. This strategy can require retrieving metadata for many matching messages before the first page is returned.
8. Continue to report per-mailbox failures and partial results accurately. Maintain the already approved global sort defaults and temporary request overrides.

**Administrator-controlled limit on search matches and MIME-inspection candidates:**

1. Enforce the single positive-integer administrator TOML setting `[search].max_results` defined in `RTGS028`, initially **500**. Users and clients cannot override it; it is independent of folder-list `page_size` and search pagination.
2. Apply this **same limit** to **both** the final number of matching physical messages across all in-scope folders and the number of candidates requiring `UID FETCH BODYSTRUCTURE` inspection for attachment-presence conditions. Do not introduce separate or independently configurable limits.
3. Perform server-side `UID SEARCH` and collect the required UID candidates and counts before mass-fetching sort metadata. When attachment-presence conditions are involved, use only logically safe server-side prefilters that do not exclude possible matches to other branches of the nested Boolean expression; count all candidates that require MIME inspection.
4. If **either** the final match count or the number of messages requiring MIME inspection **would exceed** `max_results`, reject the search with a distinct `search-limit-exceeded` response instructing the client to request narrower criteria. It is acceptable to stop processing once an over-limit count has been established; do not claim to know a complete match count if the search was terminated early.
5. **Never** silently truncate or paginate a subset as if it were the complete matching result. Only after both applicable limits are satisfied may Postela sort all definitive matches in memory and apply global pagination, as approved above.

**Session-scoped ordered search-result cache for pagination:**

1. After an initial search satisfying the shared `search.max_results` limit, even when **some mailbox searches have failed**, order the available matches and retain the **ordered list of physical message identities** (mailbox, `UIDVALIDITY`, UID) in memory for subsequent pages. Preserve whether the result is complete or partial.
2. Maintain **at most one advanced-search result cache per authenticated session**, independent of other sessions and the existing folder-list and conversation caches. The cached identities must represent the same search scope, criteria (including nested boolean groups), effective sorting and direction, and underlying mailbox UID generations; do not reuse them for a different search.
3. **Subsequent page requests** reuse this ordered identity list, applying pagination globally to that list and fetching only the additional metadata required for the requested page. They must not rerun the full IMAP search or global ordering while the cached result remains valid.
4. **A new advanced search replaces** the existing search-result cache for that session. The cache may contain **at most `search.max_results` message identities**; never persist message bodies, attachments, a local search index, or a separate searchable message-metadata collection.
5. Invalidate the affected session search caches when IMAP notifications or confirmed operations change membership, match criteria, sorting values, mailbox availability, or `UIDVALIDITY` for any participating mailbox. Invalidation triggers **no immediate re-query**; rebuild only when that session next requests the affected search or page, and do not serve stale identities as current results.
6. Keep the cache across transient WebSocket reconnections only while its authenticated backend session remains valid. Release it on logout, session invalidation or expiry, and backend restart, using the established session lifecycle and without maintaining a persistent IMAP connection.
7. Preserve per-mailbox failure details and an explicit **complete/incomplete status** alongside the cached identities throughout pagination. Use that information for the request-bound warning result under RTCA029; do not include `incomplete` or `failed_folders` in successful cached-page results. Never claim the result is exhaustive after a partial failure, or that cached identities remain valid after relevant mailbox state changes.

**Automatically rebuild an invalidated search when a page is requested:**

1. Retain the **active search's scope, criteria (including nested boolean groups), and effective sorting options** in its authenticated-session cache alongside the ordered physical message identities, so the backend can rerun the same search without requiring the client to reconstruct it for a subsequent page request.
2. When a relevant mailbox change invalidates the ordered results, **do not rerun the search immediately**. On the **next page request for that same active search**, automatically rerun the original search across its scope, recompute the full combined result and global ordering, and replace the invalidated identities before selecting the requested page.
   **Before regenerating**, validate that **every mailbox in the original, unchanged search array still exists** in the current IMAP inventory. If **any** has been deleted or renamed, return **`folder-not-found`** without executing a partial search, without serving the invalidated cached results, and without creating a replacement result cache. Do not silently drop the missing folder, expand the scope, or treat it as an ordinary per-mailbox search failure; the client must explicitly start a new search with an updated folder array.
3. Reapply the current administrator-controlled **`search.max_results` limit** to both final matches and any `BODYSTRUCTURE` inspection candidates during regeneration. If it is exceeded, return the previously defined `search-limit-exceeded` error rather than a truncated page.
4. After regenerating the search, recalculate its available pages using the updated `total_results` and effective `page_size`, and apply the **same bidirectional page-bound clamping** used when the cache is already valid: below page 1 goes to page 1, above the last available page goes to that last page, and an in-range request stays unchanged. Message additions, removals, moves, or metadata changes may shift entries between pages; never return stale cached positions.
5. Preserve existing partial-failure and uncertain-result reporting if the regenerated search cannot cover every mailbox; **cache and paginate the available partial results** with their incomplete status. A new explicitly requested search still replaces the session's active search and cache.

**Partial search failures and pagination of incomplete results:**

1. If **at least one in-scope selectable mailbox is searched successfully** while one or more others fail, **keep the successfully retrieved matches**, order them globally among the available results, and **cache this partial ordered list** for the active authenticated session, subject to `search.max_results`. This also applies when the successful mailbox searches return no matches.
2. Preserve an explicit **incomplete-results indicator** and details of the failed mailboxes in the session search state for the initial search and all subsequent pages from that cache. Report these details in the warning result of the execution that detects the failures under RTCA029, without repeating them on successful cached-page retrieval.
3. **Do not treat the partial failure itself as cache invalidation.** Following page requests must reuse the same incomplete cached result without automatically retrying failed mailbox searches. To retry those mailboxes the client must initiate a **new explicit search** at the user's request, replacing the prior cache.
4. Continue to invalidate the cache for **actual relevant mailbox changes** as previously approved; only that independent invalidation causes an automatic regeneration on a later page request. If regeneration fails partially, its new partial result is likewise cached and marked incomplete.
5. Return **one `total_results` count** equal to the number of message identities actually obtained in the current ordered result cache, even when the search is incomplete. Use that same count for pagination across the available results. Report the incomplete-results condition through the request-bound warning code and failed mailboxes in its data; do not set `total_results` to `null` or introduce a separate hypothetical account-wide count. The incomplete status tells the client that additional matches may exist outside the successfully searched mailboxes.

**All searched mailboxes fail:**

1. If **every attempted selectable mailbox search fails** and none succeeds, return an identifiable **search-failed** error with the available per-mailbox failure details. **Do not return `total_results = 0` as though the search had succeeded**, and do not save an empty or partial ordered-result cache for that failed execution.
2. Apply the same rule when regenerating an invalidated search. Do not serve its previously invalidated cached identities as current results or retain a failed regeneration as a usable cache.
3. A search that **successfully checks all applicable mailboxes and finds no messages** is instead a completed search with `total_results = 0` and page 1 empty. If some mailboxes succeed with zero matches and others fail, use the approved **partial-result cache** and incomplete-results indication, with `total_results = 0`.
4. If the resolved search scope contains **zero selectable IMAP mailboxes**, including a non-selectable (`\Noselect`) folder without selectable descendants, **do not issue `UID SEARCH`**. Return a **successful, complete** search response with `total_results = 0`, an empty page 1, and no mailbox failures or incomplete-results status. **Cache the empty ordered result** for this active search under the same session rules as a successful zero-match search. Do not classify the absence of attempted mailbox searches as an all-mailbox failure.

**Successful JSON search-result response and listing metadata:**

1. Return a single result structure for one-folder and multi-folder searches: `messages` (ordered page entries), `total_results` (actual number of obtained matching messages), `page` (effective page), and `total_pages` (number of accessible pages at the account's effective page size, capped by `[pagination].max_number_pages` under `RTGS004`). Do not include redundant `page_size`. Include `result.data.sort` with `by` and `direction` only when the actual ordering differs from the requested ordering or, when no override was supplied, the configured default ordering. A sorting fallback alone is not a warning.
2. For **every** entry in `messages`, return its `folder`, `uidvalidity`, and `uid`, even when searching only one mailbox. Unlike `RTRM006` single-folder listing responses, search results do not lift the mailbox identity to the response level.
3. Reuse `RFRM013` and the individual listing metadata retrieval of `RTRM006`: provide `subject`, sender (`from` display name and email when present), message `date_sent` (message Date header), `date_received` (IMAP INTERNALDATE), `size`, `flags`, and `has_attachments`. Request the necessary `ENVELOPE`, `INTERNALDATE`, `RFC822.SIZE`, `FLAGS`, and `BODYSTRUCTURE` metadata only for the resulting page, **reusing any data already retrieved for global sorting** rather than fetching it twice. Do not download bodies or attachment contents. Do not require recipients, body previews, or conversation counters.
4. Preserve the previously approved global result order, page clamping, and available-result `total_results`. With no matches, return `messages: []`, `total_results: 0`, and `page: 1` with an empty page count (`total_pages: 0`).
5. Use `result.type: "success"` and `result.data` for the established search page fields. For a newly detected partial search failure, use `result.type: "warning"`, `result.code: "search-incomplete"`, and the same `result.data` fields plus `failed_folders` (per-mailbox failure details under RTCA029). For complete failure use `result.type: "error"` with the applicable code and contextual data. Do not include a redundant `incomplete` boolean. Preserve the cache and warning reuse rules under RTCA029.

**Common successful search response envelope:** Both `search` and `search_page` use the following structure, with the corresponding requested operation name. Each message contains its full physical identity and the approved RTRM006 individual-message metadata. Use `total_results` for the total obtained matching messages across the active ordered result set, not just the current page; this name also applies to partial search responses. Do not return `page_size` or `search_id` in the successful response. Include `sort` only under the effective-ordering rule above, for both `search` and `search_page`, including cached pages and regenerated results. Apply the same conditional field to partial-search warning responses.

```json
{
  "type": "response",
  "operation": "search",
  "result": {
    "type": "success",
    "data": {
      "messages": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "uid": 12583,
          "subject": "Factura",
          "from": {
            "name": "Administración",
            "email": "admin@example.com"
          },
          "date_sent": "2026-12-12T10:30:00+01:00",
          "date_received": "2026-12-12T10:30:05+01:00",
          "size": 24576,
          "flags": {
            "read": false,
            "answered": false,
            "flagged": false,
            "draft": false
          },
          "has_attachments": true
        }
      ],
      "total_results": 1,
      "page": 1,
      "total_pages": 1
    }
  }
}
```

**Common partial search response envelope:** For both `search` and `search_page`, when an initial search or a regeneration detects a partial mailbox-search failure, return `result.type: "warning"` and `result.code: "search-incomplete"`. Use the same `result.data` fields and message-entry schema as for success, with the additional `failed_folders` array of objects identifying each failed mailbox by `folder`. Use the requested operation name. Count only actually obtained matching identities in `total_results`; preserve the approved global pagination and zero-match rules. Later page requests served successfully from the same cached incomplete result return success without repeating the warning or `failed_folders`; a subsequent regeneration that detects partial failures returns warning again. Preserve the existing RTCA029 warning and cache semantics.

```json
{
  "type": "response",
  "operation": "search",
  "result": {
    "type": "warning",
    "code": "search-incomplete",
    "data": {
      "messages": [],
      "total_results": 0,
      "page": 1,
      "total_pages": 0,
      "failed_folders": [
        {
          "folder": "Archive"
        }
      ]
    }
  }
}
```

**Search operation errors:** For `search` and `search_page`, return the standard response envelope with the requested operation name, `result.type: "error"`, and the applicable code below. Apply each code in the operation and execution phase where its condition occurs.

| Code | Meaning | `result.data` |
| --- | --- | --- |
| `search-scope-required` | No mailbox scope was supplied or the supplied array is empty. | Omit. |
| `folder-not-found` | One or more requested mailboxes do not exist, including when validating the retained scope before regeneration. | `folders`: array of missing mailbox names. |
| `invalid-search-criteria` | The search criteria are invalid. | Omit. |
| `search-limit-exceeded` | Either count subject to the configured search-processing limit would exceed that limit. | `max_results`: configured limit. |
| `search-failed` | All attempted selectable mailbox searches failed. | `failed_folders`: array of objects containing `folder`, as in the partial search response. |
| `search-not-available` | A pagination request has no active search definition in the session. | Omit. |

Do not report a match count when the processing limit is exceeded: execution may have stopped before determining the full count. Preserve the existing scope validation, cache, regeneration and partial-result rules. Do not return or cache a successful empty result when all attempted mailbox searches fail.

```json
{
  "type": "response",
  "operation": "search",
  "result": {
    "type": "error",
    "code": "search-limit-exceeded",
    "data": {
      "max_results": 500
    }
  }
}
```

**Advanced-search page size:**

1. Reuse the account's effective `page_size` preference as defined in `RFGS002`/`RTGS004`, including the administrator-configured default, minimum, and maximum and the established user-override fallback behavior. Do **not** add a separate search-specific page-size setting.
2. Every advanced-search page contains **individual matching messages**, independently of `thread_view`. Apply this page size only **after global ordering** of the complete matching result set, both on the initial request and when using or regenerating the session cache.
3. Keep `page_size` and the shared `[pagination].max_number_pages` independent of the administrator-only `[search].max_results` processing cap: pagination never permits exceeding the processing limit and the processing limit does not change the effective page size. All search page-count calculations, including after cache regeneration or a page-size change, use the smaller of the actual page count and the configured maximum; preserve the actual matching-message count.
4. For **all page requests, with a valid cache or after regeneration**, clamp integer page numbers to the available range. If the requested page is **less than 1**, return page **1**; if it exceeds the **last available page**, return that last page; otherwise return the requested page. When `total_results = 0`, return **page 1 with an empty result list**. Return the **effective page number** in the response, allowing the frontend to update navigation without an additional request.

**Change of `page_size` during an active advanced search:**

1. When the effective account `page_size` preference changes, **reuse the existing valid ordered search-result cache** for that authenticated session. The change alone must not invalidate cached message identities, rerun `UID SEARCH`, or repeat global sorting.
2. Recalculate page boundaries using the new effective `page_size`, and paginate the same ordered result identities. This does not change search scope, matching criteria, ordering, `total_results`, or the administrator-controlled `[search].max_results` limit.
3. Apply the previously approved bidirectional page-bound clamping: if the requested page now exceeds the last available page, return that last page; if it is below 1, return page 1; if there are no results, return an empty page 1. Include the effective page number in the response so the frontend can update its navigation without an additional request.
4. If the cache was independently invalidated by a relevant mailbox change, follow the already approved on-demand regeneration rules; a `page_size` change by itself does not cause regeneration.

**Reject advanced searches without effective conditions:**

1. Validate the client-provided search expression before querying any IMAP mailbox. Require **at least one effective supported search criterion**; an absent criteria expression or a tree containing only empty logical groups/operators does not qualify.
2. Reject these requests with an identifiable **invalid-search-criteria** error; do not replace them with IMAP `UID SEARCH ALL` or traverse the account merely to return unfiltered results. Existing folder-listing operations provide unfiltered mailbox browsing.
3. Validate the approved client-to-backend JSON criteria tree specified above; an invalid or empty effective expression is rejected before any IMAP query.

**Search request, page request, and lifecycle under frontend/backend communications:**

1. The initial `search` request supplies the previously defined `params.folders`, `params.criteria`, and optional `params.sort` and **returns the first page** after completing the search. It replaces the current session's prior active advanced search and its result cache.
2. For a subsequent search page, use `operation: "search_page"` in the standard WebSocket request envelope with **only** the required integer `params.page`, with no repeated folders, criteria, sorting, or explicit search identifier. Resolve the active search solely from the authenticated session, reuse the ordered cache when valid, and apply the existing on-demand regeneration and page-clamping behavior otherwise. If no active search exists, return `search-not-available`.

   ```json
   {
     "type": "request",
     "operation": "search_page",
     "params": {
       "page": 3
     }
   }
   ```
3. **Any frontend-initiated request to Postela other than an initial advanced search or a search-pagination request terminates that session's active advanced search.** On receipt of such a request, clear both the ordered search-result identity cache and the retained active search definition (scope, criteria, sorting), whether it requests a folder listing, message reading, a preference operation, or another auxiliary frontend operation. This rule does not clear independent folder-listing or conversation caches.
4. **Backend-originated communications, notifications, and other server-initiated activity do not by themselves terminate the active search or clear its definition.** Distinguish this lifecycle rule from relevant IMAP state changes: those may independently **invalidate the cached result identities while retaining the active search definition**, according to the previously approved on-demand regeneration rules; they are not equivalent to a frontend-initiated non-search request.
5. After a frontend non-search request clears the active search, a later search requires the full initial search request. A page-only request instead receives `search-not-available`; do not reconstruct or regenerate the abandoned search.

**Page requests when no active search exists in the authenticated session:**

1. Distinguish an **invalidated search-result cache**, whose active search criteria are still retained and can be regenerated on demand, from an **absent active search**, for which no search criteria remain in the current session.
2. When a pagination request arrives without an active advanced search in its authenticated session, return an identifiable **search-not-available** error. Do not attempt to reconstruct the prior search from incomplete information or silently start a different search.
3. Let the client **explicitly submit a new search** using criteria it still holds in its own interface. Do not persist search expressions in the database solely to recover after logout, session expiry, backend restart, or reauthentication. Existing authentication/session errors remain governed by the established session rules.

**RTRM014 is complete for the approved scope.** The unified result envelope and cached partial-result reporting follow RTCA027–RTCA029.

**Related requirements:** RFRM044–RFRM050, RFRM061–RFRM062; RTRM001, RTRM006–RTRM007; RTSN.

## Scope boundaries and follow-up documentation

- **Quota information:** `RTRM002` implements only on-demand `STORAGE` usage and limit, beginning with `GETQUOTAROOT INBOX`. A complete per-mailbox quota-root inventory and other quota resources are outside the initial scope.
- **Folder modifications, listings and message operations:** `RTRM003`–`RTRM005` cover folder creation, renaming, movement and deletion; `RTRM006`–`RTRM007` cover individual and grouped-conversation listings; `RTRM008`–`RTRM009` cover message and conversation retrieval; `RTRM010`–`RTRM013` cover flag updates, moves, deletion and spam classification; `RTRM014` covers advanced search.
- **Server authority:** actual mailbox inventory, status values, attributes, and access restrictions come from the IMAP server.
