# Core: SQLite database and filesystem object store

Status: implemented in the current checkout. Acceptance and verification evidence
is maintained in [the acceptance matrix](../../tests/ACCEPTANCE-MATRIX.md) and
[the QA report](../../docs/QA_REPORT.md). This specification defines local
storage behavior; it does not change Core's ownership of persistence.

## Ownership and selection

Core is the only module that opens the database and object store. Consumers use
Core presentation capabilities. Database and object store are selected
independently, yielding four supported combinations:

| `core.database_type` | `core.object_store_type` | Database | Object bytes |
| --- | --- | --- | --- |
| `postgres` | `s3` | PostgreSQL | S3-compatible service |
| `postgres` | `fs` | PostgreSQL | private local directory |
| `sqlite` | `s3` | SQLite | S3-compatible service |
| `sqlite` | `fs` | SQLite | private local directory |

Both type fields are required. The application rejects missing, unknown, or
contradictory backend-specific settings; it does not infer a type or supply a
compatibility default. The operator creates storage directories with private
permissions before startup. Core does not copy data between PostgreSQL and
SQLite or between S3 and FS.

## Runtime and dependency flow

```mermaid
flowchart TD
  Main[main composition] --> Runtime[Core presentation Runtime]
  Runtime --> UseCases[Core application services]
  UseCases --> Repositories[Core repository adapters]
  Repositories --> SQLPort[Core sqlstore capability]
  SQLPort --> PG[PostgreSQL pool and Atlas migrations]
  SQLPort --> SQLite[SQLite pool, schema history and SQL dialect]
  Runtime --> BytePort[Core objectstore capability]
  BytePort --> S3[S3 adapter]
  BytePort --> FS[FS adapter]
  Runtime --> Coordinator[Core Coordinator service]
  Coordinator --> Repositories
  SQLite -. exclusive process lock .-> LocalLock[database path lock]
  FS -. exclusive process lock .-> LocalLock
```

`main` selects the two backend types and composes one Core Runtime. Application
use cases remain backend-neutral. Core repository adapters retain the existing
queries and invariants; `sqlstore` gives them a typed relational capability,
and the selected database implementation provides PostgreSQL or SQLite
semantics. The object-store capability is selected independently. Coordinator
continues to call Core's durable store and never receives a DSN or direct
database handle. SQLite and FS process locks are separate: either local adapter
alone makes another process on that exact resource fail to start.

Example Core sections (other required application settings remain explicit):

```yaml
core:
  database_type: postgres
  database_url_env: ZUBRIUM_DATABASE_URL
  migration_database_url_env: ZUBRIUM_MIGRATION_DATABASE_URL
  atlas_binary: /usr/local/bin/atlas
  migration_lock_timeout: 30s
  min_connections: 2
  max_connections: 24
  object_store_type: s3
  s3_endpoint: https://objects.example.invalid
  s3_region: us-east-1
  s3_bucket: website-engine
  s3_access_key_env: ZUBRIUM_S3_ACCESS_KEY
  s3_secret_key_env: ZUBRIUM_S3_SECRET_KEY
```

```yaml
core:
  database_type: sqlite
  sqlite_path: /var/lib/website-engine/core/core.db
  sqlite_busy_timeout: 2s
  max_connections: 8
  object_store_type: fs
  fs_directory: /var/lib/website-engine/objects
```

SQLite requires a clean absolute database path, an existing private parent
directory (mode `0700`), a positive explicit connection limit, and a busy
timeout of at least one millisecond. It rejects PostgreSQL URLs, pool limits,
Atlas settings, and PostgreSQL durations. The database file is secured as
`0600`. The FS directory must already exist and be a non-symlink private
directory (mode `0700`). FS rejects S3 settings. PostgreSQL/S3 settings remain
explicit for those selected adapters.

## Logical schema and migrations

SQLite stores the same Core-owned logical records and relationships used by
PostgreSQL: identity, credentials and sessions; file metadata, memberships,
uploads and staging; file-set indexes; engine data and global revisions; and
Coordinator runtime, leases, workflows, tasks, dependencies, and results.
Constraints preserve the Core invariants, including foreign keys, uniqueness,
revision/CAS values, JSON object/array shape, identity and workflow state
constraints. SQLite's physical schema uses native SQLite types and table names;
PostgreSQL schemas, JSONB, arrays, sequences, and DDL are not copied literally.

Core owns the SQLite schema and migration history. A new empty database receives
the versioned initial schema in one transaction. Startup checks the migration
checksum and physical schema fingerprint. Unknown history, a changed schema,
missing tables, or unmanaged tables fail closed. `OpenExisting` and restore do
not create a database or apply migrations. A PostgreSQL database or a database
from another backend is never silently adopted. No cross-backend data
migration is provided.

## Process ownership, recovery, and durability

SQLite and FS each use a private `flock` lock file ending in
`.website-engine.lock`. A process that cannot acquire either configured local
resource fails before running Core. The lock files are retained after shutdown;
the kernel lock is released when the process closes the descriptor. This mode
is supported on Linux and macOS and requires a local filesystem with reliable
`flock`, atomic create/link/rename, and directory sync semantics. It is not a
multi-process, shared-network-filesystem, or horizontally scaled deployment
mode. PostgreSQL and S3 keep their existing multi-process deployment model.

SQLite runs in WAL mode with foreign keys, full synchronous durability, and the
configured busy timeout. Writers use immediate transactions so the existing
Core compare-and-swap and durable-workflow boundaries remain atomic. Coordinator
leases, fencing, idempotency, task results, and recovery remain durable in the
selected database. SQLite cache invalidations are published only after commit;
the single-process lock means no inter-process notification channel is needed.
An invalidation overflow publishes a full-clear marker rather than silently
retaining stale cache entries.

SQLite writer contention is classified as storage busy. Coordinator claims
and acknowledgements retry within configured polling and acknowledgement bounds.
Instance and task renewals may retry busy or deadline errors while the last
confirmed lease remains valid. An expired lease fails closed and fences durable
writes. Unknown storage errors remain fatal. Runtime failures expose the
Coordinator operation and classified cause without raw storage errors or secrets.

The FS store uses Core file IDs as immutable object keys. It requires private
regular files, creates a temporary upload in the configured directory, checks
the declared byte count, syncs the bytes, and publishes with a no-replacement
link. Reads and byte ranges are streamed through a root-scoped filesystem API;
symlinks and path traversal are rejected. Cancellation or an incomplete write
does not publish an object. Startup recovery removes only regular files named
`.upload-<canonical-UUID>`; other files are preserved. Database maintenance
continues to reconcile interrupted metadata/object operations using the same
durable state transitions as S3.

An upload retry with the same request key and descriptor can recover an
interrupted pending reservation after acquiring its request and object locks.
The previous object is marked failed for normal recovery cleanup. A changed
descriptor conflicts, and a completed upload still verifies the replayed body.

## Offline backup and restore

The product CLI exposes explicit SQLite database operations:

```sh
zubrium --sqlite-backup /etc/website-engine/config.yaml /backup/run/core.sqlite
zubrium --sqlite-restore /etc/website-engine/restored.yaml /backup/run/core.sqlite
```

The command reads the selected SQLite path, connection limit, busy timeout, and
object-store type from that configuration without resolving application
credentials or starting services. The target's parent directory must already
exist and be private. Backup requires a new target file; restore requires a new
database path. Both operations acquire the configured local-resource locks,
refuse to run while a Core process is using SQLite or FS, verify the SQLite
integrity check, foreign keys, migration checksum, physical schema fingerprint,
and engine-data revision sequence, and never overwrite an existing destination.
Backup uses `VACUUM INTO`, syncs and publishes a `0600` image. Restore validates
the source image before publishing it and does not migrate it.

The SQLite CLI image contains the database only. With `object_store_type: fs`,
the operator must keep the application stopped for the entire paired operation
and copy the configured `fs_directory` beside the database image into a private
backup location. Restore the object directory into a new empty private FS
directory before restoring the database; then start the application and verify
the restored file records. Do not mix database and object-directory snapshots
from different shutdown windows. The SQLite command verifies that the FS lock
is available at the time it runs. S3 bytes remain governed by the S3 provider's
backup/retention procedure.

## Acceptance boundary

The required independent scenarios and current results are listed under
`LOCAL-STORE-*` in the acceptance matrix. They cover all four configuration
combinations, runtime create/read/range and staging flows, identity/session and
engine-data repositories, Coordinator idempotent concurrent claims and restart
recovery, FS write/recovery/security, SQLite migration rejection and schema
drift, local-process exclusion, and offline database backup/restore. A status is
PASS only when it links to fresh evidence for the current checkout. Statement
coverage and the legacy PostgreSQL/S3 scenario totals do not substitute for
these scenarios.
