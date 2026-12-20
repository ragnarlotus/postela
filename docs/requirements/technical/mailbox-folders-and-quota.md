# Mailbox folders and quota

**Group:** `RTRM`

Part of [Reading and management](./reading-and-management.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTRM001 — Retrieve folder hierarchy and status safely](#rtrm001--retrieve-folder-hierarchy-and-status-safely)
- [RTRM002 — On-demand storage usage and limit through IMAP](#rtrm002--on-demand-storage-usage-and-limit-through-imap)
- [RTRM003 — Create an individual IMAP mailbox or subfolder](#rtrm003--create-an-individual-imap-mailbox-or-subfolder)
- [RTRM004 — Rename or move existing IMAP folders](#rtrm004--rename-or-move-existing-imap-folders)
- [RTRM005 — Delete IMAP folders under administrator policies](#rtrm005--delete-imap-folders-under-administrator-policies)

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

