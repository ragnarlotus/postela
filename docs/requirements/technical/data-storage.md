# Data storage

**Group:** `RTDS`

**Numbering:** `RTDS001`, `RTDS002`, `RTDS003`…

**Related requirements:** [Functional data storage](../functional/data-storage.md) (`RFDS`) and [Core architecture](./core-architecture.md) (`RTCA`).

## Scope

This document defines how the Postela backend persists its own account data, protects database integrity, applies schema migrations, and performs scheduled and pre-migration backups.

It describes the **technical implementation** of behaviors established in `RFDS`. General backend configuration, session management, security, and service startup are defined in `RTCA`.

Postela must **never persist email messages, mail-server passwords, session tokens, or session state**. Email messages remain on the IMAP server. The database is reserved for Postela's own account records, sender identities, contacts, trusted senders, account-wide preference overrides, registered client applications, and client-specific preferences.


## Contents

- [Storage engine and database access](#storage-engine-and-database-access)
- [Account and identity schema](#account-and-identity-schema)
- [Contacts schema](#contacts-schema)
- [Trusted senders and preferences schema](#trusted-senders-and-preferences-schema)
- [Schema versioning and migrations](#schema-versioning-and-migrations)
- [Scheduled backups and retention](#scheduled-backups-and-retention)
- [Storage location and permissions](#storage-location-and-permissions)
- [Registered applications and generic client preferences](#registered-applications-and-generic-client-preferences)

## Technical requirements

### Storage engine and database access

#### RTDS001 — SQLite storage engine

The backend must use **SQLite** as the initial persistent storage engine for Postela's application data.

The initial architecture must not require a separately managed database server, such as PostgreSQL or MariaDB.

**Related functional requirements:** RFDS001–RFDS034.

#### RTDS002 — Write-Ahead Logging mode

SQLite must operate in **Write-Ahead Logging (WAL)** mode to allow concurrent readers while a transaction writes data.

The implementation must respect SQLite's single-writer constraint. The database's `-wal` and `-shm` auxiliary files must be treated as part of its operational storage, not as independent backup files.

#### RTDS003 — Connection pool and busy handling

The backend must access SQLite through a **connection pool with a configurable maximum size**.

The application must allow concurrent reads and coordinate writes in accordance with SQLite's locking behavior. Database connections must use a configurable busy/wait timeout rather than immediately failing when a temporary write lock is encountered.

Connections and transactions must be released promptly after use.

Use the following initial administrative defaults:

```toml
[database]
max_connections = 4
busy_timeout_ms = 5000
```

`max_connections` limits the total number of simultaneously open SQLite connections in the shared application pool. `busy_timeout_ms` configures SQLite's per-connection busy timeout in milliseconds; it is not a general operation or pool-acquisition timeout. Both values are explicit positive integers, not `auto`. Reassess the defaults during performance testing.

#### RTDS004 — Foreign-key enforcement

Every SQLite connection must have foreign-key enforcement enabled using `PRAGMA foreign_keys = ON`, including connections used for migrations and other database maintenance.

Relationships between accounts and their associated records must be expressed through foreign keys.

#### RTDS005 — Atomic modifications and constraints

Operations that must update multiple records consistently must use database transactions.

The schema must apply `PRIMARY KEY`, `UNIQUE`, `NOT NULL`, and foreign-key constraints where appropriate. Data validation in Go complements, but does not replace, database integrity constraints.

Any multi-step operation must either commit a consistent result or roll back its uncommitted changes.

#### RTDS006 — Persistent-data isolation and cascades

All account-owned records must be associated with their owning account, and backend queries and modifications must be scoped to the authenticated account.

References to another account's records must not be accepted simply because their numeric identifiers exist.

Deleting an account must remove its owned sender identities, contacts, contact email addresses, contact telephone numbers, trusted senders, account-wide preferences, registered client applications, and their client-specific preferences using appropriate foreign keys and `ON DELETE CASCADE` rules.

Deleting data in Postela must not issue deletion commands against the remote mail server.

**Account deletion request:** Expose the authenticated WebSocket operation `delete_account` under RTCA027. It requires no parameters and applies exclusively to the authenticated account, deleting its persistent Postela data according to RFDS004 and the cascading relationships defined above.

```json
{
  "type": "request",
  "operation": "delete_account"
}
```

**Account deletion response:** After successful deletion of the account and all its associated persistent Postela data, return the explicit confirmation `result.type: "success"`. Send the confirmation only after the deletion has committed successfully.

```json
{
  "type": "response",
  "operation": "delete_account",
  "result": {
    "type": "success"
  }
}
```

**Account deletion and session invalidation:** After successful account deletion commits, invalidate every session and token belonging to the deleted account, including valid temporarily disconnected sessions. Send the successful `delete_account` response to the requesting session, then close the account's established WebSockets using the existing session-invalidation close code `4001` under RTSN015. Release the account's IMAP connections and associated resources. Do not affect sessions or resources belonging to other accounts.

**Account deletion errors:** If the account deletion transaction fails, roll it back in full, preserving all persistent account data. Do not invalidate any session as a consequence of the failed deletion. Return `account-deletion-failed` in the standard operation-error envelope without `data`; retain technical diagnostics in backend logs.

```json
{
  "type": "response",
  "operation": "delete_account",
  "result": {
    "type": "error",
    "code": "account-deletion-failed"
  }
}
```

**Related functional requirements:** RFDS003–RFDS005.

### Account and identity schema

#### RTDS007 — Account identifiers and metadata

The `accounts` table must use a numeric internal `id` as its primary key and an `email` column with a uniqueness constraint as the account's application-level identifier.

It must record the account's creation timestamp and most recent successful-login timestamp.

Other account-owned tables must reference `accounts.id` through an `account_id` foreign key rather than duplicating the account email in every relationship.

**Related functional requirements:** RFDS001, RFDS002.

#### RTDS008 — Account registration transaction

On the first successful authentication, account registration must be performed atomically with creation of the account's first default sender identity. Initialize `display_name` to `""`, `reply_to` and `signature` to `null`, and `is_default` to `true`. Compose the From header without a display name when `display_name` is empty, using only the authenticated account address (RFDS006–RFDS008).

On subsequent successful authentications, the existing account record must be reused and its last-login timestamp updated without resetting its original creation timestamp or duplicating its identity.

Failed authentications must not create persistent account records.

**Related functional requirements:** RFDS001, RFDS002, RFDS006.

#### RTDS009 — Sender identity schema

The `sender_identities` table must contain:

- `id`: internal primary key.
- `account_id`: owning account.
- `display_name`: sender display name.
- `reply_to`: optional reply address.
- `signature`: optional signature.
- `is_default`: whether the identity is the account's default.

It must **not contain a separately configurable sender/`From` email address**. The backend must derive and enforce `From` from the authenticated account when composing messages.

**Related functional requirements:** RFDS006–RFDS008.

#### RTDS010 — Exactly one default sender identity

The database must enforce **at most one default sender identity per account** using a partial unique index on the account identifier for identities marked as default.

Backend transactions must additionally maintain **at least one default identity per registered account**, including when identities are created, changed, or deleted.

Changing the default must atomically clear the previous default and set the new one. Deleting a default identity must not leave a registered account without a default identity.

**Sender-identity WebSocket operations:** Expose the following authenticated, account-scoped operations using RTCA027:

| Operation | Responsibility |
| --- | --- |
| `get_sender_identities` | Retrieve all sender identities belonging to the authenticated account. |
| `create_sender_identity` | Create a sender identity. |
| `update_sender_identity` | Modify an existing sender identity, including selecting it as the default. |
| `delete_sender_identity` | Delete a sender identity. |

Use `update_sender_identity` to select the default identity; do not introduce a separate operation for that purpose. Preserve the exactly-one-default invariant and the fixed authenticated `From` address defined in RTDS009–RTDS010.

**Sender-identity retrieval:** `get_sender_identities` requires no parameters and returns the array of all identities belonging to the authenticated account directly in `result.data`. Each identity contains `id`, `display_name`, `reply_to`, `signature`, and `is_default`. Use `null` for absent optional `reply_to` and `signature` values. Do not include `account_id` or `email` in the identity objects, because the authenticated account is already known by the client.

```json
{
  "type": "response",
  "operation": "get_sender_identities",
  "result": {
    "type": "success",
    "data": [
      {
        "id": 1,
        "display_name": "Oscar",
        "reply_to": null,
        "signature": null,
        "is_default": true
      }
    ]
  }
}
```

**Sender-identity creation:** `create_sender_identity` requires `params.display_name`. The optional `reply_to` and `signature` fields default to `null` when omitted. The optional boolean `is_default` defaults to `false`; when `true`, creation and replacement of the previous default must occur atomically, preserving the exactly-one-default invariant. The backend generates the identity's `id`.

After successful creation, return only the generated identity identifier in `result.data.id`, rather than repeating the submitted identity attributes.

```json
{
  "type": "response",
  "operation": "create_sender_identity",
  "result": {
    "type": "success",
    "data": {
      "id": 2
    }
  }
}
```

```json
{
  "type": "request",
  "operation": "create_sender_identity",
  "params": {
    "display_name": "Oscar",
    "reply_to": null,
    "signature": null,
    "is_default": false
  }
}
```

**Sender-identity update:** `update_sender_identity` requires `params.id`, identifying an existing identity belonging to the authenticated account. All other supported identity fields (`display_name`, `reply_to`, `signature`, `is_default`) are optional; modify only the supplied fields. Accept `null` for `reply_to` and `signature` to remove their values. Setting `is_default` to `true` must atomically replace the previous default. Reject an update setting `is_default` to `false` on the current default identity, preserving the exactly-one-default invariant.

```json
{
  "type": "request",
  "operation": "update_sender_identity",
  "params": {
    "id": 2,
    "display_name": "Oscar",
    "is_default": true
  }
}
```

After a successful `update_sender_identity` operation, return the explicit confirmation `result.type: "success"`, without repeating the submitted identity attributes.

```json
{
  "type": "response",
  "operation": "update_sender_identity",
  "result": {
    "type": "success"
  }
}
```

**Sender-identity deletion:** `delete_sender_identity` requires `params.id`, identifying an existing identity belonging to the authenticated account. Reject deletion of the current default identity. To delete it, the user must first select another identity as the default using `update_sender_identity`. The backend must not automatically choose a replacement default.

```json
{
  "type": "request",
  "operation": "delete_sender_identity",
  "params": {
    "id": 2
  }
}
```

After successful deletion, return the explicit confirmation `result.type: "success"`.

```json
{
  "type": "response",
  "operation": "delete_sender_identity",
  "result": {
    "type": "success"
  }
}
```

**Sender-identity error codes:** Use the standard operation-error envelope in RTCA027–RTCA029 with these codes:

| Code | Meaning |
| --- | --- |
| `sender-identity-not-found` | The identity does not exist or does not belong to the authenticated account. |
| `default-identity-required` | The request attempts to delete the current default identity or clear its default status. |
| `invalid-sender-identity` | Invalid creation or update parameters. |

For `invalid-sender-identity`, include the rejected fields and their individual reasons in `result.data`, reusing `invalid-type` and `invalid-value`. Do not disclose whether an inaccessible identity belongs to another account.

**Sender-identity change events:** After a successful identity creation, update, or deletion commits, send a single `sender_identities_changed` event to the other connected sessions of the authenticated account, regardless of `client_id`. Its `data` contains the complete updated array of sender identities using the same identity-object schema as `get_sender_identities`, including the current default status of each identity. Do not define separate event types for creation, update, or deletion.

```json
{
  "type": "sender_identities_changed",
  "data": [
    {
      "id": 1,
      "display_name": "Oscar",
      "reply_to": null,
      "signature": null,
      "is_default": true
    }
  ]
}
```

**Related functional requirements:** RFDS006, RFDS007.

### Contacts schema

#### RTDS011 — Contacts table

The `contacts` table must contain the contact's internal `id`, owning `account_id`, name, and optional organization and notes.

Enforce uniqueness of contact names per account in SQLite using a constraint consistent with the case-insensitive full-name comparison used for contact import. Reject explicit creation or update if the requested name belongs to another contact of the same account. Updating a contact without changing its name or changing only its letter case must not conflict with itself.

A contact belongs to one account only. Contact management must not create a global address book or an independent recipient-history store.

**Related functional requirements:** RFDS009–RFDS011.

#### RTDS012 — Multiple contact email addresses

The `contact_emails` table must relate each email address to its parent contact through `contact_id`.

Each contact must support **one or more** email addresses without artificial fixed columns such as `email1` or `email2`. Deleting a contact must cascade to its email-address records.

Backend validation must prevent saving a contact without any email address.

**Related functional requirements:** RFDS010, RFDS011.

#### RTDS013 — Multiple contact telephone numbers

The `contact_phones` table must relate each optional telephone number to its parent contact through `contact_id`.

A contact may have multiple telephone numbers. Deleting a contact must cascade to its telephone-number records.

**Related functional requirements:** RFDS010, RFDS011.

#### RTDS014 — Contact import duplicate checks

During vCard import, identify existing contacts **within the same account** by exact full-name comparison (`name`), case-insensitively. If no name matches, create a new contact. Email addresses must not determine contact identity during import; the same email address may belong to different contacts.

When an imported contact matches an existing contact by name, merge the imported information into the existing contact, preserving its `id`:

- `name`: use the imported name when supplied.
- `emails`: combine existing and imported addresses without duplicates.
- `phones`: combine existing and imported telephone numbers without duplicates.
- `organization`: use the imported organization when supplied.
- `notes`: retain existing notes and append imported notes when different.

Fields absent from the imported contact must not remove existing information. Deduplicate email addresses and telephone numbers within the individual merged contact only, not across different contacts.

Skip an individual imported contact if it has no name or no valid email address. Continue processing the remaining contacts; an invalid contact must not prevent importing valid contacts.

**Related functional requirements:** RFDS013, RFDS014.

**Contact-management WebSocket operations:** Expose the following authenticated, account-scoped operations using RTCA027:

| Operation | Responsibility |
| --- | --- |
| `get_contacts` | Retrieve contacts belonging to the authenticated account. |
| `create_contact` | Create a contact. |
| `update_contact` | Modify an existing contact. |
| `delete_contact` | Delete a contact. |
| `import_contacts` | Import contacts from a vCard file under RFDS013 and RTDS014. |
| `export_contacts` | Export contacts to a vCard file under RFDS014. |

**Contact retrieval:** `get_contacts` does not require parameters. When no search parameter is supplied, return all contacts belonging to the authenticated account directly as an array in `result.data`. The optional string parameter `params.search` filters contacts by case-insensitive substring matching against `name`, any entry in `emails`, any entry in `phones`, or `organization`. When `search` is omitted or empty, return all contacts. When no contacts match, return `result.data: []`. Use the same result structure for complete and filtered retrievals. Each contact contains `id`, `name`, `emails`, `phones`, `organization`, and `notes`. The `emails` and `phones` fields are arrays of strings. Return `phones: []` when no telephone numbers are defined, and `null` for absent `organization` and `notes`. Preserve the requirement of at least one email address per contact (RTDS012).

```json
{
  "type": "response",
  "operation": "get_contacts",
  "result": {
    "type": "success",
    "data": [
      {
        "id": 1,
        "name": "Juan García",
        "emails": [
          "juan@example.com",
          "juan@empresa.com"
        ],
        "phones": [
          "+34600123456"
        ],
        "organization": "Empresa",
        "notes": null
      }
    ]
  }
}
```

```json
{
  "type": "request",
  "operation": "get_contacts",
  "params": {
    "search": "garcía"
  }
}
```

**Contact creation:** `create_contact` requires `params.name` and `params.emails`, with at least one valid email address. The `phones`, `organization`, and `notes` fields are optional and are omitted from the request when not supplied. For omitted optional fields, represent the absence of phone numbers as `[]` and absent organization and notes as `null` in stored contact data and returned contact objects. The backend generates the contact's `id`.

```json
{
  "type": "request",
  "operation": "create_contact",
  "params": {
    "name": "Juan García",
    "emails": ["juan@example.com"]
  }
}
```

After successful contact creation, return only the generated contact identifier in `result.data.id`, without repeating the submitted contact attributes.

```json
{
  "type": "response",
  "operation": "create_contact",
  "result": {
    "type": "success",
    "data": {
      "id": 2
    }
  }
}
```

**Contact update:** `update_contact` requires `params.id`, identifying an existing contact belonging to the authenticated account. All other supported contact fields (`name`, `emails`, `phones`, `organization`, `notes`) are optional; modify only the supplied fields. When supplied, `emails` and `phones` each replace their entire respective array. The `emails` array must contain at least one valid email address. Use `phones: []` to remove all telephone numbers and `null` for `organization` or `notes` to remove their respective values.

```json
{
  "type": "request",
  "operation": "update_contact",
  "params": {
    "id": 2,
    "name": "Juan García",
    "phones": []
  }
}
```

After a successful `update_contact` operation, return the explicit confirmation `result.type: "success"`, without repeating the submitted contact attributes.

```json
{
  "type": "response",
  "operation": "update_contact",
  "result": {
    "type": "success"
  }
}
```

**Contact deletion:** `delete_contact` requires only `params.id`, identifying an existing contact belonging to the authenticated account. Deleting the contact also deletes its associated email addresses and telephone numbers through the cascading relationships defined in RTDS012 and RTDS013.

```json
{
  "type": "request",
  "operation": "delete_contact",
  "params": {
    "id": 2
  }
}
```

After successful contact deletion, return the explicit confirmation `result.type: "success"`.

```json
{
  "type": "response",
  "operation": "delete_contact",
  "result": {
    "type": "success"
  }
}
```

**Contact error codes:** Use the standard operation-error envelope in RTCA027–RTCA029 with these codes:

| Code | Meaning |
| --- | --- |
| `contact-not-found` | The contact does not exist or does not belong to the authenticated account. |
| `invalid-contact` | Invalid creation or update parameters. |
| `contact-name-already-exists` | Creation or update would assign a name already belonging to another contact in the same account, using case-insensitive comparison. |

For `invalid-contact`, include the rejected fields and their individual reasons in `result.data`, reusing `invalid-type` and `invalid-value`. Do not disclose whether an inaccessible contact belongs to another account. Import and export errors are defined with their respective contracts.

**Contact import request:** `import_contacts` receives the Base64-encoded contents of the vCard file in `params.content`, following the inline file-transfer approach used in RTCD007. The filename is not required; process the supplied content directly without storing the uploaded file.

```json
{
  "type": "request",
  "operation": "import_contacts",
  "params": {
    "content": "QkVHSU46VkNBUkQ..."
  }
}
```

**Contact import response:** Return the number of newly created contacts in `result.data.created`, an array in `result.data.merged` identifying each merged contact by `id` and `name`, and an array in `result.data.skipped` containing the original `name`, original `emails`, and the rejection `code` for each skipped contact. Use `null` for an absent name and an empty array when there are no email addresses. Use `missing-name` when the required name is absent and `missing-email` when the imported contact has no valid email address. The client can derive the merged and skipped counts from the lengths of their arrays and inform the user of the affected contacts. Include all three result fields, using empty arrays when appropriate.

```json
{
  "type": "response",
  "operation": "import_contacts",
  "result": {
    "type": "success",
    "data": {
      "created": 25,
      "merged": [
        {
          "id": 12,
          "name": "Juan García"
        }
      ],
      "skipped": [
        {
          "name": "Pedro López",
          "emails": [],
          "code": "missing-email"
        },
        {
          "name": null,
          "emails": [
            "ana@example.com"
          ],
          "code": "missing-name"
        }
      ]
    }
  }
}
```

**Contact import errors:** If the supplied content is not valid Base64, return `invalid-base64`. If the decoded content is not a processable vCard file, return `invalid-vcard`. Both errors use the standard operation-error envelope without `data`. Individual invalid contacts in a valid file are reported in `result.data.skipped` instead. When all contacts are skipped, return the successful processing result with `created: 0`, `merged: []`, and the corresponding skipped entries.

```json
{
  "type": "response",
  "operation": "import_contacts",
  "result": {
    "type": "error",
    "code": "invalid-vcard"
  }
}
```

**Contact export request:** `export_contacts` requires no parameters. Export the complete address book of the authenticated account in vCard format, including all stored contact information.

```json
{
  "type": "request",
  "operation": "export_contacts"
}
```

**Contact export response:** Return the Base64-encoded contents of the generated vCard file in `result.data.content`. The frontend decodes the content, assigns the `.vcf` filename, and manages the file download.

```json
{
  "type": "response",
  "operation": "export_contacts",
  "result": {
    "type": "success",
    "data": {
      "content": "QkVHSU46VkNBUkQ..."
    }
  }
}
```

**Contact export errors:** If the backend cannot generate the vCard file, return `contacts-export-failed` in the standard operation-error envelope without `data`. Retain technical diagnostics in backend logs.

```json
{
  "type": "response",
  "operation": "export_contacts",
  "result": {
    "type": "error",
    "code": "contacts-export-failed"
  }
}
```

### Trusted senders and preferences schema

#### RTDS015 — Trusted senders table

The `trusted_senders` table must contain:

- `id`: internal primary key.
- `account_id`: owning account.
- `email`: the authorized sender's exact email address.

The database must prevent duplicate addresses **within the same account**, using consistent email-address normalization/comparison that does not distinguish duplicates solely by letter case.

A trusted-sender record must apply to an individual address, **not to a domain wildcard**. It must not be interpreted as a guarantee that an incoming message genuinely originated from that address; the reading and security requirements will govern sender verification and safe remote-content loading.

**Trusted-sender WebSocket operations:** Expose the following authenticated, account-scoped operations using RTCA027:

| Operation | Responsibility |
| --- | --- |
| `get_trusted_senders` | Retrieve the authorized sender addresses belonging to the authenticated account. |
| `add_trusted_sender` | Add an authorized sender address. |
| `delete_trusted_sender` | Remove an authorized sender address. |

Do not introduce a separate update operation, since the email address is the only editable data in each trusted-sender record.

**Trusted-sender retrieval:** `get_trusted_senders` requires no parameters and returns the complete array of trusted-sender records belonging to the authenticated account directly in `result.data`. Each element contains the record's `id`, `email`, and `contact_names`. The `contact_names` array contains the names of all contacts in the authenticated account's address book whose email addresses match the trusted sender's email address. Resolve these names from the current contact data at retrieval time, without duplicating them in `trusted_senders`. Multiple contacts may share the same email address. Return `contact_names: []` when no contacts match, and an empty `result.data` array when no addresses are authorized.

```json
{
  "type": "response",
  "operation": "get_trusted_senders",
  "result": {
    "type": "success",
    "data": [
      {
        "id": 1,
        "email": "info@example.com",
        "contact_names": [
          "Juan García"
        ]
      },
      {
        "id": 2,
        "email": "contacto@example.org",
        "contact_names": []
      }
    ]
  }
}
```

**Trusted-sender addition request:** `add_trusted_sender` requires only `params.email`. Validate that it is a valid individual email address, rejecting domain-only values and wildcard authorizations under RFDS017 and RTDS015.

```json
{
  "type": "request",
  "operation": "add_trusted_sender",
  "params": {
    "email": "info@example.com"
  }
}
```

**Trusted-sender addition response:** After successful addition, return the explicit confirmation `result.type: "success"` and the generated trusted-sender identifier in `result.data.id`.

```json
{
  "type": "response",
  "operation": "add_trusted_sender",
  "result": {
    "type": "success",
    "data": {
      "id": 2
    }
  }
}
```

**Trusted-sender deletion request:** `delete_trusted_sender` requires only `params.id`, identifying an existing trusted-sender record. Before deleting it, the backend must verify that the record belongs to the authenticated account.

```json
{
  "type": "request",
  "operation": "delete_trusted_sender",
  "params": {
    "id": 2
  }
}
```

**Trusted-sender deletion response:** After successful deletion, return the explicit confirmation `result.type: "success"`.

```json
{
  "type": "response",
  "operation": "delete_trusted_sender",
  "result": {
    "type": "success"
  }
}
```

**Trusted-sender error codes:** Use the standard operation-error envelope in RTCA027–RTCA029 without `data`, with the following codes:

| Code | Meaning |
| --- | --- |
| `invalid-email` | The supplied email address is invalid. |
| `trusted-sender-already-exists` | The email address is already authorized for the authenticated account. |
| `trusted-sender-not-found` | The record does not exist or does not belong to the authenticated account. |

**Related functional requirements:** RFDS015–RFDS018.

#### RTDS016 — Account-wide user preferences table

The `user_preferences` table must contain:

- `account_id`: primary key and foreign key referencing `accounts.id`, with `ON DELETE CASCADE`.
- `preferences`: JSON object containing the account's customized preference overrides.

Store at most one row per account. Validate each supported preference key, type and value before saving it. Store only explicitly customized overrides, not effective defaults or application-specific settings. Generic client-specific preferences are stored separately under RTDS032–RTDS033.

**Related functional requirements:** RFDS019–RFDS021.

#### RTDS017 — Preference overrides and resolution

Only **user-customized account-wide preference overrides** must be stored in `user_preferences`. Generic client-specific preference values have separate persistence rules under RTDS033, RTDS037 and RTDS038.

The effective value must be resolved in this precedence order:

1. Override in `user_preferences`.
2. Administrator default from `config.toml`.
3. Application default from `config.default.toml`.

Resetting a preference must remove its override key from the stored JSON object. New application defaults or administrator changes must take effect for accounts without corresponding overrides, without populating stored default values.

The TOML configuration merge and environment overrides remain governed by [RTCA004–RTCA008](./core-architecture.md).

**Related functional requirements:** RFDS019–RFDS022.

#### RTDS018 — Last-write-wins updates and notifications

Account data modifications, including both kinds of preference, must follow the **last write committed by the backend wins** policy.

The backend must not introduce edit locks, conflict-version checks, or conflict-resolution dialogs for this data.

After a successful transaction commits, the backend must notify authorized sessions through the existing WebSocket mechanism for data subject to synchronization. **Account-wide changes**, except contact and trusted-sender changes, must reach the account's other active sessions; **client-specific preference changes** must reach only the same account-and-client-application sessions, as specified in RTDS039.

Under RFDS023, contact creation, modification, deletion, and import must not generate cross-session synchronization events. Clients retrieve contacts on demand using `get_contacts`, which returns current stored data. Under the same exception, adding and removing trusted senders must not generate cross-session synchronization events. Clients retrieve trusted senders on demand using `get_trusted_senders`, which returns current stored data. The last-write-wins policy remains applicable to contact and trusted-sender modifications.

Notifications must not be emitted as successful updates before the underlying transaction has committed.

**Related functional requirements:** RFDS023, RFDS024, RFDS030.

### Schema versioning and migrations

#### RTDS019 — Versioned schema migrations

Every database schema change must be represented by an **ordered, versioned migration**, and the database must persist which migrations have been applied.

The backend must determine the current schema version and the pending migrations before performing application operations.

#### RTDS020 — Automatic startup migrations

On startup, the backend must check the database schema version and apply any required migrations **before accepting client connections**.

Migrations must execute in order and use transactions wherever technically possible. A migration must be recorded as applied only after its required changes have completed successfully.

#### RTDS021 — Mandatory pre-migration backup

**Before making any schema changes**, the backend must create a complete, consistent backup of the existing SQLite database.

Migration must not proceed unless the backup completes successfully. The backup must be identifiable as the state immediately preceding the attempted migration and available for recovery.

An unsuccessful pre-migration backup must be logged at `ERROR` level and must prevent startup.

#### RTDS022 — Migration failure and database recovery

If any migration fails, the backend must stop applying migrations, log an actionable `ERROR`, and **must not serve client requests using the failed or potentially incompatible schema**.

Changes made within a transaction must be rolled back when possible. The agreed recovery objective is to restore the **pre-migration database backup** and resume using the previous compatible Postela version.

The system must never attempt to start the updated executable against a restored schema that it requires to have been migrated.

#### RTDS023 — Application-version rollback dependency

A complete automatic rollback after a failed migration must restore **both**:

1. The pre-migration SQLite database.
2. The previous compatible Postela executable/release.

Automatic restoration and restart are permitted **only if the deployment/update mechanism can safely recover that previous release and coordinate the restoration**.

Until a compatible update and rollback mechanism is defined and implemented, a failed migration must leave Postela stopped with clear recovery information rather than claiming that an executable downgrade has occurred.

The release-retention and executable-rollback mechanism will be specified as part of the future update/deployment requirements, not invented within the database layer.

#### RTDS024 — Unsupported schema versions and downgrade policy

If the database schema is newer than the schema supported by the running Postela executable, the backend must refuse to start and report the incompatibility.

**Automatic reverse migrations are not required.** Recovery to the previous version is based on restoring the pre-migration backup together with a compatible application release, not on applying ad hoc reverse-schema transformations.

### Scheduled backups and retention

#### RTDS025 — Configurable automatic backup scheduling

Postela must support **scheduled automatic SQLite backups**.

Their frequency, automatic-backup directory, separate pre-migration backup directory, and maximum retained automatic-backup count must be configurable using the existing layered TOML configuration system (`config.default.toml` and optional `config.toml` overrides).

Use the following administrative TOML defaults:

```toml
[database.backup]
automatic_directory = "backups/automatic"
pre_migration_directory = "backups/pre-migration"
interval_hours = 24
max_backups = 7
```

Create a scheduled backup every 24 hours by default and retain seven valid completed automatic backups. Store automatic and pre-migration backups in their respective independently configurable, distinct directories. Both accept absolute paths; resolve relative paths against the directory containing `config.default.toml`, as for the database path in `RTDS030`. `interval_hours` and `max_backups` apply exclusively to automatic backups. The former `directory` key is obsolete and ignored under RTCA007.

The backup scheduler must be managed by Postela itself, without requiring an external backup scheduler.

Manual backup commands, a dedicated CLI, and an administrative backup panel are **out of scope for the initial release**.

#### RTDS026 — WAL-safe consistent backups

Both scheduled and pre-migration backups must use **SQLite's backup API or an equivalently supported consistent SQLite backup mechanism** that correctly handles WAL mode and concurrent database activity.

Copying only the main `.sqlite` database file while WAL is active is not an acceptable backup procedure.

A backup must be considered valid only after the consistent backup operation has completed successfully.

#### RTDS027 — Backup retention and failure safety

Postela must enforce the configured maximum number of retained completed automatic backups and remove older automatic backups according to the retention policy. Pre-migration backups are excluded from automatic retention and have no count or age limit.

**A failed or incomplete backup must never cause an existing valid backup to be deleted.**

A pre-migration backup must remain available throughout an active migration or after a failed or interrupted migration. Delete the exact backup created for a migration batch only after all pending migrations have completed successfully and their changes have committed. Failed or interrupted migrations must retain their recovery copies across restarts. Automatic retention must never remove pre-migration backups, and no unrelated recovery copy may be deleted as a consequence of a successful migration. A cleanup failure must be logged without treating committed migrations as rolled back.

Use UTC timestamps in the completed backup names: `postela-backup-YYYYMMDDTHHMMSSZ.sqlite` for scheduled backups and `postela-pre-migration-YYYYMMDDTHHMMSSZ.sqlite` for pre-migration backups. Never overwrite an existing backup.

#### RTDS028 — Backup failure handling

A **scheduled backup failure** must be logged at `ERROR` level, but must not interrupt active sessions, mail operations, or the running Postela service.

A **pre-migration backup failure** must be logged at `ERROR` level, prevent the migration, and abort service startup.

A failed backup attempt must preserve previously valid backups.

#### RTDS029 — Restoration policy

Outside the conditional automatic migration-failure recovery described in RTDS022–RTDS023, Postela must **not automatically replace a running database with an older backup**.

The administrator must be able to restore a valid backup through a documented procedure performed while Postela is stopped.

The initial release does not require a restoration CLI or administrative user interface.

### Storage location and permissions

#### RTDS030 — Configurable persistent database location

The SQLite database file must be stored at a path configurable through TOML, inside or associated with a dedicated persistent-data directory **separate from the application code and executable**.

Deploying or updating Postela must not overwrite, reset, or delete this persistent-data directory.

Use the following administrative TOML default:

```toml
[database]
path = "data/postela.sqlite"
```

Accept absolute paths and resolve relative paths against the directory containing `config.default.toml`, not the process working directory. The `path` setting specifies both the database filename and its location; no separate data-directory setting is required. Exclude the default `data` directory from version control and preserve persistent data across updates.

#### RTDS031 — Database and backup file protection

The SQLite database, its `-wal` and `-shm` auxiliary files, and their containing data directory must have filesystem access limited to the operating-system identity running Postela, subject to the access needed for intended administration and recovery.

Both backup directories must be independently configurable and protected against unauthorized access.

Data and backup paths must not expose persistent files as publicly served application resources.

### Registered applications and generic client preferences

#### RTDS032 — Application-specific preference ownership

Store application-specific preferences directly in `client_preferences` under RTDS033, with one row per account and application that has saved preferences. Do not maintain a separate `account_clients` registration table. An application is counted toward the configured application limit only when its preference row exists. Authentication and preference reads must not create such rows. The `client_id` is an application identifier, **not an authentication credential or separate authorization boundary**.

**Related functional requirements:** RFDS025–RFDS026, RFDS032–RFDS034.

#### RTDS033 — Generic client preferences table

The `client_preferences` table must contain:

- `account_id`: foreign key referencing `accounts.id`, with `ON DELETE CASCADE`.
- `client_id`: stable client application identifier.
- `preferences`: JSON object preserving the original JSON types of application-defined preference values.
- `last_login_at`: backend-managed timestamp initialized when the preference row is first successfully saved and subsequently updated on successful logins, governed by RTDS037.

The composite primary key is (`account_id`, `client_id`). Store one row per combination. The `last_login_at` column is backend-managed metadata, not an application-defined key or part of the preferences returned to clients. No preference name or application-specific schema is reserved by Postela. Language, theme and other frontend settings are ordinary examples, not specially handled fields.

The backend must never use account-wide fallback rules or TOML defaults to synthesize missing client preferences.

**Related functional requirements:** RFDS025, RFDS027–RFDS029, RFDS033.

#### RTDS034 — TOML-configured resource limits

The initial backend configuration must define these defaults, individually overridable through the layered TOML configuration system:

- Maximum **20** registered client applications per mail account.
- Maximum **200** preferences per client application and account, applying the same limit to stored keys and entries submitted in one `set_client_preferences` operation.
- Maximum preference-key length of **128 Unicode characters**.
- Maximum serialized JSON value size of **65,536 bytes (64 KiB)**.
- Application inactivity retention of **30 days** since the most recent successful login.

Use the following administrative TOML defaults:

```toml
[client_preferences]
max_clients_per_account = 20
max_preferences_per_client = 200
max_key_chars = 128
max_value_bytes = 65536
inactivity_retention_days = 30
```

These are configurable **limits**, not application-specific preference defaults. The backend must apply them to relevant application registration and explicit preference write operations. These settings retain explicit numeric values; automatic resource sizing does not apply.

The successful HTTPS login response must include the three effective limits relevant to client-side preference validation in the read-only `server_config` object (`RTCA015`): `max_preferences_per_client` (the shared limit for stored keys per account and application and submitted entries per save operation), `client_preferences_max_key_chars` (Unicode character count), and `client_preferences_max_value_bytes` (serialized JSON bytes). Clients may validate before submitting writes, but cannot override these administrative limits; the backend must always enforce them. The maximum registered application count and application inactivity retention remain backend-internal settings and are not included in `server_config`.

**Related functional requirements:** RFDS031–RFDS034.

#### RTDS035 — Preference key and value validation

Preference keys must be nonempty valid UTF-8 strings within the configured maximum character length. Control characters must be rejected, but no mandatory naming convention or prefix may be imposed. Keys must be compared **case-sensitively**.

Values must be valid JSON and may be strings, numbers, booleans, `null`, arrays, or objects. The maximum size must be measured from the serialized JSON value in bytes. Reading and writing values must preserve JSON types without forcing all data into strings or converting arbitrary application-defined structures.

The backend must reject invalid entries with actionable errors, without modifying their existing values. Use `invalid-key` for empty keys or keys containing prohibited characters. Use the per-key error code `preference-key-too-long` when a preference key exceeds the configured character limit, and `preference-value-too-large` when its serialized JSON value exceeds the configured byte limit. It must not enforce application-specific meaning or a frontend preference schema.

**Related functional requirements:** RFDS025, RFDS029, RFDS031.

#### RTDS036 — Application registration and LRU rotation

A successful login or preference read must not create a `client_preferences` row or trigger rotation. During an explicit preference-write operation that will persist a valid preference, update the existing row if present; otherwise, create the account-and-application preference row under the following capacity rules.

When the configured maximum number of registrations has been reached, the backend must select the registered client with the **oldest `last_login_at` that has no valid sessions**. Delete that application's `client_preferences` row and replace it with the new application's row.

The eviction and insertion of the new application's preference row must be performed **atomically in one SQLite transaction**, with proper synchronization of concurrent saves and session changes so the maximum number of application rows cannot be exceeded. A save that persists no preference must not create a registration or evict another application.

Applications with valid sessions, including temporarily disconnected sessions still eligible for reconnection, must not be evicted. If no registration is eligible for removal, reject the `set_client_preferences` operation requiring a new registration with the standard operation-error response and `result.code: "client-limit-reached"`. Do not modify any preferences or invalidate the session; account-wide features remain available. The login is independent of registration capacity.

**Related functional requirements:** RFDS026, RFDS032.

#### RTDS037 — Login timestamp and read-only preference retrieval

For an existing `client_preferences` row, `last_login_at` must be set to the time of each **successfully completed login** for its account and application. WebSocket traffic, preference saves, other authenticated operations, heartbeats, and reconnections of an existing session must not update it. A new preference row is created during the first successful preference save under RTDS036. Do not create a separate registration or retain a separate last-login history for applications without saved preferences. When the row is first successfully saved, initialize `last_login_at` to the current save timestamp. This initial value serves as the initial activity reference without retaining any earlier login history for applications without saved preferences. Subsequent successful logins update it to the actual latest login timestamp for the same (`account_id`, `client_id`); updates to an existing preference row do not change it.

Authentication must not insert or update client-specific preference values. Client applications own their default preference values; Postela persists client preferences only through explicit preference-write operations under RTDS038. Retrieve existing stored client-specific preferences for delivery in the successful HTTPS login response as defined in RTCA015 and RTDS038.

**Related functional requirements:** RFDS026–RFDS028, RFDS031–RFDS033.

#### RTDS038 — Reading and batch-writing preferences

The successful HTTPS login response must provide the existing preferences of the session's registered account-and-client application under `client_preferences` without inventing absent values, as defined in RTCA015. The separate `user_preferences` group contains the effective account-wide preferences resolved under RTDS017 and RTGS002. These response groups correspond to the respective stored preference objects, subject to effective-value resolution for `user_preferences`; persistence and synchronization scopes remain distinct. During login, return `client_preferences: null` only when `client_id` is omitted. For a supplied valid identifier, return the existing stored preferences, or `{}` if there are none. For an unregistered application, return `{}` without creating a registration or attempting rotation. Apply registration capacity and rotation rules only when saving preferences under RTDS036. The backend must provide the following independent authenticated WebSocket operations, using the request and response envelopes in RTCA027:

| Operation | Responsibility |
| --- | --- |
| `get_user_preferences` | Retrieve the effective account-wide preferences under RTDS017 and RTGS002. |
| `set_user_preferences` | Save account-wide preferences under RTDS016–RTDS018. |
| `reset_user_preferences` | Remove selected account-wide preference overrides and restore their effective defaults under RTDS017. |
| `reset_special_folders` | Remove selected special-folder role overrides and resolve their effective assignments under RTGS019. |
| `get_client_preferences` | Retrieve the complete set of stored application-specific preferences. |
| `set_client_preferences` | Save application-specific preferences under the batch-write rules below. |

The user-preference operations are scoped to the authenticated account and do not require `client_id`. The client-preference operations use the identifier bound to the session under RTCA015.

**Successful preference reads:** `get_user_preferences` and `get_client_preferences` require no request parameters and may omit `params` under RTCA027. Return the corresponding preference object directly in `result.data` of the standard response envelope, without a redundant enclosing preference-group field. For user preferences, return effective values; for client preferences, return stored values only, including an empty object when an identified application has no stored preferences.

```json
{
  "type": "response",
  "operation": "get_user_preferences",
  "result": {
    "type": "success",
    "data": {
      "page_size": 50,
      "thread_view": true
    }
  }
}
```

```json
{
  "type": "response",
  "operation": "get_client_preferences",
  "result": {
    "type": "success",
    "data": {
      "theme": "dark",
      "language": "es"
    }
  }
}
```

The examples abbreviate the preference objects.

**Resetting user preferences:** Use the independent `reset_user_preferences` operation with a `params.keys` array of preference identifiers, allowing multiple account-wide preferences to be reset in one request. For preferences with an effective default, remove the selected overrides under RTDS017 rather than assigning `null` to their values. Ignore preferences without a default: do not modify their stored values, include them in the response, or report them as errors or warnings. In particular, `timezone` cannot be reset using this operation (RTGS008). This operation is exclusive to `user_preferences`; no corresponding client-preference reset operation is defined.

```json
{
  "type": "request",
  "operation": "reset_user_preferences",
  "params": {
    "keys": ["page_size", "thread_view"]
  }
}
```

**User-preference reset responses:** Return successfully reset keys and effective values in `result.data.reset`. Use `result.type: "success"` for complete success, or `result.type: "warning"` with code `preferences-partially-reset` and `result.data.failed` containing failed keys and their individual error objects for partial success. If no eligible preference can be reset due to failures, use `result.type: "error"`, code `preferences-not-reset`, and `result.data.failed`. Ignored preferences without defaults do not count as failures and must not appear in these payloads.

```json
{
  "type": "response",
  "operation": "reset_user_preferences",
  "result": {
    "type": "success",
    "data": {
      "reset": {
        "page_size": 50,
        "thread_view": true
      }
    }
  }
}
```

**Preference-write requests:** Both `set_user_preferences` and `set_client_preferences` must receive the preference key-value pairs directly in the request's `params` object, without an additional enclosing preference-group field. Modify only the submitted preferences; retain unrelated stored preferences. For example:

```json
{
  "type": "request",
  "operation": "set_user_preferences",
  "params": {
    "page_size": 100,
    "thread_view": false
  }
}
```

```json
{
  "type": "request",
  "operation": "set_client_preferences",
  "params": {
    "theme": "dark",
    "language": "es"
  }
}
```

One write operation must support creating or updating multiple keys within the stored JSON object, preserving JSON value types. It must independently validate entries and provide per-key results for invalid entries while allowing valid changes to complete. Apply valid changes without replacing unrelated keys; preserve previously stored values for rejected entries, and synchronize read-modify-write transactions to prevent lost updates to unrelated keys.

**Preference-write responses:** Both `set_user_preferences` and `set_client_preferences` follow RTCA027 and RTCA029. When all submitted preferences are saved, return `result.type: "success"` with `result.data.saved` containing successfully saved key-value pairs. When only some are saved, return `result.type: "warning"`, code `preferences-partially-saved`, and `result.data` containing `saved` and `failed` (rejected keys and their individual error objects). When none can be saved due to entry validation failures, return `result.type: "error"`, code `preferences-not-saved`, and `result.data.failed`. Each per-key error has a stable `code` following RTCA029. Use `unknown-preference` for an unrecognized account-wide preference, `invalid-type` for an incorrect value type, and `invalid-value` for a value that violates the preference's validation rules, including invalid special-folder assignments under RTGS018. For client-preference key and size validation, use the codes defined in RTDS035. Do not include a `message` field.

Complete success:

```json
{
  "type": "response",
  "operation": "set_user_preferences",
  "result": {
    "type": "success",
    "data": {
      "saved": {
        "page_size": 100,
        "thread_view": false
      }
    }
  }
}
```

Partial success:

```json
{
  "type": "response",
  "operation": "set_user_preferences",
  "result": {
    "type": "warning",
    "code": "preferences-partially-saved",
    "data": {
      "saved": {
        "thread_view": false
      },
      "failed": {
        "page_size": {
          "code": "invalid-value"
        }
      }
    }
  }
}
```

Complete entry-validation failure:

```json
{
  "type": "response",
  "operation": "set_user_preferences",
  "result": {
    "type": "error",
    "code": "preferences-not-saved",
    "data": {
      "failed": {
        "page_size": {
          "code": "invalid-value"
        },
        "thread_view": {
          "code": "invalid-type"
        }
      }
    }
  }
}
```

The same structures apply to `set_client_preferences`, with its corresponding operation name and application-specific keys.

**Preference persistence errors:** Return the standard operation response with `result.type: "error"` and the applicable code for whole-request SQLite failures:

| Code | Operations | Meaning |
| --- | --- | --- |
| `preferences-read-failed` | `get_user_preferences`, `get_client_preferences` | The requested preferences could not be retrieved. |
| `preferences-write-failed` | `set_user_preferences`, `set_client_preferences`, `reset_user_preferences` | The requested changes could not be persisted. |

Omit `result.data` for both codes. A failed write transaction must not report any uncommitted changes as successful or emit preference-change events for them to other sessions. Preserve the separate per-entry validation contracts and the post-commit event rules under RTDS018 and RTDS039.

For `set_client_preferences`, use the same `[client_preferences].max_preferences_per_client` limit for the number of submitted keys and the number of stored keys per account and application. A request exceeding that limit in submitted keys must be rejected in full with `result.code: "preferences-limit-reached"`. When the stored-key quota has been reached, writes to existing keys may continue within the request limit, while additional keys exceeding the storage limit must be rejected individually with the same code, `preferences-limit-reached`, in the corresponding per-key error object. No separately configurable request-entry limit applies.

All reads and writes must be scoped to the authenticated account and its **session-bound client identifier**. A session with `client_id = null` must not access application-specific preference storage. A request for either `get_client_preferences` or `set_client_preferences` from a session without a bound `client_id` must be rejected with the standard operation-error response and `result.code: "client-id-required"`, without accessing storage, ending the session, or affecting account-wide user-preference operations.

```json
{
  "type": "response",
  "operation": "set_client_preferences",
  "result": {
    "type": "error",
    "code": "client-id-required"
  }
}
```

With a valid session-bound `client_id`, an unregistered application has no stored preferences to read; an explicit preference save may create its registration under RTDS036. Reading and saving account-wide `user_preferences` does not require `client_id`. The public API must not expose deletion of individual client-preference keys.

**Related functional requirements:** RFDS026, RFDS028–RFDS031.

#### RTDS039 — Scoped change notifications

After a successful preference write has committed, the backend must send **one event for the operation's successful changes** to the other active WebSocket sessions matching both the authenticated `account_id` and `client_id`.

It must never notify other client applications, other accounts, or sessions without a client identifier of application-specific changes. Rejected entries must not be reported as successful changes.

Account-wide preference notifications continue to reach the other active authorized sessions of the owning account, regardless of `client_id`, under RTDS018.

**Preference change event contracts:** Send `type: "user_preferences_changed"` for account-wide preference changes and `type: "client_preferences_changed"` for application-specific preference changes. In both cases `data` is a JSON object containing only the successfully changed preference keys and their values, grouped into one event per operation. These are state-change events, not `info`, `warning`, or `error` notifications. Preserve the approved recipient scopes and post-commit delivery rules. For changes to effective special-folder assignments, include the complete effective `special_folders` object with all five roles in `user_preferences_changed.data`, including when the change results from an IMAP event rather than a preference write (RTGS014, RTGS021).

**WebSocket disconnection:** Discard preference-change events that cannot be delivered to a disconnected client, consistently with RTCA034–RTCA035. Do not retain or replay these messages, maintain preference-specific pending-update indicators, or automatically refresh preferences merely because the WebSocket reconnects. Preference recovery after reconnection is the responsibility of the client application; no mandatory retrieval sequence is imposed. The existing context-dependent recovery rules in RTSN017 remain unchanged.

```json
{
  "type": "user_preferences_changed",
  "data": {
    "page_size": 100
  }
}
```

```json
{
  "type": "client_preferences_changed",
  "data": {
    "theme": "dark"
  }
}
```

**Related functional requirements:** RFDS023, RFDS029–RFDS030.

#### RTDS040 — Daily inactivity cleanup

The backend must run a daily internal maintenance task to find `client_preferences` rows whose `last_login_at` is older than the configured inactivity period, initially **30 days**.

Before deleting a registration, the backend must verify that no **valid session** exists for that account-and-client application. An application with a valid session must be retained, even if its last recorded login exceeds the retention period.

Delete the eligible `client_preferences` row, including its stored JSON object and login metadata. A successful deletion must free the application storage slot. The task must not require an external scheduler, public API, administrative panel, or CLI.

**Related functional requirements:** RFDS032–RFDS034.

#### RTDS041 — Storage consistency and race safety

Account deletion, LRU replacement, quota enforcement, batch updates, and inactivity cleanup must preserve database integrity under concurrent sessions.

While `delete_account` is executing, prevent new operations from starting and new logins from completing for the affected account. If deletion succeeds, discard pending operations belonging to the invalidated sessions. If deletion fails, allow the account to continue operating. Concurrent work must not recreate persistent data belonging to the deleted account.

Before starting the deletion transaction, wait for the account's already executing operations (other than the deletion operation itself) to finish within their respective execution timeouts. Do not interrupt ongoing operations merely to delete the account. This must prevent concurrent operations from recreating persistent data after deletion.

Insertion and quota checks must not allow more registered applications or preference keys than the configured maximum. Before rotating or cleaning a registration, the backend must account for valid sessions, not merely whether a WebSocket is currently connected.

Partial errors in a batch must not corrupt previously stored preferences. Notifications must describe only committed changes and must not be emitted before their database transactions complete.

**Related functional requirements:** RFDS024–RFDS034.

## Open implementation details

The following are intentionally not yet fixed:

- Migration naming and metadata format, and the specific mechanism for coordinating versioned releases.
- How the future updater retains and restores the previous compatible executable and safely coordinates restart.

These implementation details must be decided without changing the approved functional behavior, data ownership rules, or migration/backup safety guarantees.
