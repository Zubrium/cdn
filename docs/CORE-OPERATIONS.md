# Core deployment and database operations

The CDN pins Core [v1.4.0-rc.3](https://github.com/Zubrium/core/tree/v1.4.0-rc.3).
Core owns the [Atlas histories](https://github.com/Zubrium/core/tree/v1.4.0-rc.3/migrations),
physical database, object storage and cache. See the Core
[database contract](https://github.com/Zubrium/core/blob/v1.4.0-rc.3/spec/SPEC-database.md)
and [offline procedures](https://github.com/Zubrium/core/blob/v1.4.0-rc.3/docs/PERSISTENCE-OPERATIONS.md).

## Backend selection

Set `core.database_type` to `postgres`, `sqlite` or `mariadb`.
Set `core.object_store_type` independently to `s3` or `fs`. Each
selected backend requires its explicit configuration. Reject settings for
other backends. Server databases require separate migration and runtime
credentials supplied through environment variables. PostgreSQL requires
the pre-provisioned `zubrium_core_runtime` role. MariaDB runtime credentials
must have only the Core data privileges required by its migration.

SQLite and FS require private local directories and exclusive process
ownership. They do not support multiple processes sharing the same resources.
PostgreSQL and MariaDB deployments must use the same runtime configuration
epoch across replicas. Atlas v1.3.0 applies server histories using the
migration identity. Core applies SQLite history with the Atlas executor.

The clean baseline does not upgrade existing databases at startup. Stop
writers, back up the database and objects together, then use the explicit
Core offline initialization and transfer procedure into a new destination.
Verify the report before switching configuration. Preserve the source.

## Object storage

S3 requires explicit multipart part size, abort timeout and privacy policy.
Use `public-access-block` when the service supports all public access block
settings. Use `policy-and-acl` for compatible private services that expose
policy status and ACLs. Grant `s3:GetBucketPolicy` so Core can inspect the policy document. Core verifies privacy, disabled versioning and
conditional creation at startup. FS uses an existing private directory.
The public Router file route remains separately configured.

## Sessions and module data

CDN explicitly creates persistent credential-bound sessions and registers
all namespaces as persistent. HTTP clients cannot select the mode. Core
checks current credentials and permissions on use. Set the ephemeral session
capacity and module-data limits explicitly even when no CDN namespace uses
ephemeral storage. CDN rejects process-local revisions at its durable bus
boundary. See the [module data contract](https://github.com/Zubrium/core/blob/v1.4.0-rc.3/spec/SPEC-module-data.md).

## HTTP transport

The example listener binds to loopback. Place non-local listeners behind a
trusted TLS-terminating proxy. The public Router has no request-rate limiter.
The deployer owns proxy admission policy. Forwarded headers do not establish
authentication. Cookies, CSRF and Origin checks remain in HTTP Presentation.

## Disposable verification

Use unique disposable database names, private storage and separate runtime
credentials. The QA runners require explicit isolation settings. Never run
destructive QA against a deployed database or bucket. Remove only resources
created by that run.
