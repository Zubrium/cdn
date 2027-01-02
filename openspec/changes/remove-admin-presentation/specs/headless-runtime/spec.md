## ADDED Requirements

### Requirement: Headless presentation
CDN SHALL expose only the Router as a public product API. The private health listener SHALL expose only health and readiness. Configuration RPC SHALL require its dedicated mTLS listener. Admin UI and Admin HTTP APIs SHALL be absent.

#### Scenario: An administrative path is requested
- **WHEN** a client requests an Admin or Configuration path on the public listener
- **THEN** the Router returns no administrative or configuration response

#### Scenario: A private health probe runs
- **WHEN** the application is ready or a dependency is unavailable
- **THEN** the private health listener reports the corresponding readiness without exposing product APIs

### Requirement: Preserve public form security
Router SHALL enforce explicitly configured public form origins and cookie security independently of the removed Admin configuration.

#### Scenario: A cross-origin form request arrives
- **WHEN** its Origin is outside the configured Router origins
- **THEN** the request is rejected without creating or changing a form session
