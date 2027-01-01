## Why

The updated Core requires a separate budget for pinned SQL connections. CDN startup must validate and pass that budget explicitly.

## What changes

Add `core.concurrency.resources.pinned_connections` to configuration and reserve it within the physical pool limit. Map pinned resource telemetry to bounded labels.

## Impact

CDN configuration, Core composition, concurrency validation and tests are affected. Existing configurations must supply the new field.
