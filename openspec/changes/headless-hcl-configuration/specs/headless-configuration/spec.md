## ADDED Requirements

### Requirement: Product configuration control plane
CDN SHALL register its managed resources with the single Core Runtime using
typed fields, matching JSON Schema, typed outputs, operations and access
groups. It SHALL use product application APIs for validation and mutation.

#### Scenario: An operator lacks a resource grant
- **WHEN** the current principal requests a resource outside its grants
- **THEN** Core denies access and no product mutation occurs

#### Scenario: An effect has an unknown outcome
- **WHEN** the product may have performed a mutation but cannot prove its result
- **THEN** the operation remains blocked until product reconciliation

### Requirement: Managed website resources
The control plane SHALL cover feature imports and dependencies, pinned feature
versions, pages, templates, snapshots, placements, Content model, records and
selections, design tokens, Forms schemas, Loader settings, routes, Shop and
other managed settings. It SHALL exclude sessions, credentials, submissions
and temporary upload data.

#### Scenario: A page uses a nested feature dependency
- **WHEN** the operator applies a feature, page and snapshot with dependencies
- **THEN** the product validates pinned versions and persists the resulting structure

#### Scenario: A confirmed resource is planned again
- **WHEN** the desired and actual product state remain unchanged
- **THEN** the plan reports no change

### Requirement: Explicit publication
Build, publication and Router activation SHALL be separate product operations
with explicit dependencies and existing durable workflow and CAS guarantees.

#### Scenario: A build fails
- **WHEN** the build cannot produce a verified artifact
- **THEN** the active route remains unchanged

### Requirement: Headless presentation
The public Router SHALL remain the only public product API. Configuration RPC
SHALL be available only on its dedicated mutually authenticated listener.
After HCL acceptance CDN SHALL remove Admin UI, HTTP endpoints and build
dependencies while retaining internal engine APIs and public site assets.

#### Scenario: A visitor requests an administrative endpoint
- **WHEN** the visitor sends a request to the public Router
- **THEN** no administrative or configuration endpoint is exposed

### Requirement: Durable product identity bindings
Resources whose native IDs are allocated by an engine SHALL retain a
persistent address-to-ID binding. A pending creation SHALL use the native
idempotency key and retain sufficient information for safe reconciliation.
A conditional update SHALL use the revision verified by Core. Ambiguous
outcomes SHALL remain blocked until the product can prove the result.

#### Scenario: Creation loses its response
- **WHEN** a native idempotent create succeeds and its response is lost
- **THEN** reconciliation uses the same operation key and records the same native ID

#### Scenario: A native update is uncertain
- **WHEN** no native receipt proves the operation outcome
- **THEN** the resource remains pending and no blind retry is performed

### Requirement: Build before route activation
A configuration build SHALL pin an explicit canonical path and a published
Content revision. It SHALL be possible to build a new path before any live
Router target exists. Path builds SHALL be distinct from builds that pin an
existing Router route revision. A verified artifact SHALL be packaged before
any Router target is created or changed.

#### Scenario: A new path has no live route
- **WHEN** a snapshot is built for a canonical path and published locale revision
- **THEN** the durable build produces a path-specific artifact without changing Router

#### Scenario: A path build fails
- **WHEN** the worker fails or returns an inconsistent manifest
- **THEN** publication fails and no Router target is changed

#### Scenario: A render task is still running
- **WHEN** a build is polled while its validated render child is queued or running
- **THEN** the build remains in progress and no artifact is activated

### Requirement: Forms publication and product load

Form schemas SHALL expose their native version as a typed output so that
public Router form operations can pin the correct version. Product load
acceptance SHALL exercise the published page and real form session and
submission operations on a run-owned instance.

#### Scenario: A form is configured through HCL
- **WHEN** a schema and its dependent public form routes are applied
- **THEN** a visitor can create a session and submit against the pinned version

### Requirement: Build operation identity

The configuration DataBus SHALL carry the Core operation ID explicitly and
pass it to Website as the native build idempotency key.

#### Scenario: A build request crosses the DataBus
- **WHEN** a serialized configuration build is dispatched
- **THEN** Website receives the unchanged operation ID and repeated requests address the same build

### Requirement: Typed public form routes

CDN SHALL expose a typed router_form_route resource with an explicit operation,
form ID and schema version. Its references SHALL be resolved by the normal
configuration dependency graph. Router SHALL validate the bound form before
activating the route.

#### Scenario: A form is created in the same plan
- **WHEN** a form route references the new schema ID and version
- **THEN** the route is applied after the schema and uses its native version

#### Scenario: A route points to an invalid form
- **WHEN** its operation, ID or version is invalid
- **THEN** validation rejects the route without changing Router

### Requirement: Site route match policy

A site_route SHALL explicitly specify exact or prefix matching. Published
artifacts with assets SHALL use prefix matching so Router can serve their
assets. Route updates SHALL preserve the native path and match policy.

#### Scenario: An artifact has assets
- **WHEN** a site route is activated for an artifact containing assets
- **THEN** the route uses prefix matching and serves the artifact and its assets
