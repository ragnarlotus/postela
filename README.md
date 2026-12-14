# Postela

Open-source webmail backend written in Go, independent of the client framework.

## Development status

Initial release under development. Development and CI use Go 1.27.5. The module currently declares Go 1.24 as its minimum; compatibility with that older toolchain is not established by CI. No executable service is available yet.

Configuration defaults are maintained in `config.default.toml`. Deployment-specific overrides belong in the untracked `config.toml`. Required deployment settings and implementation-dependent values must be resolved before running the service.

GitHub Actions runs `go test ./...` and `go vet ./...` on pushes and pull requests.

See the [requirements](docs/requirements/), [architecture](docs/design/architecture.md) and [implementation plan](docs/design/implementation-plan.md).
