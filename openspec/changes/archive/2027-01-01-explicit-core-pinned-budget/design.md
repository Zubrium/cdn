## Architecture

Core owns pinned admission. CDN passes the explicit budget and rejects configurations where ordinary SQL, pinned SQL and the PostgreSQL listener exceed the pool. The telemetry adapter names each Core resource lane.

## Verification

Exercise invalid and boundary budgets, the full Go profile, disposable native persistence and full Compose startup.
