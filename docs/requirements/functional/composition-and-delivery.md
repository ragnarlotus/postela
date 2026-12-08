# Composition and delivery

**Group:** `RFCD`

**Numbering:** `RFCD001`, `RFCD002`, `RFCD003`…

## Functional requirements

#### RFCD001 — Supported message composition modes

Postela must provide the operations and message data necessary for an authenticated client to compose a new message, reply to the sender of an existing message, reply to all relevant recipients of an existing message, or forward an existing message.

Composition and delivery are separate responsibilities. Preparing a message must not itself send it. Postela must not prescribe the client application's editor or user interface.

