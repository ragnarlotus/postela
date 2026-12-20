# Application architecture and configuration

**Group:** `RTCA`

Part of [Core architecture](./core-architecture.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTCA001 — Go backend](#rtca001--go-backend)
- [RTCA002 — Single-instance execution](#rtca002--single-instance-execution)
- [RTCA003 — Cohesive and maintainable code organization](#rtca003--cohesive-and-maintainable-code-organization)
- [RTCA004 — TOML configuration files](#rtca004--toml-configuration-files)
- [RTCA005 — Layered configuration precedence](#rtca005--layered-configuration-precedence)
- [RTCA007 — Configuration validation and unknown keys](#rtca007--configuration-validation-and-unknown-keys)
- [RTCA008 — Configuration changes and restarts](#rtca008--configuration-changes-and-restarts)
- [RTCA009 — Centralized mail-server configuration](#rtca009--centralized-mail-server-configuration)

## Technical requirements

### Application architecture

#### RTCA001 — Go backend

The Postela backend must be implemented in Go. It must provide the application services and communication interfaces required by compatible clients without depending on a particular frontend framework.

#### RTCA002 — Single-instance execution

The initial release must run as **one backend process or service instance** handling multiple accounts and concurrent sessions.

Distributed session coordination, horizontal scaling, and dependencies such as Redis for coordinating backend instances are outside the initial scope.

#### RTCA003 — Cohesive and maintainable code organization

The implementation must organize code into cohesive, clearly named responsibilities with explicit boundaries.

SOLID and related design principles should guide the implementation **pragmatically, not dogmatically**. Modules, packages, types, and interfaces should be introduced where they materially improve clarity, reuse, maintainability, or separation of concerns. The design must avoid unnecessary wrappers, trivial abstractions, excessive fragmentation, and indirect call chains.

The organization should follow the principle demonstrated by Proxmox Forge: keep closely related logic together and separate substantial responsibilities, rather than creating a module for every operation.

### Configuration

#### RTCA004 — TOML configuration files

Configuration must use TOML rather than indentation-sensitive formats.

The repository must provide a version-controlled `config.default.toml` containing the default configuration. Deployments may provide a `config.toml` with **only the settings that differ from the defaults**.

`config.toml` must be excluded from version control and must not be automatically overwritten by application updates.

#### RTCA005 — Layered configuration precedence

Effective configuration must be computed in this order, from lowest to highest precedence:

1. `config.default.toml`.
2. `config.toml`.

Environment-variable overrides are outside the initial release scope.

Overrides must apply at the individual configuration-key level. Replacing one key inside a TOML section must not discard unrelated default keys from the same section.

New defaults introduced in an update must remain available to installations whose override file does not mention them.

<!-- RTCA006 was removed from the initial scope; existing requirement identifiers are retained. -->

#### RTCA007 — Configuration validation and unknown keys

The backend must validate the effective configuration before accepting client connections.

Invalid values for recognized settings, missing mandatory values, and incompatible settings that prevent correct operation must produce an actionable startup error.

**Unknown or obsolete keys in `config.toml` must be ignored and reported at `WARN` level**, identifying the affected key. They must not, by themselves, prevent startup.

**Automatic resource sizing:** support the TOML string `"auto"` as an alternative to an explicit numeric value for the global session limit (`RTCA022`), composition message and attachment size limits (`RTCD025`), concurrent operation connection limits (`RTCA032`), queue capacities (`RTCA033` and `RTCA034`), and the independent sorting and conversation UID-cache capacities (`RTGS007` and `RTGS025`). Per-account session limits and timeout durations do not accept `auto`. Resolve automatic values at startup using the effective memory, CPU and resource constraints assigned to the process or container, estimated resource consumption per session and operation, and a safety margin. Log the resolved values and enforce them as concrete limits. Explicit administrator values remain supported. Determine sizing formulas using implementation and performance-testing evidence; account for the relationship between concurrent operations, queued payloads, and message size so that automatically resolved limits are coherent. Do not treat `auto` as unlimited. Use `"auto"` as the default for all supported automatically sized limits; administrators may override these with explicit numeric values.

#### RTCA008 — Configuration changes and restarts

Dynamic configuration reload is not required for the initial release. Configuration changes take effect after restarting the backend.

A restart also invalidates all in-memory sessions as specified in RTCA021.

#### RTCA009 — Centralized mail-server configuration

IMAP and SMTP server settings must be centrally administered by the backend.

Server settings must be configurable **per email domain**, with **per-account exceptions** overriding the relevant domain settings.

A client must not be able to select an arbitrary mail server by supplying its own server address during login or subsequent operations.

Use the following TOML structure for domain-level configuration and per-account exceptions:

```toml
[mail.domains."example.com".imap]
host = "imap.example.com"
port = 993
encryption = "tls"

[mail.domains."example.com".smtp]
host = "smtp.example.com"
port = 587
encryption = "starttls"

[mail.accounts."user@example.com".smtp]
host = "smtp2.example.com"
```

Account exceptions override only the specified keys, inheriting the remaining settings from the domain. Both IMAP and SMTP accept `tls` (implicit TLS) and `starttls` (mandatory TLS upgrade) as encryption modes. Do not store user credentials in TOML. Clients cannot modify these administrative server settings.

A domain may optionally be designated as the default login domain:

```toml
[mail.domains."deulos.com"]
default = true
```

Allow at most one domain with `default = true`. If more than one domain is designated as default in the effective configuration, treat it as a startup configuration error under `RTCA007`. If a login identifier does not contain `@`, append `@` followed by the configured default domain; if no default domain is configured, require a complete email address. A login identifier containing `@` must not receive the default domain suffix. Resolve the full email address in the backend before authentication and per-account configuration lookup. Continue using the complete email address as the internal account identifier under `RTCA010`.

If the resolved email domain is not configured, reject the HTTPS login with HTTP `403 Forbidden` and the existing error code `invalid-credentials`, using the response envelope in `RTCA015`. Do not disclose whether the domain is configured. This rejection does not increment the failed-authentication-attempt counter under `RTCA017`, because no IMAP authentication attempt has taken place.

