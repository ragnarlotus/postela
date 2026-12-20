# Composition and delivery

**Group:** `RTCD`

**Numbering:** `RTCD001`, `RTCD002`, `RTCD003`…

## Contents

- [Composition requests and attachments](#composition-requests-and-attachments)
- [MIME construction and headers](#mime-construction-and-headers)
- [Draft lifecycle and sent-message handling](#draft-lifecycle-and-sent-message-handling)
- [SMTP submission and size limits](#smtp-submission-and-size-limits)
- [Results, validation and implementation boundaries](#results-validation-and-implementation-boundaries)

## Technical requirements

### Composition requests and attachments

#### RTCD001 — Composition and delivery operations

Expose two new WebSocket operations: `send_message` for sending a composed message, whether or not it originates from a saved draft, and `save_draft` for creating or updating a draft. Both are side-effecting operations subject to the existing execution and queue rules in `RTCA030` and `RTCA033`.

Reuse the existing message-reading and message-deletion operations to retrieve and delete drafts. Do not introduce separate operations for replying, replying to all, forwarding, or automatic draft saving. Automatic saving uses the same `save_draft` operation as explicit saving.

#### RTCD002 — Common composition parameters

The `params` objects of `send_message` and `save_draft` share these composition fields:

| Field | Type | Meaning |
| --- | --- | --- |
| `identity_id` | integer | Selected sender identity; when omitted, use the account's default identity. |
| `to` | array | Primary recipients. |
| `cc` | array | Carbon-copy recipients. |
| `bcc` | array | Blind-copy recipients. |
| `subject` | string | Message subject. |
| `text` | string | Plain-text message content. |
| `html` | string | HTML message content. |

Each recipient is an object containing `email` and an optional `name`. Apply the recipient and content requirements defined in `RFCD003` and `RFCD004`, including the distinction between incomplete drafts and messages eligible for sending.

Do not accept a client-supplied `from` field. Derive the sender from the authenticated account and selected identity under `RFCD002`. Attachment parameters, original-message references, and draft identification are defined separately.

#### RTCD003 — Draft identity and destination

Neither `save_draft` nor `send_message` accepts a destination `folder` parameter. For `save_draft`, Postela resolves the effective special `drafts` mailbox through RTGS and validates that it is available and permits storing messages before any draft modification. If no valid destination is available, reject the operation without storing a new draft or removing an existing one. The sent-copy destination for `send_message` follows `RFCD008`. The optional `draft.folder` remains part of the existing draft's physical identity, not a destination override.

Both operations accept an optional `draft` object containing `folder`, `uidvalidity`, and `uid`, identifying an existing draft according to `RFRM062`.

```json
{
  "folder": "Drafts",
  "uidvalidity": 123456,
  "uid": 789
}
```

When `draft` is supplied, `save_draft` replaces the identified draft according to `RFCD007`, while `send_message` removes it only after confirmed SMTP acceptance according to `RFCD009`. When omitted, neither operation modifies an existing draft.

#### RTCD004 — Composition mode and original-message reference

Both `send_message` and `save_draft` require a `mode` string with one of the values `new`, `reply`, or `forward`. Both accept an `original` object containing `folder`, `uidvalidity`, and `uid` to identify the original message. This object is required for newly composed replies and forwards and must not be supplied for `new`. Drafts created by other mail clients may lack the original-message identity under `RFCD020`.

Reply and reply-all use the same `reply` mode because the client determines recipients. These fields are transmitted together with the other composition parameters in a single WebSocket request, not in separate requests.

#### RTCD005 — Attachments and embedded-resource parameters

Both `send_message` and `save_draft` accept optional `attachments` and `inline_resources` arrays. Every element contains `name` (the original filename) and `source` (the file-source object, defined separately). Elements of `inline_resources` additionally contain `cid` to associate the resource with its HTML references. Omit an array when no files of that category are required.

Do not accept a client-supplied `mime_type` as part of these elements. Determine the MIME type in Postela by inspecting the binary content, both for client-supplied files and for parts retrieved from IMAP. Do not rely on filename extensions or previously declared MIME types. Use `application/octet-stream` when the format cannot be identified with sufficient confidence. Preserve the original filename. Content-type identification does not constitute malware detection. The specific detection implementation is defined separately.

#### RTCD006 — Referencing existing IMAP attachments and embedded resources

For both `attachments` and `inline_resources`, an existing IMAP file is identified by the following `source` object:

```json
{
  "name": "documento.pdf",
  "source": {
    "type": "imap",
    "folder": "INBOX",
    "uidvalidity": 123456,
    "uid": 789,
    "section": "2.1"
  }
}
```

Validate the source message's safe IMAP identity and the requested MIME section, retrieve only that section, decode its content, and identify its MIME type according to `RTCD005`. Reuse the applicable retrieval logic of `RTRM008` without changing the source message's read state.

When reading a message for composition, provide attachment metadata without automatically transferring attachment bytes. For embedded resources referenced by its HTML, provide metadata and the resource content to the client so it can render the composed message, consistently with `RTRM008`. Both categories use the same IMAP source reference when saving or sending; retrieve the selected unchanged files directly from IMAP rather than requiring the client to upload them again. If the client modifies an embedded resource, it must supply the modified file as a new client-provided file.

The client-provided file source and transfer mechanism are defined separately.

#### RTCD007 — Transferring client-provided files

Client-provided files must be transmitted as Base64-encoded binary content within the `params` object of the same `send_message` or `save_draft` WebSocket request, using the following attachment element structure:

```json
{
  "name": "documento.pdf",
  "source": {
    "type": "client",
    "content": "JVBERi0xLjQK..."
  }
}
```

The supported `source.type` values are `client` for files supplied by the client and `imap` for existing IMAP MIME parts under `RTCD006`. Both source types are valid in `attachments` and `inline_resources`; the containing array determines the file's role, with `cid` additionally required for embedded resources under `RTCD005`.

Do not introduce separate upload operations, transfer identifiers, or inter-request temporary file storage for this mechanism. Transfer only the selected client-provided files when saving or sending. Account for Base64 expansion and request-processing memory overhead when defining and enforcing size limits.

**Complete `send_message` request contract:** Use the standard WebSocket request envelope with `operation: "send_message"` and the composition parameters defined in RTCD002–RTCD007. The required `mode` is `new`, `reply`, or `forward`. The `identity_id`, `subject`, `text`, `html`, `draft`, `attachments`, and `inline_resources` fields are optional. The `to`, `cc`, and `bcc` arrays are individually optional, but at least one recipient across them is required. The `original` reference is conditional under RTCD004, including the existing compatibility rules for drafts created by other clients. Do not accept `folder` or `from` as composition parameters for this operation. Apply the established defaults and validation under RTCD033; do not introduce additional composition fields.

```json
{
  "type": "request",
  "operation": "send_message",
  "params": {
    "identity_id": 1,
    "mode": "new",
    "to": [
      {
        "name": "Destinatario",
        "email": "recipient@example.com"
      }
    ],
    "subject": "Asunto del mensaje",
    "text": "Contenido del mensaje"
  }
}
```

**Complete `save_draft` request contract:** Use the standard WebSocket request envelope with `operation: "save_draft"` and the same composition parameters as `send_message`, except that no recipients are required. Do not accept a destination `folder` parameter; resolve the effective special `drafts` mailbox on the backend under RTCD003. The optional `draft` object identifies an existing draft to replace, including its physical `folder`, `uidvalidity`, and `uid`. Apply the established composition defaults and validation under RTCD033. Manual and automatic saving use this same operation.

```json
{
  "type": "request",
  "operation": "save_draft",
  "params": {
    "identity_id": 1,
    "mode": "new",
    "subject": "Asunto del borrador",
    "text": "Contenido provisional"
  }
}
```

#### RTCD008 — File validation before saving or sending

Validate all attachments and embedded resources before starting SMTP submission or storing the draft in IMAP. Validate Base64 encoding for `client` sources; availability and safe message and MIME-section identity for `imap` sources; actual decoded binary size against applicable limits; MIME-type identification under `RTCD005` (including its defined fallback); and uniqueness of `cid` identifiers among embedded resources.

Validate all supplied files and collect all detected file failures instead of stopping at the first one. When any file fails validation or retrieval, reject the complete `send_message` or `save_draft` operation with `result.type: "error"`, `result.code: "file-validation-failed"`, and `result.data.files` containing the affected files, with each entry containing `type` (`attachment` for an item in `params.attachments`, or `inline_resource` for an item in `params.inline_resources`), `index` (the zero-based position in the corresponding original request array), and its specific `code`. Do not return the filename or require a separate client-provided identifier; the pair `type` and `index` identifies the affected file even when filenames are duplicated. Do not send or store a message with files omitted as a consequence of a validation or retrieval failure.

The following file-specific codes apply equally to attachments and inline resources:

| Code | Meaning |
| --- | --- |
| `invalid-file-source` | Invalid file source. |
| `invalid-file-content` | Invalid Base64 content. |
| `attachment-not-found` | The requested MIME section does not exist. |
| `attachment-retrieval-failed` | The file could not be retrieved from IMAP. |
| `attachment-too-large` | The file exceeds the applicable per-file limit. |
| `duplicate-cid` | The embedded resource's CID is duplicated. |

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "file-validation-failed",
    "data": {
      "files": [
        {
          "type": "attachment",
          "index": 0,
          "code": "attachment-too-large"
        },
        {
          "type": "inline_resource",
          "index": 2,
          "code": "invalid-file-content"
        },
        {
          "type": "attachment",
          "index": 1,
          "code": "attachment-not-found"
        }
      ]
    }
  }
}
```

### MIME construction and headers

#### RTCD009 — MIME structure construction

Construct the MIME structure according to the actual message content, without unnecessary multipart nesting. Use `text/plain` for plain-text content, `text/html` for HTML content, `multipart/alternative` for both representations, `multipart/related` to group HTML with its embedded resources, and `multipart/mixed` to group the message body with independent attachments.

When all content categories are present, use the following hierarchy:

```text
multipart/mixed
├── multipart/alternative
│   ├── text/plain
│   └── multipart/related
│       ├── text/html
│       └── Embedded resource parts
└── Independent attachment parts
```

Postela generates MIME boundaries and the corresponding headers. Clients are not responsible for constructing the MIME structure. Do not synthesize missing alternative content representations, as specified by `RFCD004`.

#### RTCD010 — MIME content encoding

Encode plain-text and HTML body parts as UTF-8 with `Content-Transfer-Encoding: quoted-printable`. Encode independent attachments and embedded resources using `Content-Transfer-Encoding: base64`.

Use CRLF line endings in the MIME representation and limit encoded lines to 76 characters in accordance with RFC 2045. Preserve the original binary bytes of files through encoding and decoding. The body-transfer encoding must not depend on SMTP `8BITMIME` support. Header encoding and Unicode filename representation are defined separately.

#### RTCD011 — Header and filename encoding

Encode non-ASCII subjects and sender and recipient display names using UTF-8 encoded words in accordance with RFC 2047, and Unicode filenames using UTF-8 MIME parameter encoding in accordance with RFC 2231. Preserve Unicode characters, including emoji, and apply compliant header folding.

Reject CR, LF, and NUL characters in client-supplied values destined for message headers to prevent header injection. Internationalized email addresses and SMTPUTF8 handling are defined separately.

#### RTCD012 — Internationalized email addresses

Support internationalized email addresses. Convert internationalized domain names to their ASCII IDNA representation. Preserve the local part without transliteration or other compatibility-driven modification. When a non-ASCII local part requires SMTPUTF8, verify that the SMTP server advertises `SMTPUTF8` in its EHLO response and use the extension in accordance with RFC 6531. If the required extension is unavailable, reject submission with a specific error rather than modifying the address.

#### RTCD013 — Message header generation

Postela generates `From` from the authenticated account and selected sender identity, `Reply-To` from that identity when configured, `To`, `Cc`, and `Bcc` from the client-supplied recipients subject to `RFCD016`, and `Subject` from the client-supplied subject. Generate `Date` using the backend's current date and time at sending, a globally unique `Message-ID`, `MIME-Version: 1.0`, and `Content-Type` according to the generated MIME structure.

Generate message identifiers and dates in accordance with RFC 5322. The copy stored in `sent` must retain the same `Message-ID` and `Date` as the message submitted through SMTP. Do not allow arbitrary client-supplied headers. Conversation headers are defined separately.

#### RTCD014 — Conversation header generation

Construct reply headers in accordance with RFC 5322, section 3.6.4. Set `In-Reply-To` to the original message's valid `Message-ID`, when available. Construct `References` from the original message's `References` followed by its `Message-ID`, when available. If the original message has no `References`, use its `In-Reply-To` as the preceding reference only when it contains a single valid message identifier. Omit the corresponding header when no valid identifiers are available.

Retrieve only the required original-message headers through targeted IMAP retrieval, validating the message identity and preserving its read state. Respect the forwarding and stored-draft conversation rules in `RFCD011`, `RFCD018`, and `RFCD020`.

### Draft lifecycle and sent-message handling

#### RTCD015 — Draft composition context storage

Store Postela-specific composition metadata in a `Postela-Draft-Context` header on the IMAP draft itself, without additional SQLite persistence. Its value is a Base64-encoded JSON object with the following structure (decoded example):

```json
{
  "identity_id": 1,
  "mode": "reply",
  "original": {
    "folder": "INBOX",
    "uidvalidity": 123456,
    "uid": 789
  }
}
```

Generate this header only when storing drafts. Retrieve and validate its data through `read_message`, respecting the account's sender identities and the composition parameters defined in `RTCD002` and `RTCD004`. Preserve `In-Reply-To` and `References` as separate message headers. Never include `Postela-Draft-Context` in the message transmitted through SMTP or in the copy stored in `sent`. If the header is absent or invalid, apply the compatibility behavior defined in `RFCD020`.

#### RTCD016 — Draft storage and identification

Use IMAP `APPEND` with the `\Draft` flag to store a draft in the effective special `drafts` mailbox resolved and validated under RTCD003. After confirmed storage and identification, a successful `save_draft` response returns `result.type: "success"` and `result.data` containing the newly stored draft's physical identity (`folder`, `uidvalidity`, `uid`), both when creating a draft and when successfully replacing an existing draft. For replacement, successful completion also requires removal of the previous version under RTCD017; failure of that secondary step follows the warning contract. Always return the identity of the newly stored version, not the previous draft's identity. Omit `result.code` on success:

```json
{
  "type": "response",
  "operation": "save_draft",
  "result": {
    "type": "success",
    "data": {
      "folder": "Drafts",
      "uidvalidity": 123456,
      "uid": 790
    }
  }
}
```

Prefer the `APPENDUID` response code under RFC 4315 to obtain the destination UIDVALIDITY and UID. If `APPENDUID` is not returned, search the destination mailbox for the draft's generated `Message-ID`, verifying an exact, unique match and obtaining the mailbox's UIDVALIDITY. Never select an ambiguous match. The client uses the returned identity for subsequent updates, deletion, or sending.

#### RTCD017 — Replacing an existing draft

When `save_draft` includes a `draft` parameter, validate the original draft's folder, UIDVALIDITY, and UID and confirm that it carries the `\Draft` flag. Store the updated version through `APPEND` and obtain and validate its new safe IMAP identity according to `RTCD016` before removing the previous version.

Permanently remove the previous version using the existing targeted deletion mechanism (`UID STORE +FLAGS.SILENT (\Deleted)` followed by `UID EXPUNGE` for the same UID), independently of the `delete_to_trash` preference. Respect the existing UIDPLUS requirement and never substitute an unrestricted `EXPUNGE`.

Return the new draft's identity. If storing the updated version fails, preserve the previous draft. If the updated draft is stored and identified successfully but removing the previous version fails, return `result.type: "warning"`, `result.code: "draft-delete-failed"`, and the newly stored draft's physical identity directly in `result.data` using exactly the same data structure as the successful response under RTCD016. The client must use that new identity for subsequent operations even though removal of the previous version failed.

```json
{
  "type": "response",
  "operation": "save_draft",
  "result": {
    "type": "warning",
    "code": "draft-delete-failed",
    "data": {
      "folder": "Drafts",
      "uidvalidity": 1742638800,
      "uid": 12583
    }
  }
}
```

#### RTCD018 — Storing the sent-message copy

After confirmed SMTP acceptance, resolve the account's effective `sent` folder and, when a valid mapping exists, store the sent-message copy through IMAP `APPEND` with the `\Seen` flag. Preserve the MIME content, `Message-ID`, and `Date` of the transmitted message. Include the `Bcc` header when applicable, according to `RFCD016`, and exclude the internal `Postela-Draft-Context` header.

Retrieving or returning the UID of the sent copy is not required. Affected folder state is synchronized through the existing notification mechanism. If no valid `sent` mapping exists, follow `RFCD008`. If storage fails after confirmed SMTP acceptance, return `result.type: "warning"` with the specific code under RTCA029, preserving confirmed SMTP acceptance, without repeating SMTP submission.

#### RTCD019 — Removing the draft after successful sending

When `send_message` identifies an existing draft, remove it only after confirmed SMTP acceptance, according to `RFCD009`. Validate its safe IMAP identity and confirm that it carries the `\Draft` flag before modifying it. Reuse the targeted permanent-deletion mechanism defined in `RTCD017`: `UID STORE +FLAGS.SILENT (\Deleted)` and `UID EXPUNGE` for the same UID, independently of the `delete_to_trash` preference.

Draft removal is independent of the outcome of storing the sent copy under `RTCD018`. If removal fails, preserve confirmed SMTP acceptance and return the specific warning in the operation result under RTCA029. Reuse the existing permanent-deletion logic rather than duplicating it.

#### RTCD020 — Updating original-message flags

After confirmed SMTP acceptance, validate the original message's safe IMAP identity and, for `reply`, execute `UID STORE +FLAGS.SILENT (\Answered)` targeting only that message's UID. For `forward`, execute `UID STORE +FLAGS.SILENT ($Forwarded)` only if the selected mailbox's `PERMANENTFLAGS` includes `$Forwarded` or permits new keywords through `\*`. If the keyword is unsupported, omit its update. The `new` mode requires no original-message flag update.

Preserve every unrelated flag and keyword. Report any applicable flag-update failure through the specific warning in the operation result under RTCA029, respecting `RFCD010`, `RFCD011`, `RFCD018`, and `RFCD020`. Original-message flag updates are independent of sent-copy storage and draft removal.

### SMTP submission and size limits

#### RTCD021 — SMTP connections

Establish an on-demand SMTP connection for each `send_message` operation using the administrator-configured server, port, and encryption mode. Support implicit TLS and mandatory STARTTLS in accordance with RFC 8314. Validate the server's TLS certificate and never fall back to an unencrypted connection if TLS negotiation fails.

Authenticate using the session credentials held exclusively in backend memory under `RTCA012`. Close the SMTP connection when the operation finishes, regardless of its outcome. Do not maintain persistent SMTP connections. Connection and operation timeout values and the concrete SMTP library are defined separately.

#### RTCD022 — SMTP submission transaction

Follow RFC 5321 and the partial-recipient acceptance policy defined in `RFCD013`. Use `MAIL FROM` to establish the envelope sender from the authenticated account, and `RCPT TO` for every recipient in `to`, `cc`, and `bcc`. Check all recipients while the connection remains operational so that detected rejections can be reported together.

After checking recipients, transmit the MIME message through `DATA` for the accepted envelope recipients if at least one recipient has been accepted and the transaction remains usable. If all recipients are rejected, cancel the transaction with `RSET` when the connection remains usable, without transmitting the message content. Use `QUIT` to finish the connection when operational.

Consider submission successful only after receipt of the final `250` response completing `DATA`, not merely after individual recipient acceptance.

#### RTCD023 — Determining the SMTP submission outcome

Distinguish confirmed acceptance, confirmed failure, and uncertain submission under `RFCD014`. A final `250` response completing `DATA` confirms acceptance. An explicit SMTP rejection (`4xx` or `5xx`) of the submission, or a connection loss before the message could have been completely transmitted, constitutes failure. If a disconnection or timeout occurs when the SMTP server might have received the terminating sequence of `DATA` but its final response has not been received, treat the submission outcome as uncertain and return `result.type: "error"` with `result.code: "smtp-delivery-uncertain"`, following `RTCD026`.

A failure after confirmed acceptance, including failure of `QUIT`, must not change the successful submission outcome. Never automatically retry SMTP submission. Apply post-submission operations only after confirmed acceptance, as specified by `RFCD014` and `RTCD018`–`RTCD020`.

#### RTCD024 — Message size calculation and enforcement

Measure each attachment and embedded resource by the size in bytes of its decoded original binary content, excluding Base64 encoding overhead. Measure the complete outgoing message by the size in bytes of its generated MIME representation, including headers, boundaries, transfer-encoded content, and CRLF sequences, but excluding the SMTP DATA terminator and additional dot-stuffing bytes, in accordance with RFC 1870.

For SMTP submission, inspect the `SIZE` extension advertised in the EHLO response. Apply the lower of the administrative message-size limit and the advertised SMTP maximum, when a maximum is provided. Reject messages exceeding the effective limit before issuing `MAIL FROM`. When the server supports `SIZE`, include the calculated message size in the `MAIL FROM` parameter.

For draft storage, apply Postela's administrative per-file and complete-message limits without consulting SMTP.

**Complete-message size errors:** For both `send_message` and `save_draft`, return `result.type: "error"` and `result.code: "message-too-large"` when the complete generated MIME message exceeds Postela's effective administrative `max_message_size`. Omit `result.data`: the client already receives the effective administrative limit in the login `server_config` under RTCD025. For `send_message`, use `smtp-message-too-large` when the SMTP server's own size limit is exceeded, whether detected through its advertised SIZE maximum or through its rejection of the message. Include `result.data.smtp_code` only when the numeric SMTP response code is available, under RTCD034. Keep these complete-message errors distinct from per-file `attachment-too-large` under RTCD008.

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "message-too-large"
  }
}
```

#### RTCD025 — Administrative composition limits

Define the following administrator-controlled TOML configuration keys, expressed in bytes:

```toml
[composition]
max_attachment_size = "auto"
max_message_size = "auto"
```

Both limits default to `"auto"`; explicit numeric overrides are expressed in bytes. Apply the established layered administrative configuration and enforce the limits under `RTCD024`.

Both settings use the TOML string `"auto"` for automatic sizing under `RTCA007`. Resolve automatic values at startup as concrete byte limits, respecting the available resource budget. The effective numeric values, not the literal `auto` string, are used for enforcement, the derived WebSocket transport limit under `RTCD029`, and the login `server_config`. The previously approved SMTP server limit remains independently applicable.

Expose the effective administrative values as `max_attachment_size` and `max_message_size` within `server_config` in the successful HTTPS login response. These values are read-only service limits, not account or client preferences. The backend remains authoritative for validation and enforcement.

### Results, validation and implementation boundaries

#### RTCD026 — SMTP submission result response

Every `send_message` response uses RTCA027–RTCA029: `result.type: "success"` confirms SMTP acceptance for all recipients and completion of applicable secondary steps; `result.type: "warning"` confirms SMTP acceptance for at least one recipient with recipient rejections and/or recoverable secondary failures; `result.type: "error"` indicates request-processing failure, SMTP rejection/failure, or uncertain SMTP acceptance. Use the existing specific codes for each condition, including `smtp-delivery-uncertain` for uncertain acceptance. Return original numeric SMTP response codes and other structured error context in `result.data` when available. Do not expose raw server diagnostics or localized text. No root error object or redundant sent boolean is needed.

A successful `send_message` response contains only `result.type: "success"` in its result object, omitting `result.code` and `result.data`. It confirms SMTP acceptance for all recipients and completion of every applicable secondary operation. Do not return the identity of the sent copy; synchronize affected mailbox state using the existing mechanisms. When no valid Sent mapping exists, the copy is not an applicable secondary operation under RFCD008.

Examples (each is a complete response):

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "success"
  }
}
```

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "smtp-message-too-large",
    "data": {
      "smtp_code": 552
    }
  }
}
```

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "smtp-connection-failed"
  }
}
```

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "smtp-delivery-uncertain"
  }
}
```

Confirmed SMTP acceptance for at least one recipient is represented by success or warning; include applicable post-submission failure codes in the same response under RTCA029. Complete rejection, submission failure or uncertain submission must not trigger the post-submission operations defined in RFCD014. The client must inspect `result.type` and, for errors, `result.code` to distinguish confirmed failure from uncertainty.

#### RTCD027 — Identifying rejected SMTP recipients

Continue checking recipients while the connection remains usable under RTCD022. If some recipients are rejected and submission to the accepted recipients is confirmed by the final successful DATA response, return `result.type: "warning"`, `result.code: "smtp-recipients-rejected"`, and `result.data.rejected_recipients`, containing each detected rejection as an object with `email` and the original numeric `smtp_code`. Use the same structure for recipients in `to`, `cc`, and `bcc`. Include any applicable secondary-operation warning codes in the same `result.code` array under RTCA029.

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "warning",
    "code": "smtp-recipients-rejected",
    "data": {
      "rejected_recipients": [
        {
          "email": "usuario2@example.com",
          "smtp_code": 550
        }
      ]
    }
  }
}
```

If all recipients are rejected, return `result.type: "error"` and `result.code: "smtp-recipients-rejected"`, omitting `result.data` and the rejected-recipient list.

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "smtp-recipients-rejected"
  }
}
```

If submission through DATA fails or its acceptance is uncertain, use the applicable error contract under RTCD023 and RTCD034; do not report confirmed partial success or include `rejected_recipients`. SMTP acceptance is not a guarantee of eventual delivery. Preserve the existing post-submission and no-automatic-retry rules.

#### RTCD028 — Draft storage errors and unavailable draft identity

Use the standard `save_draft` response envelope with `result.type: "error"` and the applicable code:

| Code | Meaning |
| --- | --- |
| `drafts-unavailable` | No valid effective special drafts mailbox is available under RTCD003. |
| `draft-save-failed` | Draft storage has failed. |
| `draft-save-uncertain` | APPEND may have stored the draft but its success cannot be confirmed. |
| `draft-identity-unavailable` | Storage is confirmed but the new draft's safe IMAP identity cannot be recovered unambiguously under RTCD016. |

Omit `result.data` for all four codes.

```json
{
  "type": "response",
  "operation": "save_draft",
  "result": {
    "type": "error",
    "code": "draft-save-uncertain"
  }
}
```

In all four cases, preserve the previous draft when replacing an existing one and do not automatically repeat storage. In particular, never repeat an uncertain APPEND or one whose stored draft identity could not be established, avoiding duplicate drafts. None of these outcomes provides the identity required for a successful `save_draft` result. The client decides how to handle the reported circumstance.

#### RTCD029 — Protection against oversized WebSocket requests

Derive the maximum incoming WebSocket message size in bytes from the effective administrative `max_message_size` defined in `RTCD025`, using `ceil(max_message_size * 1.25)`. For example, with an effective 50 MiB MIME-message limit, the resulting transport limit is 62.5 MiB. Do not introduce an additional TOML setting for this limit.

Enforce the incoming WebSocket message-size limit before JSON deserialization. The 25% margin accommodates JSON structure, metadata, and escaping; Base64 attachment overhead is already accounted for by the MIME-message size limit. This margin is a pragmatic transport bound, not a guarantee that every possible JSON representation of an otherwise valid MIME message fits. Validate it during performance testing.

If an incoming WebSocket message exceeds this transport limit, reject it without processing or deserializing its contents and close the connection with the standard WebSocket close code `1009` (Message Too Big). Do not send a JSON operation response, since the operation has not been identified. Do not invalidate the authenticated session solely because of this rejection. The frontend informs the user and follows the existing WebSocket reconnection policy under RTSN014–RTSN015, without automatically resending the rejected request. No additional application-defined close code is required.

Check client-provided file sizes before admitting composition requests to the operation queue, and validate retrieved IMAP files and the complete generated MIME message under `RTCD008` and `RTCD024` before storage or submission. Release operation resources when processing ends, regardless of outcome.

#### RTCD030 — Identifying embedded resources in message-reading responses

Extend `read_message` under `RTRM008` to return `inline_resources` metadata using the `name`, `cid`, and IMAP `source` structure defined in `RTCD005` and `RTCD006`. When a validated inline image's `cid:` reference is replaced with a `data:` URL for display, retain its original Content-ID in a backend-generated `data-postela-cid` attribute on the corresponding image. Do not trust preexisting attributes with that name in received HTML.

Do not duplicate the image bytes in the resource metadata because they are already present in the returned HTML. The client can reconstruct the `cid:` references when composing, saving, or sending a message and reference the unchanged MIME parts directly from IMAP instead of uploading them again. Preserve the existing HTML sanitization and passive-image validation rules of `RTRM008`.

#### RTCD031 — Recovering draft composition context

When `read_message` retrieves a message carrying the `\Draft` flag, include a `composition` object in its `result.data` containing the recovered composition context from `Postela-Draft-Context` under `RTCD015`:

```json
{
  "composition": {
    "identity_id": 1,
    "mode": "reply",
    "original": {
      "folder": "INBOX",
      "uidvalidity": 123456,
      "uid": 789
    }
  }
}
```

Apply the compatibility behavior of `RFCD020` when the draft was created by another client or its Postela metadata is absent or invalid. Do not invent an original-message identity. Omit the `composition` object when the retrieved message does not carry the `\Draft` flag.

#### RTCD032 — Preserving conversation headers from existing drafts

When `send_message` or `save_draft` includes a `draft` parameter, retrieve the existing draft's `In-Reply-To` and `References` headers directly, after validating its safe IMAP identity. Preserve its valid conversation identifiers without querying the original message again to reconstruct these headers. This applies equally to drafts created by other mail clients and to drafts whose original message is no longer available, under `RFCD018` and `RFCD020`.

The client need not supply these headers. Original-message flag updates after confirmed SMTP acceptance remain subject to `RTCD020`.

#### RTCD033 — Validating composition parameters

For both `send_message` and `save_draft`, treat omitted `to`, `cc`, and `bcc` as empty arrays, and omitted `subject`, `text`, and `html` as empty strings. When `identity_id` is supplied, validate that the identity belongs to the authenticated account. When `draft` is supplied, validate its safe IMAP identity and `\\Draft` flag before initiating SMTP submission or draft storage. Validate all supplied email addresses, including when saving a draft.

Require at least one recipient across `to`, `cc`, and `bcc` only for `send_message`. Report parameter-validation failures with `result.type: "error"` and their specific code; SMTP submission has not been attempted.

**Composition parameter-validation error codes:** For both `send_message` and `save_draft`, validate composition parameters before processing files, constructing MIME content, submitting SMTP messages, or storing drafts. Use the standard response envelope with `result.type: "error"` and the applicable code:

| Code | Meaning |
| --- | --- |
| `sender-identity-not-found` | The selected sender identity does not exist or does not belong to the authenticated account. |
| `invalid-composition-mode` | The composition mode is invalid. |
| `recipients-required` | No recipient was supplied in any recipient category; applies only to `send_message`. |
| `invalid-email` | One or more supplied recipient email addresses are invalid. |
| `invalid-header-value` | A supplied header value contains prohibited characters under RTCD011. |
| `original-message-required` | The required original-message reference is missing under RTCD004, including its established compatibility exceptions. |

For `invalid-email`, include `result.data.emails`, an array containing the invalid recipient email addresses. The other listed codes require no additional data. Preserve the general result-code representation under RTCA027–RTCA029. File-validation and physical IMAP identity errors follow their separate contracts.

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "invalid-email",
    "data": {
      "emails": ["invalid-address"]
    }
  }
}
```

**Composition message-identity errors:** When validation of the `draft` or `original` reference is required for `send_message` or `save_draft`, reuse the following error codes:

| Code | Meaning |
| --- | --- |
| `folder-not-found` | The referenced mailbox does not exist. |
| `folder-not-selectable` | The referenced mailbox cannot be selected. |
| `uidvalidity-mismatch` | The supplied UIDVALIDITY does not match the mailbox. |
| `message-not-found` | The referenced message does not exist. |
| `message-not-draft` | The message referenced by `draft` does not carry the IMAP Draft flag. |

Return `result.type: "error"` and the applicable code, omitting `result.data` for these errors. Preserve the existing draft compatibility behavior under RTCD032 and RFCD018–RFCD020: an unavailable original message does not prevent sending an existing draft; applicable original-message flag failures after confirmed SMTP acceptance remain secondary warnings under RTCD020.

```json
{
  "type": "response",
  "operation": "send_message",
  "result": {
    "type": "error",
    "code": "message-not-found"
  }
}
```

#### RTCD034 — SMTP submission outcome codes

Use the following stable `result.code` values for SMTP submission outcomes under `RTCD026`:

| Code | Meaning |
| --- | --- |
| `smtp-connection-failed` | Communication failure with the SMTP server. |
| `smtp-tls-failed` | TLS negotiation or certificate validation failure. |
| `smtp-authentication-failed` | SMTP authentication failure. |
| `smtp-sender-rejected` | SMTP server rejected the envelope sender. |
| `smtp-recipients-rejected` | One or more recipients were rejected. |
| `smtp-message-too-large` | The message exceeds the server's permitted size. |
| `smtp-message-rejected` | The SMTP server rejected the message for another reason. |
| `smtp-utf8-unsupported` | The server does not support SMTPUTF8 when required. |
| `smtp-delivery-uncertain` | SMTP acceptance cannot be confirmed. |

For `send_message`, use the standard response envelope with `result.type: "error"` and the applicable SMTP outcome code above, including `smtp-delivery-uncertain` when acceptance is uncertain, except that `smtp-recipients-rejected` uses `result.type: "warning"` when SMTP submission to the accepted recipients is confirmed under RTCD027. For all these codes except `smtp-recipients-rejected`, include the original numeric SMTP response code in `result.data.smtp_code` when available; omit `result.data` when no numeric response or other established contextual fields are available. Recipient rejections follow RTCD027 instead: include the per-recipient structure only for confirmed partial submission; omit `result.data` when all recipients are rejected. Apply the outcome classification in RTCD023 before selecting the failure code. The complete response examples in RTCD026 illustrate this contract.

#### RTCD035 — Composition and delivery warning codes

Use the following stable warning codes for secondary operations whose failure does not invalidate the successful primary result:

| Code | Meaning |
| --- | --- |
| `sent-copy-save-failed` | The sent-message copy could not be stored. |
| `draft-delete-failed` | The previous draft could not be removed after successful draft replacement or SMTP submission. |
| `original-answered-update-failed` | The original message could not be marked as answered. |
| `original-forwarded-update-failed` | The original message could not be marked as forwarded. |

Follow RTCA029: return `result.type: "warning"` with the specific code as a string when a single secondary operation fails, or an array of all applicable codes in `result.code` when several fail. No warning code is primary. Reserve `result.data` for the established operation results and applicable documented context, not additional warning codes. Do not send standalone notifications for these operation outcomes. Apply these codes to RTCD017–RTCD020. For `send_message`, a warning confirms SMTP acceptance; do not retry SMTP submission because of secondary failures.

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

#### RTCD036 — Implementation-stage decisions and requirements completion

Defer selection of the concrete SMTP library, MIME message construction library, and binary-content MIME detection mechanism to the implementation phase. Evaluate candidates against the approved requirements and avoid unnecessary dependencies. Define administrator-configurable SMTP timeouts and their default values using implementation and testing evidence.

These deferred decisions must respect the approved functional behavior and frontend/backend communication contracts. RTCD001–RTCD036 are complete for the approved technical requirements scope; this does not imply implementation completion.
