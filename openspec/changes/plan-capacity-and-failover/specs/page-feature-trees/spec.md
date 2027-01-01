## ADDED Requirements

### Requirement: Recover unsaved page tree edits

The Admin page editor SHALL retain unsaved tree and page metadata edits locally per principal and snapshot. It SHALL restore them only against the same immutable baseline, preserve conflicting copies from other tabs, and remove its own copy after a successful snapshot save. Credentials and session tokens SHALL NOT be stored in this draft.

#### Scenario: Reload an edited page

- **WHEN** an authorized editor changes the page name or SEO and reloads the same snapshot
- **THEN** the local changes are restored and remain unsaved on the server

#### Scenario: Another tab changes the local copy

- **WHEN** the local copy differs from the last copy read by this editor
- **THEN** the editor preserves that copy and reports the conflict
