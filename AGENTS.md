# Domainry Monitoring development guide

- This repository is an independent Go module and must not import Domainry Runtime or Plane implementation packages.
- Public production packages are topology facades only: `module` for embedded composition and `saas` for the remote service.
- Monitoring application evaluation and topology implementations stay under `internal`.
- Module mode borrows observation capabilities from the host through `domainry-monitoring-sdk/modulehost`; it does not own host storage, migrations, scheduling, or lifecycle state.
- SaaS and Module modes must produce equivalent health and metric snapshots from equivalent observations.
- The authenticated SaaS process owns only tenant-scoped operator state: incident acknowledgements and notes, maintenance windows, trace feedback, and evaluation cases. It must never copy telemetry samples or Owner business state.
- Owned SQL stays under `internal/infrastructure/persistence/{base,database,driver,mysql,postgres,sqlite}` and uses `domainry-orm` for schema migrations and DML. The process composition root may select/open the database but must not contain SQL behavior.
- Local development and the current authenticated deployment use exactly one Monitor-owned SQLite file and one `_schema_migrations` ledger. Embedded Module mode does not open it.
- Consume released Domainry module tags; do not add local `replace` directives.
