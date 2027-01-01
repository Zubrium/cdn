## Why

Core-only synthetic throughput cannot establish Website Engine/CDN capacity. The product needs a reproducible end-to-end capacity and failure campaign on the current Core pin.

## What changes

- Specify an isolated CDN workload on verified Core topology.
- Measure HTTP, bus, workers, Core and backend delays separately.
- Exercise product correctness during shard loss and fenced primary promotion.
- Gate release claims on pinned versions and actual evidence.

## Impact

Approved measurement plan. No product API, Core dependency, configuration defaults or production deployments change. Core owns persistence and durable workflows. CDN rates are calibrated independently of Core Balanced targets.
