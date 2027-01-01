# cdn-test-ownership Specification

## Purpose

Define the verification boundary between the independently released Core library and the CDN product.

## Requirements

### Requirement: Core verification ownership

CDN SHALL run only CDN-owned tests and product integration checks. Standalone Core test suites, copied Core sources and Core load tests SHALL run in the Core repository.

#### Scenario: CDN CI runs
- **WHEN** a CDN change is checked
- **THEN** CDN tests its adapters and product behavior against the pinned Core dependency without executing Core test suites.

#### Scenario: Core changes
- **WHEN** Core changes
- **THEN** Core verification runs in its own repository before the release candidate is adopted by CDN.
