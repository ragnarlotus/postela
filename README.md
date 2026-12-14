# Postela

Open-source webmail backend written in Go, independent of the client framework.

## Development status

Initial release under development. The Go module targets Go 1.24 or newer, the minimum version declared by the previously tested IMAP library. No executable service is available yet.

Configuration defaults are maintained in `config.default.toml`. Deployment-specific overrides belong in the untracked `config.toml`. Required deployment settings and implementation-dependent values must be resolved before running the service.

See the [requirements](docs/requirements/), [architecture](docs/design/architecture.md) and [implementation plan](docs/design/implementation-plan.md).
