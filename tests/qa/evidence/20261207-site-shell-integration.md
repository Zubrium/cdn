# Website global shell publication integration evidence

- Run date: 7 December 2026
- Evidence reconciliation: 8 December 2026
- Run ID: `site-shell-20261207-d6302134`
- Checkout: `/Users/docup/Projects/website engine`, branch `dev_v2`
- Source at preflight: base `5493dc9` plus dirty worktree. The successful
  acceptance fixture and production source changes were committed as
  `f09c5dc322bd7de86b6813d3703f0bade920b915`; the current tracked source is
  that commit. The test file SHA-256 is
  `e01a6ad40a2cfc6777bd171618607b56dfca4f07a4473ffbe1c3ec0c9c908286`.
- Result: `SITE-SHELL-008` and `SITE-SHELL-009` PASS. Combined shell acceptance:
  **9/9 independent scenarios PASS**.

## Executed check and results

The recorded invocation used the canonical full build-tag acceptance selector,
`-count=1`, a fresh Go overlay and the disposable PostgreSQL/S3 run environment.
Its normalized command from `main/` is:

```sh
GOCACHE=<run-scoped-cache> go test -count=1 -v \
  -tags=full,website_acceptance,website_orchestration_acceptance \
  -overlay=/tmp/website-qa-site-shell-20261207-d6302134/go-overlay.json \
  -run '^TestWebsitePublicationFanoutAcceptance$' ./cmd/zubrium
```

The canonical acceptance runner uses this selector shape in
[`run-website-red.sh`](../run-website-red.sh). The run's exact shell command was
not persisted separately. The raw output log remains local; the overlay was in
the run directory and was removed during cleanup.

| Scenario | Input and expected result | Observed result |
| --- | --- | --- |
| SITE-SHELL-008 | Publish one pinned shell revision to three configured route targets. Inject a build failure for one target and a Router CAS conflict for another. Both keep their old artifact; retry completes only failed targets and does not rebuild the successful target. | PASS: `TestWebsitePublicationFanoutAcceptance/WEB-021`. The successful target moved to slot revision 2. Both failed targets stayed at revision 1 with their original artifact IDs. Retry returned success for all targets, kept the successful target's build ID, and its build count did not increase. |
| SITE-SHELL-009 / SITE-SHELL-STALE-001 | After the old shell-pinned result is materialized and before activation, publish shell revision N+1. Activation must re-read the published pointer, reject N with `stale_build_input`, and preserve the route artifact and slot revision. | PASS: `TestWebsitePublicationFanoutAcceptance/WEB-021/SITE-SHELL-STALE-001`. The result was failed with `stale_build_input`; Router artifact ID and locale slot revision were unchanged. |

The test ran the real Core runtime against disposable PostgreSQL/S3, the Core
file capability, the Coordinator, production publication start/build/activate
handlers, and the real Router CAS. The Website prerender workflow was a
deterministic test double that wrote a controlled artifact and exposed the
build/activation boundary for fault injection. Therefore this evidence proves
durable publication fan-out and stale activation handling, but does **not**
prove execution in the separate Docker/mTLS prerender worker runtime. That
worker's Docker lifecycle acceptance remains separate.

The repository includes a compact
[captured output excerpt](20261207-site-shell-integration-output.txt) with the
observed nested `PASS` lines, process exit code 0, and package result
`ok ... 2.942s`. The full local raw log is retained at
`tests/qa/evidence/20261207-site-shell-20261207-d6302134-integration-pinned.log`
but is ignored by `.gitignore`'s `*.log`. Earlier attempts with incomplete tags
and without the shell revision/digest trigger did not run a passing test and are
excluded from the result.

## Disposable resource inventory

The complete preflight manifest, including the full list of disposable test
databases, image digests, temporary credential/config paths and cleanup plan,
is [here](20261207-site-shell-20261207-d6302134-preflight.md). The run used:

- Docker context `orbstack`.
- Compose project `website-qa-site-shell-20261207-d6302134`.
- Containers `website-qa-site-shell-20261207-d6302134-postgres-1` and
  `website-qa-site-shell-20261207-d6302134-minio-1`.
- Network `website-qa-site-shell-20261207-d6302134_default`.
- Host ports `127.0.0.1:58473` (PostgreSQL), `127.0.0.1:59473` (MinIO API),
  and `127.0.0.1:59474` (MinIO console).
- Disposable S3 bucket `zubrium-core-qa-site-shell-20261207-d6302134`.
- PostgreSQL and MinIO data on container tmpfs; no named or bind data volumes.
- Generated run-only credentials in
  `/tmp/website-qa-site-shell-20261207-d6302134.env`, Docker config at
  `/tmp/website-qa-docker-config-site-shell-20261207-d6302134`, and temporary
  run directory `/tmp/website-qa-site-shell-20261207-d6302134`.

## Post-run cleanup verification

The run resources were absent from the preflight inventory. A later
read-only cleanup check in the same Docker context found:

- No containers, project network, project volumes, or run-specific Atlas
  container. The selected context had zero containers, images, volumes and
  build cache; only its built-in `bridge`, `host` and `none` networks remained.
- All run ports `58473`, `59473`, and `59474` were free.
- The run env file, isolated Docker config, temporary run directory, and
  named transient Atlas container were absent. Because database/object storage was tmpfs
  inside the removed containers, their disposable database and bucket bytes
  were removed with those containers.
- The three integration output logs remain as QA evidence; no credentials are
  present in this committed report. No user DB, bucket, volume, container, VM,
  Vitasil service or persistent data was changed.

At this review, `df -h .` showed `13 GiB` free, below the recorded `14 GiB`
threshold for another local disposable Compose run. This does not invalidate
the completed run; no duplicate run was started. The tracked working tree at
the start of this reconciliation was clean at `f09c5dc`; existing user-owned
untracked files were preserved.
