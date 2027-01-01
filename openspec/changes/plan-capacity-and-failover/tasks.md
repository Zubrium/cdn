## 1. Preparation
- [ ] Pin CDN and Core revisions and prepare the isolated resource manifest.
- [x] Record the approved product mix, normal HTTP SLOs and independent capacity scope.
- [ ] Freeze payloads, budgets and recovery objectives for the run.

## 2. Capacity and diagnosis
- [ ] Run the product mix on 1/2/4/8 verified shards and label shared resources.
- [ ] Collect per-operation and cross-boundary profiles, then fix measured bottlenecks.
- [ ] Measure product capacity independently of Core Balanced targets.

## 3. Recovery and release
- [ ] Exercise shard loss, fenced promotion and lost acknowledgements under load.
- [ ] Run browser journeys and verify durable state, permissions and cleanup.
- [ ] Record exact pins, per-scenario evidence and remaining release gates.

## Planning decisions
- [x] Confirm workload mix, engineering targets, failure scope and recovery objectives.
- [x] Keep shared-host, independent-node and MultiZone evidence separate.
