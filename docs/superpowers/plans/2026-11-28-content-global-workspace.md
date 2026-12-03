# Content independent workspace implementation

## Goal

Make the editorial model and content records independent of website snapshots,
while keeping placement selection tied to stable page and placement IDs. A locale
publication captures the locale's records and all page selections as one immutable
revision, then triggers durable rebuilds for the affected active routes.

## Agreed invariants

- The data model, records, drafts, publication pointer, and history are global to
  the system and partitioned by locale.
- Content opens and edits after locale selection without a page or snapshot.
- Placement selection uses `(page_id, locale, placement_id, input_key)`; snapshot
  projections are read-only validation input and never the persistence identity.
- Removed placements keep their selections as orphaned data with a warning;
  restoring the stable placement ID makes the mapping active again.
- One locale publication atomically captures records and all selections, protected by the locale workspace revision, then
  rebuilds all impacted active routes without requiring a structural snapshot.
- Legacy snapshot-scoped selections are discarded during the explicit clean
  transition. Global content records, drafts, publication history, and delivery
  intents are preserved.
- Website snapshots remain structural and do not wait for Content initialization
  or fork Content state.

## Implementation sequence

1. Trace and reproduce the current Content workspace 503; add a regression test
   at the failing boundary before changing behavior.
2. Update the Content specification, HTTP/OpenAPI contracts, acceptance matrix,
   and active TODO to the agreed system/page identity model.
3. Refactor Content domain, repository, Core engine-data namespace, and typed
   composition operations so locale workspaces are global and page selections
   are keyed by `page_id`; reset legacy snapshot-selection records safely.
4. Separate global workspace endpoints from page-selection endpoints. Load the
   global workspace without a snapshot; load optional page projections only for
   the placement workflow.
5. Make publication/history/restore operate on locale-wide immutable state and
   all page selections; update durable delivery and active-route fan-out inputs.
6. Update Admin API types/hooks and Content UI: independent records/history,
   optional page/placement selection, orphan warnings, and locale-wide publish.
7. Run relevant module tests first, then full Go/frontend checks and isolated
   PostgreSQL/S3/browser acceptance. Repair and rerun failures; record evidence
   in `docs/QA_REPORT.md` and close only verified TODO items.

## Acceptance focus

- Empty and populated Content workspaces load without any Website snapshot.
- Stable page/placement mappings survive structural snapshot changes; removed
  placements remain visible and recover when the ID returns.
- Multiple pages' selection drafts publish atomically with the locale's records;
  failed route rebuilds preserve each prior route target and can be retried.
- Legacy snapshot-selection rows are removed without touching global records or
  publication history.
- Locale isolation, CAS/idempotency, permissions, media validation, and runtime
  projection remain enforced.
