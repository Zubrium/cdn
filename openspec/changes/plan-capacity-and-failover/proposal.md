## Why

Core-only synthetic throughput cannot establish Website Engine/CDN capacity.
The current development pin precedes the latest Core candidate and the product
needs a reproducible end-to-end capacity and failure campaign.

## What Changes

- Specify an isolated CDN workload on the same verified Core topology.
- Measure HTTP, bus, workers, Core and backend delays separately.
- Exercise product correctness during shard loss and fenced primary promotion.
- Gate release claims on pinned versions and actual evidence.

## Impact

Planning only. No product API, Core dependency, configuration defaults or
production deployments change. Core owns persistence and durable workflows.
