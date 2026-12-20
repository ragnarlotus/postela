# Reading and management

**Group:** `RTRM`

**Numbering:** `RTRM001`, `RTRM002`, `RTRM003`…

**Related requirements:** [Functional reading and management](../functional/reading-and-management.md) (`RFRM`), [Technical general settings](./general-settings.md) (`RTGS`), [Core architecture](./core-architecture.md) (`RTCA`), and [Sync and notifications](./sync-and-notifications.md) (`RTSN`).

## Scope

This document specifies the technical implementation of mailbox reading and management through IMAP, following the functional requirements in `RFRM`.

The requirements are introduced incrementally as their behavior is agreed. `RTRM001` covers folder hierarchy retrieval and status counters; `RTRM002` covers on-demand account storage usage and limit; `RTRM003` covers creation of individual mailboxes and subfolders; `RTRM004` covers folder renaming and movement; `RTRM005` covers folder deletion. `RTRM006` covers filtered, sorted, paginated individual-message listings. `RTRM007` covers grouped-conversation listings and their session cache. `RTRM008` covers individual-message reading, headers, and downloads. `RTRM009` covers conversation reading. `RTRM010` covers explicit IMAP flag updates, bulk read-state actions, and reuse of the established synchronization mechanisms. `RTRM011` covers message moves, archive/unarchive reuse, and safe handling of confirmed, partial, and uncertain outcomes. `RTRM012` covers selected-message deletion, permanent deletion, emptying folders, and deleting conversations from both grouped listings and open conversation views. `RTRM013` covers spam and not-spam classification using IMAP message moves and the approved conversation-scoping rules. `RTRM014` defines the approved advanced IMAP search contract, processing, result pagination, and session-cache lifecycle. Cross-cutting error transport and notification presentation are specified separately; remaining operations, if needed, belong in subsequent requirements.

## Technical requirements

The complete requirements are organized by topic below. Existing requirement headings are retained here so links to this group and its original anchors remain usable.

### Folder inventory and status

[Read this topic](./mailbox-folders-and-quota.md#folder-inventory-and-status).

#### RTRM001 — Retrieve folder hierarchy and status safely

[Read the complete requirement](./mailbox-folders-and-quota.md#rtrm001--retrieve-folder-hierarchy-and-status-safely).

### Storage quota

[Read this topic](./mailbox-folders-and-quota.md#storage-quota).

#### RTRM002 — On-demand storage usage and limit through IMAP

[Read the complete requirement](./mailbox-folders-and-quota.md#rtrm002--on-demand-storage-usage-and-limit-through-imap).

### Folder creation

[Read this topic](./mailbox-folders-and-quota.md#folder-creation).

#### RTRM003 — Create an individual IMAP mailbox or subfolder

[Read the complete requirement](./mailbox-folders-and-quota.md#rtrm003--create-an-individual-imap-mailbox-or-subfolder).

### Folder renaming and movement

[Read this topic](./mailbox-folders-and-quota.md#folder-renaming-and-movement).

#### RTRM004 — Rename or move existing IMAP folders

[Read the complete requirement](./mailbox-folders-and-quota.md#rtrm004--rename-or-move-existing-imap-folders).

### Folder deletion

[Read this topic](./mailbox-folders-and-quota.md#folder-deletion).

#### RTRM005 — Delete IMAP folders under administrator policies

[Read the complete requirement](./mailbox-folders-and-quota.md#rtrm005--delete-imap-folders-under-administrator-policies).

### Individual-message listing, filtering, and pagination

[Read this topic](./message-listings.md#individual-message-listing-filtering-and-pagination).

#### RTRM006 — Server-side filtering, sorting, and paginated individual-message listings

[Read the complete requirement](./message-listings.md#rtrm006--server-side-filtering-sorting-and-paginated-individual-message-listings).

### Grouped conversation listings

[Read this topic](./message-listings.md#grouped-conversation-listings).

#### RTRM007 — Grouped conversation structure and folder-local quick filters

[Read the complete requirement](./message-listings.md#rtrm007--grouped-conversation-structure-and-folder-local-quick-filters).

### Individual-message reading

[Read this topic](./message-reading.md#individual-message-reading).

#### RTRM008 — Identify and fetch one message safely

[Read the complete requirement](./message-reading.md#rtrm008--identify-and-fetch-one-message-safely).

### Conversation reading

[Read this topic](./message-reading.md#conversation-reading).

#### RTRM009 — Open a conversation from a selected message

[Read the complete requirement](./message-reading.md#rtrm009--open-a-conversation-from-a-selected-message).

### Message flag operations

[Read this topic](./message-flags-and-moves.md#message-flag-operations).

#### RTRM010 — Explicitly set or clear message flags

[Read the complete requirement](./message-flags-and-moves.md#rtrm010--explicitly-set-or-clear-message-flags).

### Moving messages

[Read this topic](./message-flags-and-moves.md#moving-messages).

#### RTRM011 — Move messages between existing folders

[Read the complete requirement](./message-flags-and-moves.md#rtrm011--move-messages-between-existing-folders).

### Message deletion

[Read this topic](./message-deletion-and-spam.md#message-deletion).

#### RTRM012 — Delete messages under the account deletion policy

[Read the complete requirement](./message-deletion-and-spam.md#rtrm012--delete-messages-under-the-account-deletion-policy).

### Spam classification

[Read this topic](./message-deletion-and-spam.md#spam-classification).

#### RTRM013 — Classify messages and conversations as spam or not spam

[Read the complete requirement](./message-deletion-and-spam.md#rtrm013--classify-messages-and-conversations-as-spam-or-not-spam).

### Message search

[Read this topic](./message-search.md#message-search).

#### RTRM014 — On-demand IMAP message search

[Read the complete requirement](./message-search.md#rtrm014--on-demand-imap-message-search).

## Scope boundaries and follow-up documentation

- **Quota information:** `RTRM002` implements only on-demand `STORAGE` usage and limit, beginning with `GETQUOTAROOT INBOX`. A complete per-mailbox quota-root inventory and other quota resources are outside the initial scope.
- **Folder modifications, listings and message operations:** `RTRM003`–`RTRM005` cover folder creation, renaming, movement and deletion; `RTRM006`–`RTRM007` cover individual and grouped-conversation listings; `RTRM008`–`RTRM009` cover message and conversation retrieval; `RTRM010`–`RTRM013` cover flag updates, moves, deletion and spam classification; `RTRM014` covers advanced search.
- **Server authority:** actual mailbox inventory, status values, attributes, and access restrictions come from the IMAP server.
