# Postela

Open-source webmail backend written in Go, independent of the client framework.

## Development status

Initial release under development. Development and CI use Go 1.27.5. The module declares Go 1.26.0 as its minimum due to the SQLite dependency; compatibility with that minimum toolchain is not established by CI. An initial executable is available for configuration, logging and SQLite initialization; it does not start a mail service or accept client connections yet.

Configuration defaults are maintained in `config.default.toml`. Deployment-specific overrides belong in the untracked `config.toml`. Required deployment settings and implementation-dependent values must be resolved before running the service.

GitHub Actions validates Pull Requests targeting `main` with `go test ./...`, `go vet ./...` and the existing compatibility checks. The protected default branch requires successful checks before merging.

See the [requirements](docs/requirements/README.md), [architecture](docs/design/architecture.md) and [implementation plan](docs/design/implementation-plan.md).

## Current executable

From the repository directory, with a deployment-specific `config.toml` containing the required public HTTPS URL, run `go run ./cmd/postela`. The executable loads and validates the configuration, initializes JSON logging and SQLite, applies pending schema migrations and exits. Full startup, resource sizing and network services remain under development.

See [database backup and recovery](docs/database-recovery.md) for the offline restore procedure and migration failure policy.
