# Requirements

These documents contain the agreed behavior and technical contracts for Postela's initial release.

- **Functional requirements** describe what authenticated clients and users can do.
- **Technical requirements** define the protocol, storage, IMAP/SMTP behavior, security and configuration constraints.
- Requirement identifiers are stable. A statement that a requirement is complete for the approved scope refers to the specification, not to the state of the code.

Implementation choices belong in the [architecture](../design/architecture.md). Current delivery status and remaining work belong in the [implementation plan](../design/implementation-plan.md).

## Requirement groups

| Area | Functional requirements | Technical requirements |
| --- | --- | --- |
| Core architecture and protocol | — | [RTCA](technical/core-architecture.md) |
| Account and application settings | [RFGS](functional/general-settings.md) | [RTGS](technical/general-settings.md) |
| Postela-owned data | [RFDS](functional/data-storage.md) | [RTDS](technical/data-storage.md) |
| Reading and mailbox management | [RFRM](functional/reading-and-management.md) | [RTRM](technical/reading-and-management.md) |
| Composition and delivery | [RFCD](functional/composition-and-delivery.md) | [RTCD](technical/composition-and-delivery.md) |
| Synchronization and notifications | [RFSN](functional/sync-and-notifications.md) | [RTSN](technical/sync-and-notifications.md) |
| Automatic mail processing | [Deferred functionality](functional/automatic-mail-processing.md) | — |

The [result-code catalog](technical/result-codes.md) lists the approved response and notification codes. Protocol examples and their field semantics remain in the corresponding technical requirements.

## Scope

Postela is an open-source Go webmail backend. The initial release is independent of the client framework. Mail data remains on the mail server; local SQLite persistence is limited to Postela-owned application data. ManageSieve and a plugin architecture are outside the initial release.
