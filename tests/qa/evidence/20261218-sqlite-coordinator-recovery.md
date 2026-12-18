# SQLite Coordinator and upload recovery

Run 20261218-a1, local isolated SQLite databases and private filesystem
directories created with Go `t.TempDir`. No production database, container,
bucket, participant files or credentials were used. Tests used two CPU threads
and a 40 ms SQLite busy timeout for contention. The external Core checkout and
the `dev_v2` embedded Core were checked independently.

## Independent scenarios

| Input | Expected result | Observed |
| --- | --- | --- |
| Claim while SQLite writer is held | Explicit SQLite busy classification | PASS |
| Brief writer lock during polling | Coordinator remains ready | PASS |
| Renew with writer held beyond request deadline | Context deadline respected | PASS |
| Brief lock across instance heartbeat | Lease recovers before expiry | PASS |
| Brief lock during task lease extension | Task completes | PASS |
| Brief lock during completion | Completion persists | PASS |
| Brief lock during failure recording | Failure persists | PASS |
| Lock exceeds task lease | Handler canceled, unsafe work fenced | PASS |
| Lock exceeds instance lease, then reopen database | Runtime fails closed; saved workflow and bytes survive; replay reuses identity | PASS |
| Inject heartbeat deadline with secret canary | Fatal log contains operation and cause without canary | PASS |
| Inject task claim error with secret canary | Fatal log identifies pool and operation without canary | PASS |
| Six synthetic uploads and six workflows with polling, then restart | Workflows complete; files persist and same file keys replay | PASS |
| Interrupt upload after writing bytes, before commit | Same key recovers; changed descriptor/body conflicts; abandoned object is cleaned | PASS |

Denominator 13 independent scenarios, 13/13 passed in both Core versions.
The upload concurrency test retries explicit busy errors with the same keys
and fresh readers within its deadline. Restart is an orderly close/reopen
within the test process. Synthetic bytes are not real video. These checks do
not exercise the Uspilight deployment or its HTTP endpoints, abrupt process
kill, Fedora SELinux, PostgreSQL, or S3.

## Commands and results

- External Core, `GOWORK=off`: `go test -count=1 ./...`,
  `go vet ./...`, `go build ./...` passed.
- External Core: `go test -race -count=1 ./application/coordination
  ./infrastructure/sqlite ./presentation` passed, 3/3 packages.
- `dev_v2/core`: `go test -overlay=$O -count=1 ./...`,
  `go vet -overlay=$O ./...`, `go build ./...` passed.
- `dev_v2/core`: `go test -race -overlay=$O -count=1
  ./application/coordination ./infrastructure/sqlite ./presentation` passed,
  3/3 packages. `$O` was produced by `python3 tests/go-overlay.py`.
- `go test -overlay=$O -count=1 ./...` passed from each of
  `engines/forms`, `engines/loader`, `engines/router`.
- `go build -tags=full ./...` passed from `main`.

The production incident's exact cause remains unconfirmed because the
original detailed logs and deployed revision were not available. The tests
reproduce a Core failure mode matching the reported generic message.
