## MODIFIED Requirements

### Requirement: Приёмка редактора model-backed контента

Content SHALL preserve the published locale until an explicit, valid
publication succeeds. Configuration resources SHALL expose authorized
management without a CDN editor UI.

#### Scenario: Проверка контракта
- **WHEN** an authorized operator changes a record draft
- **THEN** the current public version remains unchanged until publication
