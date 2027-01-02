## Why

Move managed CDN configuration to the Core configuration control plane and
Crico. Retire the browser administration surface after the product operations
are verified through HCL.

## What Changes

- Register product-owned resource schemas and operations with Core.
- Keep publication and route activation explicit and independently recoverable.
- Serve configuration only on the dedicated mutually authenticated listener.
- Remove Admin UI, HTTP endpoints, build profiles and deployment dependencies
  after the HCL path has passed product acceptance.

## Impact

Composition, product configuration handlers, startup configuration, profiles,
OpenSpec, deployment, tests and documentation change. Public Router delivery
and site feature assets remain supported.
