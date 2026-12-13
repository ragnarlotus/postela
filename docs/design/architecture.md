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

Do not introduce a `pkg/` directory: the initial release does not provide public Go libraries. The organization of `internal/` is a subsequent design decision. This tree records the target structure, not an instruction to create application code or empty scaffolding during design.

Related requirements: RTCA001–RTCA005, RTCA007.
