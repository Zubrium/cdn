## Ownership

Core unit, race, storage, Coordinator, failover and load suites run in the Core repository. CDN consumes a pinned Core release and tests its own composition, adapters and end-to-end product behavior. A Core CLI used for database initialization remains a product dependency.
