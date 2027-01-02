## MODIFIED Requirements

### Requirement: Site editor and model-driven content

Website configuration SHALL manage page structure and the system data model
through typed, authorized resources without a CDN editor UI.

#### Scenario: Проверка контракта
- **WHEN** an operator applies a change against a stale revision
- **THEN** the product rejects it without changing the existing snapshot or route
