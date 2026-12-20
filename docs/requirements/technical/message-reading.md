# Message and conversation reading

**Group:** `RTRM`

Part of [Reading and management](./reading-and-management.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTRM008 — Identify and fetch one message safely](#rtrm008--identify-and-fetch-one-message-safely)
- [RTRM009 — Open a conversation from a selected message](#rtrm009--open-a-conversation-from-a-selected-message)

## Technical requirements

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

