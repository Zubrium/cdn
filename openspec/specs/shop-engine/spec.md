## Purpose

Define GitHub feature discovery, imports and update review.

## Detailed contract

### Ownership and boundaries

Shop owns GitHub source registrations, discovered releases, per-feature update policies,
provenance, import receipts and review proposals. Store versioned records in a Shop-scoped
Core engine-data namespace. Website remains the authority for feature builds, ZIP validation,
dependency locks and page snapshots. Manual Website ZIP imports remain available and have
independent provenance. Core code and schemas remain unchanged.

All cross-component work is executed through registered, statically scoped DataBus operations
inside Coordinator workflows. A composition-owned timer triggers due checks through Shop's
scoped interface; due times and in-flight receipts are persisted and CAS protected. Restart
reconciles outstanding workflows. No client chooses operation IDs, service credentials,
storage paths or network destinations. Core owns files; Coordinator owns retries and leases.

### GitHub source

Register a GitHub repository by owner/name, resolve and retain its immutable repository ID
and installation ID, and verify installation access. Public and private repositories use
a configured GitHub App with read-only Contents permission. App ID and private key are
provided by deployment configuration and secret files. Never expose tokens or keys to Admin.
Repository rename is reconciled by ID. An operator can disable or remove a source without
deleting imported Website builds. Only one GitHub source owns a feature key; ownership
transfer is explicit and audited. Manual Website versions remain independent.

Poll published non-draft releases at the configured interval, including pagination, and
allow an explicit check. Stable releases are the default; prereleases require an explicit
channel. Each release has exactly one feature-shop.json asset and named ZIP assets. A
missing or invalid manifest is reported for that release. A source with no releases has an
empty catalog. Discover published feature keys from the union of valid release manifests.
An absent key in a later release does not delete the feature.

Manifest format 1 contains a features array. Every item has key, version (SemVer),
asset (exact release asset name), and sha256 (64 lowercase hexadecimal characters).
Reject duplicate key/version pairs, duplicate asset names, unknown fields, invalid
versions, ambiguous assets, oversized manifests and missing assets. The release tag need
not equal any feature version. Pin repository, release and asset IDs and archive digest.
Check the ZIP's Website manifest key/version against the release manifest before import.
The Website manifest remains authoritative for capabilities and dependencies.

The fetch worker uses the configured GitHub API and verified installation token.
It enforces request, response, redirect, byte and time limits. Only GitHub API and explicitly
allowed GitHub asset hosts are reachable; never forward credentials to a different origin.
Reject changed digests for an already observed key/version. Preserve imported builds on
upstream deletion or failure. A manually uploaded matching version is recognized by digest;
a different digest conflicts. Never replace an immutable build.

### Import and update

Manual Shop import selects a discovered release and features. Auto import is disabled per
feature until an operator enables a channel and explicit SemVer range. The UI proposes
patch-only. Choose the highest eligible version above the installed version, respecting
prerelease policy. Import independent features independently. Record outcomes per item.
Use stable idempotency keys derived from source, release, feature, version and digest.
Reconcile uncertain results against Website before retrying. Store the source file through
Core's scoped verified file capability and start Website's existing import workflow via
composition. Do not remove files still referenced by an import.

After an automatic import, generate a review proposal for every active page's latest ready
snapshot that uses the feature directly or in its pinned transitive dependency lock. Manual
imports may request the same preview. Proposals pin page/snapshot/revision, old and target
build digests, lock changes and parent dependencies. They never write a page or publish a
route. No automatic changes to Content, SEO, design or route targets.

Preview displays tree, arguments, bindings, slot and library changes. The operator may edit
the proposed configuration using the Website tree editor. Validate against exact target
manifests on the server without saving a snapshot. Preserve placement IDs and Content
selections. Explicitly show all changed dependency pins. Do not silently drop fields or
re-resolve unrelated locks. Reject invalid candidates until corrected. Inherited placements
are changed in their owning parent; preview descendants against the proposed parent and
apply parent first. A failed or unselected required parent blocks its descendants.

Confirmation creates one child snapshot per selected page with expected latest snapshot
and revision. A stale page returns conflict and requires a fresh preview. Independent pages
continue. Persist per-page outcomes and idempotent operation receipts. Build, prerender
and Router activation remain separate explicit operations.

### HTTP and permissions

Admin Shop routes under /api/admin/shop expose source list/create/update/disable, check,
release and feature catalog, import jobs, per-feature policies and preview list/detail,
validation and confirmation. Read requires features group level 1; mutations require level
2 and coordinator write for starting workflows. Use CAS revisions and idempotency keys for
mutations. Credentials and source identity come from trusted composition and authorization.
Expose bounded machine errors and per-item status. Preserve existing Website upload API.
Admin shows loading, empty, error, partial result and conflict states with unsaved guards.

### Acceptance

Cover multi-feature releases and independent versions, catalog pagination, empty and invalid
manifests, digest and ZIP identity conflicts, manual imports and ownership, GitHub access
revocation and rate limiting, polling/restart and duplicate delivery, partial import failure,
stable/prerelease ranges, direct and transitive previews, manual correction, inheritance
ordering, stale CAS, no implicit publication, and recovery after lost acknowledgements.
Run real Website ZIP validation and disposable workflow integration with a GitHub HTTP
fixture. Record independent input/result denominators and evidence.

### Interface and recovery notes

Shop configuration is exposed through the product resource schemas in Configuration RPC and applied by Crico.
Manual import requires an explicit `preview` choice. The scheduler always requests
review after an automatic import. Release scans are indexed by scan ID so a
partial scan cannot replace the last complete catalog. Source ownership is checked
again at import time. Observed key/version digests are global across ownership
transfers. A failed scheduled workflow is retried using a key derived from its
terminal receipt. Update fan-out uses a key cursor so completed imports cannot
shift the remaining work.

Deployment and operator instructions are in [Shop operations](../../../docs/shop-engine.md).

## Requirements

### Requirement: Release discovery

Shop MUST discover features from validated release manifests with independent feature versions.

#### Scenario: Release discovery

- **WHEN** a repository publishes multiple features in one release
- **THEN** the catalog records each verified key, version and asset digest

### Requirement: Immutable import

Shop MUST import verified ZIPs through Website and preserve existing immutable builds on conflict.

#### Scenario: Immutable import

- **WHEN** an existing key and version has a different digest
- **THEN** the import is rejected without replacing the build

### Requirement: Update review

Shop MUST create review proposals for affected pinned trees and require explicit confirmation before changing pages.

#### Scenario: Update review

- **WHEN** an operator confirms a proposal with a stale page revision
- **THEN** the page remains unchanged and the conflict is reported

### Requirement: Recovery

Shop MUST persist progress and reconcile uncertain workflow results before retrying.

#### Scenario: Recovery

- **WHEN** a worker loses an import acknowledgement
- **THEN** the next attempt checks the existing build before importing again
