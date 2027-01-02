## ADDED Requirements

### Requirement: Bounded single-part public upload transfer
Router SHALL transfer a known-size body that fits within one configured part
directly to Loader after authorization and size validation. Loader SHALL own
persistent staging, integrity verification and commit. Unknown-length and
multipart bodies SHALL use Router staging. The internal session result SHALL
identify the transfer mode and contain cleanup references only for staged
objects.

#### Scenario: Known single part
- **WHEN** an authorized request declares a size within one part and the body matches
- **THEN** Loader receives the verified part without a Router staging write

#### Scenario: Body size differs
- **WHEN** the body is shorter or longer than its declared size
- **THEN** the request fails before starting a Loader session

#### Scenario: Unknown or multiple parts
- **WHEN** the length is unknown or exceeds the part size
- **THEN** Router stages bounded parts and supplies their cleanup references

#### Scenario: Loader fails or a request is replayed
- **WHEN** a part fails or the same idempotency key is retried
- **THEN** normal Loader abort or idempotent replay semantics apply

### Requirement: Resolve a single upload part by its exact key
For a validated upload with exactly one expected part, Loader SHALL read the
deterministic part key directly instead of scanning the global Loader namespace.
Missing parts SHALL remain absent; invalid records and storage failures SHALL
fail closed. Multipart uploads SHALL retain their complete ordered listing.

#### Scenario: Single part is missing or present
- **WHEN** a single-part upload is inspected or committed
- **THEN** Loader reads the exact part key, returning no parts if absent and
  validating the stored part before exposing it

#### Scenario: Multipart upload
- **WHEN** an upload expects multiple parts
- **THEN** Loader lists and validates all parts in numerical order
