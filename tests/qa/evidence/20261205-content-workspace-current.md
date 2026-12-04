# Content workspace — current checkout evidence

- Date: 2026-12-05
- Checkout: `readiness-20261123`, source base HEAD `f0653dfc52f5e9b70833d54ca22e22b26a6839d9`; r241 copied and verified this checkout with the CONTENT-006 worktree changes.
- Content extended ledger: **13/13 workspace scenarios PASS**. Both additional live HTTP/recovery inputs pass: dispatch-failure recovery in r237 and short-key Admin replay in r241. Formal Content ledger remains 5/5.
- Full Content readiness: **20/20 (100%)** = five formal scenarios, thirteen workspace scenarios, one live dispatch-recovery input, and one live Admin/PostgreSQL short-key replay (CONTENT-006).

## Current-checkout application and adapter tests

The verbose logs are retained under the ignored `output/e2e/mvp-20261205-content-unit/` directory.

| Inputs | Exact test evidence | Result |
| --- | --- | --- |
| CONTENT-WORKSPACE-001, 002 | `TestContentWorkspaceCanBeCreatedAndPublishedWithoutPageOrSnapshot`; `TestGlobalContentRecordsHistoryAndRestoreWithoutPage` | PASS, global locale workspace, records, immutable history and restore without page/snapshot. |
| CONTENT-WORKSPACE-003, 004 | `TestPageSelectionsSurviveSnapshotChangesAndShareStablePageScope`; `TestLocalePublicationIsSharedAcrossSnapshotsOfStablePage` | PASS, page selections survive a new snapshot while page/placement/input identity remains stable. |
| CONTENT-WORKSPACE-005 | `TestPageSelectionsAreReadByStablePageIDAndReportOrphans` | PASS, a current projection without the saved placement/input returns the retained selection as orphaned. |
| CONTENT-WORKSPACE-006 | `TestLocalePublicationCapturesSelectionsForEveryPage` | PASS, one publication history contains a record and selections from two pages; runtime projection stays page-scoped. |
| CONTENT-WORKSPACE-007 | `TestConcurrentPageSelectionSaveAndLocalePublicationUseOneCASWinner` with `go test -race` | PASS, one concurrent CAS wins, the other conflicts, and neither history nor selection state is partially committed. |
| CONTENT-WORKSPACE-010 | `TestCreateChildSnapshotAcceptsUntouchedContentRevisionZero` | PASS, Website creates a child snapshot when Content is still empty at revision zero. |
| Admin short-key adapter behavior | `TestWorkspacePublishAcceptsAndForwardsShortIdempotencyKeyReplay`; `TestContentPublicationTriggerKeyIsValidAndStable` | PASS for adapter acceptance/key stability; this does not replace the live Admin/PostgreSQL input below. |
| Delivery recovery contracts | `TestPublicationDeliveryReplaysAfterLostAcknowledgement`, `TestPublicationDeliveryContinuesPastUnconfirmedStart`, `TestPublicationDeliveryStartsAfterFullProfileActivation`, `TestConcurrentPublicationDeliveryConvergesOnOneRun`, `TestPublicationDeliveryRetriesDispatchFailureWithoutAcknowledging` | PASS, 5/5 targeted composition tests. |

## Disposable PostgreSQL/S3 inputs

| Run / scenario | Exact test and result | Resource isolation and cleanup |
| --- | --- | --- |
| `r233-contentrestart-20261205`, CONTENT-WORKSPACE-008 | `go test -count=1 -tags=publication_delivery_acceptance -overlay=<generated overlay> -run '^TestContentPublicationDeliveryRestart$' -v ./cmd/zubrium` from `main/`; PASS. Multiple persisted intents survive lost acknowledgement and Core restart; the same workflow identity is recovered while a newer publication is concurrently delivered. | `colima-codex-r153-uipol`; project `website-qa-r233-contentrestart-20261205`; PostgreSQL `55474`, DB `zubrium_core_qa_platform` plus `zubrium_core_qa_owner_result_r233-contentrestart-20261205`; MinIO `59145/59146`, bucket `zubrium-core-qa-r233-contentrestart-20261205`; tmpfs, no named volumes. [Cleanup](../../../output/e2e/mvp-20261205-r233-contentrestart-20261205/cleanup-verification.txt). |
| `r235-contentlegacy-20261205`, CONTENT-WORKSPACE-009 | `go test -count=1 -tags='full,website_acceptance' -overlay=<generated overlay> -run '^TestContentStartupRemovesOnlyLegacySnapshotSelectionsOnDisposablePostgres$' -v ./cmd/zubrium` from `main/`; PASS. Only legacy snapshot-scoped selection/index keys are removed; global workspace, history, publication intent and unrelated data remain. | `colima-codex-r153-uipol`; project `website-qa-r235-contentlegacy-20261205`; PostgreSQL `55476`, DB `zubrium_core_qa_platform` plus `zubrium_core_qa_owner_result_r235-contentlegacy-20261205`; MinIO `59149/59150`, bucket `zubrium-core-qa-r235-contentlegacy-20261205`; tmpfs, no named volumes. [Cleanup](../../../output/e2e/mvp-20261205-r235-contentlegacy-20261205/cleanup-verification.txt). |
| `r237-contentretry-20261205`, CONTENT-WORKSPACE-011/013 and live dispatch-failure recovery | `go test -count=1 -tags=publication_delivery_acceptance -overlay=<generated overlay> -run '^TestPublicationActivationDrainsPersistedIntentOnDisposableCore$' -v ./internal/composition` from `main/`; PASS. A controlled failure before Coordinator Start leaves the persisted intent pending and one durable failed publication run; activation retries with the same idempotency identity, starts the workflow once, acknowledges the intent, and leaves one durable run. | `colima-codex-r153-uipol`; project `website-qa-r237-contentretry-20261205`; PostgreSQL `55478`, DB `zubrium_core_qa_platform` plus `zubrium_core_qa_owner_result_r237-contentretry-20261205`; MinIO `59153/59154`, bucket `zubrium-core-qa-r237-contentretry-20261205`; tmpfs, no named volumes. [Run log](../../../output/e2e/mvp-20261205-r237-contentretry-20261205/content-activation-retry.log), [cleanup](../../../output/e2e/mvp-20261205-r237-contentretry-20261205/cleanup-verification.txt). |
| `r237-contentretry-20261205`, CONTENT-WORKSPACE-012 | `go test -count=1 -tags=publication_delivery_acceptance -overlay=<generated overlay> -run '^TestPublicationWithoutLocaleTargetKeepsPersistedContentIntentPending$' -v ./internal/composition` from `main/`; PASS. A persisted `fr-FR` intent with only an `en-US` Router target remains pending and creates no publication run or acknowledgement. | Same fresh run and exact resource inventory as above; [run log](../../../output/e2e/mvp-20261205-r237-contentretry-20261205/content-no-target.log). |

The r237 run used `TMPDIR` under its checkout-mounted run directory so the disposable Atlas container could read Core's staged migration files. An earlier attempt with the host's macOS `/var/folders` temp path failed before assertions; no scenario pass was credited from that attempt. r236/r237 containers, networks, listeners, named-volume filters and run-private env/config/Atlas wrapper paths are absent after cleanup.

## Live Admin/PostgreSQL short-key input

CONTENT-006 passed in r241 on the disposable full-profile target. The test used the Admin cookie/CSRF flow, published global `en-US` Content with a one-character `Idempotency-Key`, replayed the identical request, verified a single workspace/publication revision advance and exactly one successful durable Coordinator publication workflow, then checked for delayed duplicates. [Run evidence](20261205-r241-content-shortkey.md); [Playwright log](../../../output/e2e/r241-contentshort-20261205/playwright.log); [cleanup verification](../../../output/e2e/r241-contentshort-20261205/cleanup-verification.txt).
