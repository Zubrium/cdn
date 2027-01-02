## ADDED Requirements

### Requirement: Product capacity is measured independently

CDN SHALL run a versioned product workload against a disposable deployment on verified Core topology. Reports SHALL identify exact CDN and Core revisions, resource budgets, workload mix, payload sizes, cache state and successful rates. Core-only synthetic results SHALL NOT satisfy product acceptance.

#### Scenario: Only the Core workload has passed
- **WHEN** the Core Balanced profile passes and the product workload has not run
- **THEN** CDN capacity remains unverified

### Requirement: Product workload and capacity

The headless HTTP mix SHALL be 50% public, 20% HCL configuration, 10% Content/Website, 10% Forms, 5% uploads and 5% other HCL reads. Background workflows SHALL be measured separately. CDN SHALL calibrate its own rates and report the sustainable envelope with p95 <= 100 ms, p99 <= 250 ms and unexpected errors <= 0.1% for normal HTTP. Reports SHALL show per-operation results, workflow completion and retries separately. Warmup and drain SHALL be excluded.

#### Scenario: A headless workload is measured
- **WHEN** the runner sends private HCL reads and public requests
- **THEN** HCL uses mTLS and uploads use a 68-byte PNG in the run-owned store

#### Scenario: A product operation saturates
- **WHEN** a mix meets aggregate throughput but an operation violates its declared SLO
- **THEN** the stage fails and the report identifies the measured boundary

### Requirement: Synchronous upload objective

For the 68-byte fixture, synchronous upload staging, verification and commit SHALL meet p95 <= 1000 ms, p99 <= 2000 ms and unexpected errors <= 0.1%. These objectives SHALL be fixed before calibration. Earlier runs using the normal HTTP threshold remain failed under that gate.

#### Scenario: An upload exceeds its objective
- **WHEN** upload latency or errors exceed the separate objective
- **THEN** the stage fails even if normal HTTP meets its objective

### Requirement: Product recovery under load

CDN SHALL test shard loss and fenced primary promotion separately with synthetic product data. It SHALL verify acknowledged publications, submissions and uploads, Router activation, independent access, authorization and idempotent replay. Recovery objectives SHALL be declared before the run and actual RTO/RPO recorded.

#### Scenario: An acknowledgement is lost during promotion
- **WHEN** a durable product operation is retried after the primary changes
- **THEN** the original result is recovered without a duplicate or stale activation

#### Scenario: One shard is unavailable
- **WHEN** a request targets independent data and a complete list needs the failed shard
- **THEN** independent access continues and the complete list fails without a partial page

### Requirement: Safe and reproducible product evidence

CDN SHALL record exact run-owned resources and cleanup, correlate HTTP, bus, worker, Coordinator and Core timings without secrets, and preserve failed stages. Release acceptance SHALL require a verified immutable Core RC and browser checks against the exact CDN pin.

#### Scenario: A test target cannot be proven disposable
- **WHEN** the run cannot establish ownership of a database, bucket or endpoint
- **THEN** destructive injection is refused and the scenario remains unverified

### Requirement: Resolve workflow children by parent

CDN SHALL resolve a root child using the workflow ID, the owner-scoped workflow root task ID and the emission key through the Core address API. All current bridge, build and media emissions are direct children of the root. CDN SHALL NOT enumerate workflow graphs to find a child. A missing or foreign child remains unavailable until its parent commits.

#### Scenario: Sibling emissions share a key
- **WHEN** two parents emit the same key in one workflow
- **THEN** the lookup returns only the direct child of the workflow root

#### Scenario: Parent has not committed
- **WHEN** a caller resolves an uncommitted or foreign parent
- **THEN** no child identity is returned and no graph scan is performed

### Requirement: Product shard network recovery

CDN SHALL verify a controlled loss of a configured shard through a run-owned
network boundary. Independent Website reads SHALL continue, complete Content
queries SHALL fail without returning a partial page, and durable Content
workspaces SHALL remain available after connectivity and runtime restart.

#### Scenario: Secondary shard is disconnected
- **WHEN** the disposable secondary connection is cut during concurrent independent reads
- **THEN** Website reads succeed and complete Content queries fail without a partial result

#### Scenario: Connectivity and runtime are restored
- **WHEN** the run-owned proxy resumes and Core restarts against the same disposable databases
- **THEN** all acknowledged Content workspaces and the independent Website record remain readable

### Requirement: Product namespace shard layouts
CDN capacity acceptance SHALL compare the same product HTTP mix with 1, 2, 4
and 8 PostgreSQL databases on one disposable host. Each namespace remains
whole on one owner to preserve local atomic batches. System services remain
on the system database. Reports SHALL label the shared host and CPU, record
namespace placement, offered rates and cleanup. This does not establish
independent physical scaling or cross-node availability.

#### Scenario: A namespace is missing from the layout
- **WHEN** the compiled product descriptor inventory differs from the QA inventory
- **THEN** the layout check fails before provisioning resources

#### Scenario: A shard layout is measured
- **WHEN** the same product mix runs with a selected layout
- **THEN** the report records the layout, per-operation results and run-owned database cleanup

### Requirement: Core maintenance admission is explicit
When sharding or file replication is configured, CDN SHALL require and pass a
valid explicit Core maintenance admission policy to the Core Coordinator.
Core-owned work must remain eligible until complete and cannot be scheduled
with a caller-supplied freshness token.

#### Scenario: Sharding is enabled without maintenance admission
- **WHEN** configuration omits or invalidates `coordinator.core_admission`
- **THEN** configuration validation fails before starting Core

#### Scenario: A configured shard starts
- **WHEN** the explicit maintenance policy is valid
- **THEN** CDN passes it to Core and the partition worker can start

### Requirement: Safe configuration transitions during acceptance
A disposable product acceptance run SHALL drain durable Coordinator workflows
before switching configuration fingerprints, stop the product with enough time
for its configured shutdown, and wait for old instance leases to expire before
starting the replacement. It SHALL retain the failing phase and bounded
read-only Coordinator diagnostics when a transition fails.

#### Scenario: A configuration change has pending work
- **WHEN** a QA configuration transition is requested while workflows are queued or running
- **THEN** the runner waits within a bounded deadline and fails without discarding work if it cannot drain

#### Scenario: The previous instance has not released its lease
- **WHEN** the disposable product has stopped but its Coordinator lease is still valid
- **THEN** the runner waits for the lease to expire before starting the new fingerprint

### Requirement: Independent public admission budgets

The Router SHALL limit upload concurrency at the upload boundary. Its dedicated
public DataBus SHALL use the configured bus in-flight budget for Forms and Loader
operations, so the upload limit cannot reject independent form sessions.

#### Scenario: Upload concurrency is one
- **WHEN** independent form sessions arrive concurrently within the bus budget
- **THEN** the upload limit does not reject the sessions

### Requirement: Explicit product upload budget

Product load and diagnostic runs SHALL declare the Router upload concurrency
budget before startup and record it in the preflight manifest. The same budget
SHALL apply throughout a run. It SHALL remain bounded by the existing Router
configuration validation. Changing the budget requires a new run; a passing
result applies only to the recorded configuration.

#### Scenario: An upload budget is missing or invalid
- **WHEN** a load or diagnostic run omits the budget or supplies a value outside 1..1024
- **THEN** the runner fails before starting the workload

#### Scenario: A different budget is measured
- **WHEN** the operator selects a different upload budget
- **THEN** the runner records it in the manifest and reports per-operation SLOs under that budget
