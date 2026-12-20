# Implementation design

This directory records the implementation decisions and delivery plan for the approved initial release.

| Document | Purpose |
| --- | --- |
| [Requirements](../requirements/README.md) | Agreed functional behavior, technical contracts and protocol results. |
| [Architecture](architecture.md) | Package responsibilities, dependencies, execution model and implementation decisions. |
| [Implementation plan](implementation-plan.md) | Current progress, remaining work and development sequence. |
| [Database recovery](../database-recovery.md) | Operational backup, restore and failed-migration procedures. |

The requirements are authoritative for observable behavior. Keep the architecture and plan current rather than appending a chronological record of commits or CI runs. Git and GitHub Actions retain the development and validation history.

ManageSieve and a plugin architecture are deferred beyond the initial release.
