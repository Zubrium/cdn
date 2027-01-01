## ADDED Requirements

### Requirement: Explicit pinned SQL budget

CDN MUST require a positive pinned connection budget and pass it to Core. Ordinary SQL admission, pinned connections and the PostgreSQL listener MUST fit the configured physical connection pool.

#### Scenario: Insufficient connection capacity

- **WHEN** the configured pool cannot fund the ordinary and pinned budgets and the PostgreSQL listener
- **THEN** configuration is rejected before startup

#### Scenario: Explicit valid budget

- **WHEN** the configured budgets fit the physical connection pool
- **THEN** Core receives the configured pinned connection limit
