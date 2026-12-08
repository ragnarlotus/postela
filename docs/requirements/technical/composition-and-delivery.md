# Composition and delivery

**Group:** `RTCD`

**Numbering:** `RTCD001`, `RTCD002`, `RTCD003`…

## Technical requirements

#### RTCD001 — Composition and delivery operations

Expose two new WebSocket operations: `send_message` for sending a composed message, whether or not it originates from a saved draft, and `save_draft` for creating or updating a draft. Both are side-effecting operations subject to the existing execution and queue rules in `RTCA030` and `RTCA033`.

Reuse the existing message-reading and message-deletion operations to retrieve and delete drafts. Do not introduce separate operations for replying, replying to all, forwarding, or automatic draft saving. Automatic saving uses the same `save_draft` operation as explicit saving.
