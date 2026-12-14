# Implementation design

## Status

The functional and technical requirements for the initial release have been agreed, and the communication-contract review has concluded. The approved requirements in `docs/requirements/functional/` and `docs/requirements/technical/`, including the result-code catalog, remain the basis for implementation design.

The initial architectural design has been approved and is recorded in [architecture.md](./architecture.md). The development sequence and dependencies between functional milestones have been approved and are recorded in [implementation-plan.md](./implementation-plan.md). Implementation has been authorized. Phase 01 is complete for the approved initial scope. Phase 02 is active: SQLite, migrations and persistence. Record planning decisions incrementally as they are approved. Do not silently change approved functional behavior or communication contracts; resolve newly discovered inconsistencies explicitly.

Implementation-dependent sizing formulas, timeout defaults and deferred library choices remain open as documented in the technical requirements and architecture design. The initial IMAP library is selected; remaining compatibility validation will take place during implementation. ManageSieve and a plugin architecture remain outside the initial release scope.

Phase 01 has started with the module and the version-controlled default configuration. The initial typed configuration loader, key-level merge and unit tests have been added. The initial loader passed GitHub Actions (commit 7488a54). Semantic configuration validation passed GitHub Actions (commit 52a350a). JSON logging and size-based file rotation passed GitHub Actions (commit 0e1b1ef). The initial executable now integrates configuration loading, semantic validation and logging, including startup errors and unknown-key diagnostics. This increment passed GitHub Actions (commit 2af006e). Implementation-dependent defaults, automatic resource sizing and initialization of future runtime subsystems remain deferred until their respective functionality is implemented and tested. No client connections are accepted yet.

Phase 02: SQLite driver compatibility was verified in GitHub Actions run 49289187077. The selected `modernc.org/sqlite` v1.64.0 dependency and its compatibility test are incorporated. The connection pool, migrations and persistence implementation remain pending.
