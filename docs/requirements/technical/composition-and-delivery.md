# Composition and delivery

**Group:** `RTCD`

**Numbering:** `RTCD001`, `RTCD002`, `RTCD003`…

## Technical requirements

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

`save_draft` requires a `folder` parameter identifying the destination mailbox. `send_message` does not accept this parameter; the sent-copy destination follows `RFCD008`.

Both operations accept an optional `draft` object containing `folder`, `uidvalidity`, and `uid`, identifying an existing draft according to `RFRM062`.

```json
{
  "folder": "Drafts",
  "uidvalidity": 123456,
  "uid": 789
}
```

When `draft` is supplied, `save_draft` replaces the identified draft according to `RFCD007`, while `send_message` removes it only after confirmed SMTP acceptance according to `RFCD009`. When omitted, neither operation modifies an existing draft.
