## ADDED Requirements

### Requirement: Media worker result contract

Website SHALL validate completed media task results using the shared media WorkResult contract. It SHALL bind the result to the requested output, profile, processor and input fingerprint and verify the referenced Core file before publishing.

#### Scenario: Worker returns its current result contract
- **WHEN** a scoped successful task returns a valid matching WorkResult
- **THEN** Website verifies the Core file and may publish the output

#### Scenario: Worker result is incompatible
- **WHEN** the version, identity or job fingerprint differs
- **THEN** Website does not publish the output
