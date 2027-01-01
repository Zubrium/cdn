## Why

CDN currently copies and runs the pinned Core test suite. Core owns its own verification and release evidence.

## What changes

Remove standalone Core suite execution and its duplicate infrastructure from CDN. Keep CDN adapter and product integration tests, including persistence combinations.
