## ADDED Requirements

### Requirement: Branch-independent acceptance

The CDN MUST support feature-tree verification on the maintained dev branch. Destructive sandbox acceptance MUST run only on a fresh GitHub-hosted runner with run-scoped resources.

#### Scenario: Explicit sandbox run

- **WHEN** a dev commit requests feature-tree sandbox verification
- **THEN** the workflow runs on a GitHub-hosted runner and records cleanup for its own resources
