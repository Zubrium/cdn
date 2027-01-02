## ADDED Requirements

### Requirement: Bounded visitor session maintenance reads
Forms cleanup SHALL avoid reloading active sessions without pending file
deletions and SHALL reuse schema versions within a single bounded page. The
cache SHALL NOT be used for request authorization or submission validation.
Cancelled, expired and interrupted submissions SHALL still be recovered.

#### Scenario: Many active sessions share a schema
- **WHEN** cleanup reads a page of active sessions without pending deletions
- **THEN** it reads each schema at most once and does not reload the sessions

#### Scenario: A schema changes
- **WHEN** cleanup observes a newer schema version
- **THEN** stale sessions are cancelled using revision checks and their cleanup continues
