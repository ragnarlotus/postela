# Core architecture

**Group:** `RTCA`

**Numbering:** `RTCA001`, `RTCA002`, `RTCA003`…

**Related technical requirements:** [Sync and notifications](./sync-and-notifications.md). Other technical requirement groups, including data storage, will be specified separately.

## Scope

This document defines the foundational technical requirements of the Postela backend: application structure, configuration, authentication, session management, security, client communication, resource limits, logging, startup, and shutdown.

Requirements describe the **agreed architecture and observable technical contracts**, not a mandatory class hierarchy or an implementation for each individual operation.

Postela is a backend service written in Go. Client applications may use any framework or technology capable of implementing its protocol. The backend must not depend on any particular frontend implementation.

Email messages remain on the mail server. **Postela does not persist email messages locally.** Message retrieval and IMAP notification handling are covered in their respective requirement groups.

## Technical requirements

The complete requirements are organized by topic below. Existing requirement headings are retained here so links to this group and its original anchors remain usable.

### Application architecture

[Read this topic](./core-configuration.md#application-architecture).

#### RTCA001 — Go backend

[Read the complete requirement](./core-configuration.md#rtca001--go-backend).

#### RTCA002 — Single-instance execution

[Read the complete requirement](./core-configuration.md#rtca002--single-instance-execution).

#### RTCA003 — Cohesive and maintainable code organization

[Read the complete requirement](./core-configuration.md#rtca003--cohesive-and-maintainable-code-organization).

### Configuration

[Read this topic](./core-configuration.md#configuration).

#### RTCA004 — TOML configuration files

[Read the complete requirement](./core-configuration.md#rtca004--toml-configuration-files).

#### RTCA005 — Layered configuration precedence

[Read the complete requirement](./core-configuration.md#rtca005--layered-configuration-precedence).

#### RTCA007 — Configuration validation and unknown keys

[Read the complete requirement](./core-configuration.md#rtca007--configuration-validation-and-unknown-keys).

#### RTCA008 — Configuration changes and restarts

[Read the complete requirement](./core-configuration.md#rtca008--configuration-changes-and-restarts).

#### RTCA009 — Centralized mail-server configuration

[Read the complete requirement](./core-configuration.md#rtca009--centralized-mail-server-configuration).

### Account identity and authentication

[Read this topic](./core-authentication-and-sessions.md#account-identity-and-authentication).

#### RTCA010 — Email address as account identifier

[Read the complete requirement](./core-authentication-and-sessions.md#rtca010--email-address-as-account-identifier).

#### RTCA011 — Independent IMAP authentication per login

[Read the complete requirement](./core-authentication-and-sessions.md#rtca011--independent-imap-authentication-per-login).

#### RTCA012 — In-memory credential handling

[Read the complete requirement](./core-authentication-and-sessions.md#rtca012--in-memory-credential-handling).

#### RTCA013 — Opaque session tokens

[Read the complete requirement](./core-authentication-and-sessions.md#rtca013--opaque-session-tokens).

#### RTCA014 — Session-token transport

[Read the complete requirement](./core-authentication-and-sessions.md#rtca014--session-token-transport).

#### RTCA015 — Authentication flow and WebSocket establishment

[Read the complete requirement](./core-authentication-and-sessions.md#rtca015--authentication-flow-and-websocket-establishment).

#### RTCA016 — Browser-origin and request protection

[Read the complete requirement](./core-authentication-and-sessions.md#rtca016--browser-origin-and-request-protection).

#### RTCA017 — Login-abuse protection

[Read the complete requirement](./core-authentication-and-sessions.md#rtca017--login-abuse-protection).

#### RTCA018 — Trusted client IP identification

[Read the complete requirement](./core-authentication-and-sessions.md#rtca018--trusted-client-ip-identification).

### Session lifecycle and limits

[Read this topic](./core-authentication-and-sessions.md#session-lifecycle-and-limits).

#### RTCA019 — Session independent of WebSocket lifetime

[Read the complete requirement](./core-authentication-and-sessions.md#rtca019--session-independent-of-websocket-lifetime).

#### RTCA020 — Disconnected-session expiration

[Read the complete requirement](./core-authentication-and-sessions.md#rtca020--disconnected-session-expiration).

#### RTCA021 — Session invalidation and backend restart

[Read the complete requirement](./core-authentication-and-sessions.md#rtca021--session-invalidation-and-backend-restart).

#### RTCA022 — Global and per-account session limits

[Read the complete requirement](./core-authentication-and-sessions.md#rtca022--global-and-per-account-session-limits).

### Shared mail monitoring

[Read this topic](./core-authentication-and-sessions.md#shared-mail-monitoring).

#### RTCA023 — Shared persistent IMAP monitoring by account

[Read the complete requirement](./core-authentication-and-sessions.md#rtca023--shared-persistent-imap-monitoring-by-account).

#### RTCA024 — Shared-monitoring credential ownership

[Read the complete requirement](./core-authentication-and-sessions.md#rtca024--shared-monitoring-credential-ownership).

#### RTCA025 — Monitoring-connection lifetime

[Read the complete requirement](./core-authentication-and-sessions.md#rtca025--monitoring-connection-lifetime).

### Client communication protocol

[Read this topic](./core-client-protocol.md#client-communication-protocol).

#### RTCA026 — Framework-independent WebSocket protocol

[Read the complete requirement](./core-client-protocol.md#rtca026--framework-independent-websocket-protocol).

#### RTCA027 — Request, response, and notification envelopes

[Read the complete requirement](./core-client-protocol.md#rtca027--request-response-and-notification-envelopes).

#### RTCA028 — Protocol revision validation during HTTPS login

[Read the complete requirement](./core-client-protocol.md#rtca028--protocol-revision-validation-during-https-login).

#### RTCA029 — Consistent operation outcomes, notifications and session failures

[Read the complete requirement](./core-client-protocol.md#rtca029--consistent-operation-outcomes-notifications-and-session-failures).

#### RTCA030 — Per-session query supersession and side-effecting operations

[Read the complete requirement](./core-client-protocol.md#rtca030--per-session-query-supersession-and-side-effecting-operations).

#### RTCA031 — Automatic cancellation of superseded queries

[Read the complete requirement](./core-client-protocol.md#rtca031--automatic-cancellation-of-superseded-queries).

### Operation concurrency and backpressure

[Read this topic](./core-client-protocol.md#operation-concurrency-and-backpressure).

#### RTCA032 — Per-session IMAP operation concurrency

[Read the complete requirement](./core-client-protocol.md#rtca032--per-session-imap-operation-concurrency).

#### RTCA033 — Bounded per-session queue for side-effecting operations

[Read the complete requirement](./core-client-protocol.md#rtca033--bounded-per-session-queue-for-side-effecting-operations).

#### RTCA034 — Bounded outbound WebSocket queues

[Read the complete requirement](./core-client-protocol.md#rtca034--bounded-outbound-websocket-queues).

#### RTCA035 — Outstanding work after WebSocket loss

[Read the complete requirement](./core-client-protocol.md#rtca035--outstanding-work-after-websocket-loss).

### Logging

[Read this topic](./core-service-lifecycle.md#logging).

#### RTCA036 — Structured logs and configurable levels

[Read the complete requirement](./core-service-lifecycle.md#rtca036--structured-logs-and-configurable-levels).

#### RTCA037 — Traceability and sensitive-data protection

[Read the complete requirement](./core-service-lifecycle.md#rtca037--traceability-and-sensitive-data-protection).

#### RTCA038 — Built-in log rotation

[Read the complete requirement](./core-service-lifecycle.md#rtca038--built-in-log-rotation).

### Service lifecycle and deployment

[Read this topic](./core-service-lifecycle.md#service-lifecycle-and-deployment).

#### RTCA039 — Startup validation and initialization

[Read the complete requirement](./core-service-lifecycle.md#rtca039--startup-validation-and-initialization).

#### RTCA040 — Graceful shutdown

[Read the complete requirement](./core-service-lifecycle.md#rtca040--graceful-shutdown).

#### RTCA041 — Liveness and readiness endpoints

[Read the complete requirement](./core-service-lifecycle.md#rtca041--liveness-and-readiness-endpoints).

#### RTCA042 — Reverse-proxy-compatible deployment

[Read the complete requirement](./core-service-lifecycle.md#rtca042--reverse-proxy-compatible-deployment).

#### RTCA043 — Account capability cache and effective session capabilities

[Read the complete requirement](./core-service-lifecycle.md#rtca043--account-capability-cache-and-effective-session-capabilities).

## Boundaries and deferred decisions

- **Sync and notifications (`RTSN`):** IMAP capability requirements, `NOTIFY PERSONAL` / `CONDSTORE`, parsing unsolicited events, three-attempt reconnection behavior, controlled close reasons, and state restoration are defined in the [sync and notifications document](./sync-and-notifications.md). RTCA defines shared-account session and resource ownership; it does not replace RTSN.
- **Data storage:** the storage model for Postela's own application data belongs to the Data storage requirements. Mail messages must not be persisted by Postela.
- **Mail operations:** message retrieval, modification, and sending belong to their respective requirements groups, and must follow the session and resource limits defined here.
- **Automatic mail processing:** ManageSieve support is deferred beyond the initial release, as recorded in [Automatic mail processing](../functional/automatic-mail-processing.md). Neither ManageSieve integration nor a plugin architecture is required for the initial core; these will be designed when the deferred feature is undertaken.
- **Administrative configuration is complete for the approved requirements scope.** Configuration keys, defaults and precedence are established in RTCA and the respective technical requirements. Resource-sizing formulas and implementation-dependent values are deferred to implementation and testing.
- **Not yet fixed:** resource-sizing formulas and remaining implementation-dependent retry, timeout and keepalive durations; protocol fields and error codes not already defined by the respective requirements. Preserve the approved WebSocket close codes and derived disconnected-session retention policy. Resolve remaining details when they materially affect implementation, using testing evidence for performance-dependent values.
