# Composition and delivery

**Group:** `RFCD`

**Numbering:** `RFCD001`, `RFCD002`, `RFCD003`…

## Functional requirements

#### RFCD001 — Supported message composition modes

Postela must provide the operations and message data necessary for an authenticated client to compose a new message, reply to the sender of an existing message, reply to all relevant recipients of an existing message, or forward an existing message.

Composition and delivery are separate responsibilities. Preparing a message must not itself send it. Postela must not prescribe the client application's editor or user interface.

#### RFCD002 — Sender identity selection

Every outgoing message must use a sender identity belonging to the authenticated account, as defined in `RFDS006`–`RFDS008`. Use the account's default identity when no other identity is specified. Postela must validate the selected identity and obtain the sender display name and optional `Reply-To` from that identity. The `From` email address must always be the authenticated account's email address, regardless of values supplied by the client.

Make the selected identity's optional signature available to the client for inclusion in the composed message. The client controls its incorporation into the message content.

#### RFCD003 — Message recipients

Postela must support the three recipient categories `to`, `cc`, and `bcc`, each allowing multiple email addresses. Validate recipient addresses and require at least one recipient across the three categories before sending a message. Sending a message with recipients exclusively in `bcc` must be supported.

Draft messages may be saved without recipients.

#### RFCD004 — Message content

Postela must support messages containing plain-text content, HTML content, or both representations. Messages may have an empty subject or empty content.

The client supplies the final message content. Postela must not automatically generate an HTML representation from plain text or a plain-text representation from HTML. MIME construction is defined separately in the technical requirements.

#### RFCD005 — Attachments and embedded resources

Postela must support independent file attachments and embedded resources referenced from the HTML message content through `cid:`, such as images or signature logos.

Postela must handle these files during message composition and delivery without retaining persistent copies outside the mail server. File size limits and transfer mechanisms are defined separately.

#### RFCD006 — Draft message storage and lifecycle

Draft messages must be stored on the IMAP server in the account's effective special `drafts` mailbox, resolved by Postela according to the existing special-folder rules. The client does not specify the destination. Postela must verify that the effective mailbox exists and permits storing the message before saving; if no valid destination is available, reject the save without modifying any existing draft. Postela must allow clients to save, retrieve, update, and delete drafts. The client decides whether to offer draft saving based on the available special-folder mappings and handles any associated user warnings.

Drafts must preserve recipients, subject, message content, selected sender identity, attachments, and embedded resources. Incomplete drafts may be saved without meeting the requirements for sending a message.

Clients may use the same draft-saving operation for manual and automatic saving. Automatic saving is controlled by the client, not by Postela.

Postela must not maintain an additional persistent copy of drafts in SQLite.

#### RFCD007 — Updating an existing draft

When updating an existing draft, the client must identify the original draft by its folder, `UIDVALIDITY`, and UID, using the established safe message identity requirements (`RFRM062`). Postela must replace the original draft with its updated version.

If storing the updated version fails, preserve the original draft. If the updated version is stored successfully but removal of the original fails, report the partial completion using the existing operation-warning contract under `RTCA029`.

#### RFCD008 — Saving a copy of sent messages

After successful acceptance of an outgoing message by the SMTP server, Postela must automatically save a copy in the account's effective `sent` folder. The client does not specify the destination. If no valid `sent` mapping exists, send the message without saving a copy.

If SMTP accepts the message but saving the copy to the configured destination fails, report successful sending together with a specific warning under the existing partial-operation contract (`RTCA029`). Never repeat SMTP submission automatically because saving the copy failed.

Any warning or confirmation presented before sending when no valid `sent` folder is available is the responsibility of the client.

#### RFCD009 — Sending a previously saved draft

When sending a message previously saved as a draft, the client must identify the draft by its folder, `UIDVALIDITY`, and UID. Postela must remove the draft only after the SMTP server has accepted the outgoing message. If sending fails, preserve the draft.

If sending succeeds but removal of the draft fails, report successful sending together with a specific warning under the existing partial-operation contract (`RTCA029`). Draft removal is independent of the outcome of saving the sent-message copy under `RFCD008`.

#### RFCD010 — Identifying the message being replied to

When sending a reply, the client must identify the original message by its folder, `UIDVALIDITY`, and UID. Postela must generate the outgoing `In-Reply-To` and `References` headers using the original message's available threading identifiers, preserving the established conversation relationships.

After the SMTP server accepts the reply, Postela must mark the original message with the IMAP `\Answered` flag. If updating the flag fails, report successful sending together with a specific warning under the existing partial-operation contract (`RTCA029`). Do not treat the flag-update failure as a sending failure.

#### RFCD011 — Identifying the forwarded message

When forwarding a message, the client must identify the original message by its folder, `UIDVALIDITY`, and UID. After the SMTP server accepts the forwarded message, Postela must mark the original message with the `$Forwarded` keyword if the IMAP server supports that keyword.

Do not automatically add `In-Reply-To` or `References` headers solely because a message is forwarded. If updating the supported forwarding keyword fails, report successful sending together with a specific warning under the existing partial-operation contract (`RTCA029`). Do not treat the flag-update failure as a sending failure.

#### RFCD012 — Client-controlled reply and forward composition

The client determines the recipients, subject, and content of replies and forwards using the message data available through `read_message` under `RFRM017`. Postela must not automatically generate recipient lists for reply or reply-all, subject prefixes (`Re:`, `Fwd:`), quotations of the original message, or introductory reply and forward text.

No separate message-preparation operations are required for replies or forwards. Postela remains responsible for conversation headers and original-message flag updates as defined in `RFCD010` and `RFCD011`.

#### RFCD013 — Recipient rejection during SMTP submission

Postela must support partial sending when the SMTP server rejects some recipients before message transmission. Continue checking recipients while the connection remains usable. If at least one recipient is accepted, submit the message to the accepted envelope recipients. If SMTP confirms submission and some recipients were rejected, report a partial result (`warning`) identifying the rejected recipients. If all recipients are rejected, cancel submission without transmitting message content and return `error` with the same rejection code, without a rejected-recipient list.

For confirmed partial submission, apply the existing post-send operations under RFCD014. For complete rejection, failed submission or uncertain acceptance, preserve any existing draft and do not perform post-send operations. This policy concerns initial SMTP acceptance only; it does not guarantee successful subsequent delivery to every recipient.

#### RFCD014 — Sending outcomes and explicit draft management

Postela must distinguish confirmed SMTP acceptance, confirmed submission failure, and an uncertain submission outcome. On confirmed acceptance for at least one recipient, perform the applicable post-send operations defined in `RFCD008`–`RFCD011` and report successful sending, including any applicable warnings.

Distinguish confirmed SMTP failure and uncertain SMTP acceptance from request-processing failures through the specific codes and available structured SMTP context in the common operation result. Preserve the distinction between requests that cannot be processed and requests whose SMTP outcome has been determined or classified as uncertain. The technical response contract is defined in `RTCD026`. In neither case may Postela automatically create, update, or remove a draft, save a sent-message copy, update original-message flags, or repeat the submission. An existing draft remains unchanged unless the client explicitly requests its modification or removal, or a subsequent successful submission triggers `RFCD009`.

Decisions about retrying, saving the composed message as a draft, or discarding it belong to the client. Postela provides the corresponding explicit operations without prescribing the client interface.

#### RFCD015 — Message size limits

Postela must enforce two independent administrator-configurable limits: the maximum size of an individual attachment and the maximum size of the complete outgoing message. The effective maximum message size must additionally respect the SMTP server's advertised size limit when available.

Postela must communicate its effective administrative limits to the client and reject operations exceeding the applicable limits. Default values and the mechanisms for calculating and checking these limits are defined in the technical requirements.

#### RFCD016 — Blind-copy recipient privacy

Postela must include blind-copy (`bcc`) recipients in the SMTP recipient list without exposing them in the headers of the transmitted message. Preserve blind-copy recipient information in saved drafts and in the copy stored in the account's `sent` folder so that the sender can retrieve the complete recipient list afterwards.

#### RFCD017 — Preserving composition context in drafts

When saving a draft, Postela must preserve the composition mode (new message, reply, or forward) and, when applicable, the original message's safe IMAP identity (folder, `UIDVALIDITY`, and UID). This information must be stored with the draft on the IMAP server, without additional persistence in SQLite, and be recoverable when the draft is reopened.

When the saved draft is subsequently sent, the preserved context must allow the applicable behavior defined in `RFCD010` and `RFCD011` to be performed.

#### RFCD018 — Original message unavailable when sending a draft

When saving a reply as a draft, preserve the `In-Reply-To` and `References` headers derived from the original message alongside the composition context defined in `RFCD017`.

If the original message is subsequently deleted, moved, or otherwise unavailable under its stored safe IMAP identity, this must not prevent sending the draft. Preserve the previously obtained conversation headers. If the applicable `\Answered` flag or `$Forwarded` keyword cannot be updated because the original message is unavailable, report a specific warning after successful SMTP acceptance under `RTCA029`.

Postela must not automatically search other folders for the original message.

#### RFCD019 — Reusing existing IMAP attachments and embedded resources

Postela must support two sources for attachments and embedded resources during message composition: files supplied by the client and MIME parts of existing messages stored on the IMAP server. Existing MIME parts must be identified by folder, `UIDVALIDITY`, UID, and MIME section identifier and validated against the authenticated account and the source message.

This must allow forwarding attachments and editing existing drafts without requiring the client to download and upload the same files again. If any requested file or resource cannot be retrieved, return an error without sending or storing an incomplete message.

#### RFCD020 — Compatibility with drafts created by other mail clients

Postela must allow clients to retrieve, edit, and send drafts created by other mail clients even when Postela-specific composition metadata is absent. Retrieve the available recipients, subject, body content, attachments, and embedded resources. Use the account's default sender identity when no identifiable Postela identity is available, respecting `RFCD002`.

Preserve existing conversation headers. Do not automatically locate the original message to update its IMAP flags when the original-message identity is unavailable. The absence of Postela-specific metadata must not prevent editing or sending such a draft.

## Functional scope completion

`RFCD001`–`RFCD020` are complete for the approved functional scope. Technical contracts, MIME construction, file transfer, draft metadata, SMTP transactions, and size-limit implementation are to be defined in the corresponding technical requirements before implementation.
