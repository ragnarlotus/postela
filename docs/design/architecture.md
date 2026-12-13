# Implementation architecture

## Repository structure

Use a single Go module and a single initial executable. The approved target repository layout is:

```text
postela/
├── cmd/
│   └── postela/
│       └── main.go
├── internal/
├── docs/
│   ├── requirements/
│   └── design/
├── config.default.toml
├── .gitignore
├── go.mod
├── go.sum
└── README.md
```

- `cmd/postela/`: executable entry point.
- `internal/`: implementation packages, not intended as public libraries.
- `docs/`: approved functional and technical requirements and implementation-design decisions.
- `config.default.toml`: version-controlled default configuration under RTCA004–RTCA005; deployment-specific `config.toml` is excluded from version control.
- `go.mod`: module definition and dependencies.
- `go.sum`: dependency integrity checksums when required by the module's dependencies.
- `README.md`: repository overview and usage documentation.

Do not introduce a `pkg/` directory: the initial release does not provide public Go libraries. This tree records the target structure, not an instruction to create application code or empty scaffolding during design.

Related requirements: RTCA001–RTCA005, RTCA007.

## Main internal package boundaries

Organize the implementation initially by substantial functional responsibilities:

```text
internal/
├── config/
├── server/
├── protocol/
├── session/
├── storage/
├── mail/
└── logging/
```

| Package | Responsibility |
| --- | --- |
| `config` | Load, merge and validate TOML configuration. |
| `server` | HTTPS and WebSocket server, endpoints and service lifecycle. |
| `protocol` | Communication contracts, JSON structures and result codes. |
| `session` | Authentication, in-memory credentials, sessions, queues and concurrency. |
| `storage` | SQLite, migrations, backups and persistence of Postela-owned data. |
| `mail` | IMAP and SMTP operations, monitoring, MIME processing and composition. |
| `logging` | Structured logging, levels and log rotation. |

The internal distribution of mail responsibilities is a subsequent design decision. Avoid generic directories such as `utils/`, `helpers/`, `services/`, `interfaces/` or `models/` by default. Keep functions and data structures with the functional responsibility they serve. These are responsibility boundaries, not instructions to create empty packages or unnecessary abstraction layers.

Related requirements: RTCA003–RTCA005, RTCA009–RTCA043, RTDS, RTRM, RTCD, RTSN.
