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
Router SHALL issue host-only, HttpOnly, SameSite=Strict form cookies with explicitly configured Secure behavior. Router SHALL validate exact Origin and CSRF proof for requests carrying browser session credentials.

#### Scenario: An untrusted browser session request arrives
- **WHEN** a state-changing request carries a browser session credential and an untrusted Origin or invalid CSRF proof
- **THEN** the request is rejected before delivery
