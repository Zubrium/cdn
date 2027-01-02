## Boundaries

Core owns the listener, authentication, plans, configuration snapshots and
operation receipts. CDN owns resource schemas, business validation, revision
checks and reconciliation. Engines access persistence only through scoped Core
capabilities. Composition binds product operations to the existing typed bus.
The public Router never mounts configuration RPC.

## Lifecycle

Describe exposes only resources authorized for the current principal.
Read distinguishes actual state, the last confirmed configuration and operation
receipts. Plan validates without effects. Apply changes one resource and uses
the operation ID for product idempotency. An uncertain effect remains blocked
until the product can establish the outcome from its durable records.

Feature imports, builds and publishing use the existing durable workflow
contracts. A failed build never switches a route. Publication and route
activation are explicit resources with dependencies. Operational submissions,
credentials, sessions and temporary uploads are excluded.

## Rollout

Exercise the full HCL path before removing the Admin adapters. Test startup,
restart, authorization, conflicts, failed publication and repeated plans on
disposable resources. Preserve the public Router and feature runtime.
