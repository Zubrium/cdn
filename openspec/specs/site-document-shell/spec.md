## Purpose

Определяет действующие требования и границы контракта «Site document shell».

## Детальные требования

### Site document shell

#### Purpose and ownership

`SiteDocumentShell` is the one system-wide document layout used by every Website page build. Website also stores an independent full shell snapshot inside each page-template revision. A template's shell is not a live reference and is not part of a page snapshot: creating or applying a template changes only page configuration. A separate explicit Admin action can copy the template's exact shell snapshot into the global shell draft; publishing that draft remains a separate action. Core remains the only persistence gateway. Website owns shell revisions and validates file references; Composition supplies configured publication targets and routes durable publication work through Coordinator.

The shell is a visual, typed tree. It is not arbitrary HTML, a Go template, JavaScript, or CSS source. Its configuration has `format_version: 1`, an ordered `head` list, and an ordered `body` tree. It may contain only validated element, text, system metadata, asset, and placement nodes. The built-in standard shell is explicit revision `0`; its digest is part of every build input until an operator saves a revision.

#### Document structure

The renderer always emits one HTML5 doctype and exactly one `<html>`, `<head>`, and `<body>`. The shell controls the ordered contents of head and body. The browser locale supplies the root `lang`; document identity and render metadata remain system-owned.

Head node kinds are:

- `seo`: required exactly once. It renders page-specific title, description, robots, and Open Graph fields from the existing per-page SEO metadata.
- `meta`: a static `name` or `property` plus `content`; it cannot set charset, CSP, refresh, or another system-owned directive.
- `stylesheet`: a Core `file_id` whose immutable bytes pass the CSS media-type and size checks.
- `script`: a Core `file_id` whose immutable bytes pass the JavaScript media-type and size checks. Scripts are external, module scripts with server-generated SRI; inline code and visitor-controlled script URLs are prohibited.
- `icon`: a Core `file_id` and accessible text alternative for a same-artifact icon link.

Charset, viewport, CSP, route-scoped runtime assets, lifecycle bootstrap, and page SEO values are emitted by the renderer. The shell can place its `seo` node among custom head entries, but cannot remove the required node, write CSP, change the runtime ABI, or provide an external resource URL. Domains, canonical hosts, and public CORS remain the external proxy's responsibility.

Body nodes are allowlisted semantic elements, text, same-origin media references, and system placement markers. Exactly one main-placement marker must be inside the single `<main>` element; exactly one outside-placement marker must occur in the body. These markers emit the existing ordered, independent feature lifecycle roots without introducing nested feature placements. Renderer-owned placement identity and hydration attributes cannot be authored or overridden by the shell.

Element and attribute allowlists reject scripts, inline event handlers, inline style, `base`, `iframe`, forms, embedded objects, duplicate IDs, reserved lifecycle attributes, unsafe URL schemes, malformed trees, excessive depth, excessive node count, and oversized payloads. Runtime/CSP attributes are immutable. Media references must be readable by the Website service and are copied into each immutable route artifact through Core; the artifact contains route-scoped paths, checksums, content types, and SRI metadata, never a public Core file ID.

#### Revision and publication behavior

The system shell is stored in Website's system-scoped Core module-data namespace. Each save uses `If-Match`/expected revision CAS, validates the complete tree and every media reference, and records an immutable revision with a digest. A failed validation or stale CAS writes nothing. Page snapshots do not contain the global shell. A page-template revision contains its own complete shell tree and digest; it does not point at a global shell revision after creation.

Saving creates a draft revision; it does not change any active Router target. An explicit publish request pins one exact saved revision and starts a durable Coordinator workflow over the configured `(route_id, page_snapshot_id, locale)` targets. The client cannot choose targets. Every target builds a route-specific immutable artifact using the pinned shell revision and activates it with Router CAS. One target's failure does not stop sibling targets. Existing artifacts stay active until their individual CAS succeeds; a run may therefore report partial progress and can retry failed targets. A later shell save cannot alter an in-flight publish's pinned revision.

Immediately before Router CAS, the activation handler re-reads Website's published `(revision, digest)` pointer and rejects an artifact whose shell pin has since been superseded. The activation still uses the immutable revision selected by its durable run; it never substitutes the latest shell into an in-flight render.

Build input identity includes the shell revision and digest, configuration, and checksums of all referenced immutable assets. The exact shell revision is included in the persisted build record and render plan. Rebuilds never resolve a floating shell revision during worker execution. Changing the shell asset, configuration, or revision produces a distinct build identity.

The built-in standard shell is versioned as revision `0` and reproduces the current document semantics: charset, viewport, page SEO, CSP, one main landmark, main/outside feature roots, and the hydration bootstrap. It is read-only; the first successful save creates revision `1`.

#### Admin workflow

The Website workspace exposes `Оболочка сайта` for the global draft and an `Оболочка` tab inside each page-template editor. Both use the same visual builder for ordered head entries and a semantic body tree, with accessible controls and an immediate local structure preview. A new template starts from the loaded global draft; subsequent template edits are independent. The template editor has a distinct preview-and-confirm action to copy its pinned shell snapshot to the global draft using the current draft revision. That action never publishes. The global shell editor retains loading, empty, validation, save, conflict, publish-progress, partial-result, and retry states. Page SEO remains in the per-page editor. The builder does not ask for arbitrary JSON, template expressions, CSS, JavaScript, or domain names.

The editor uses the existing media picker for icons, images, stylesheets, and approved scripts. Cancellation, access denial, missing media, type mismatch, and failed lookup preserve the previous selection. Unsaved changes and destructive/replacement actions use the existing confirmation patterns. Keyboard reorder controls remain available for every ordered list/tree operation.

#### Acceptance

- The revision-0 standard shell produces byte-equivalent semantic structure to the current renderer, including single-main and hydration markers.
- A valid custom shell can reorder safe head entries, add/remove body nodes, place system feature roots, add local CSS/JS/media assets, and render page SEO with correct contextual escaping and SRI.
- Missing/duplicate SEO, missing or duplicated placement markers, invalid tree structure, unsafe tags/attributes/URLs, external resource URLs, revoked/inaccessible files, wrong MIME, oversized/deep trees, and duplicate IDs fail before artifact or shell writes.
- Shell save covers create-at-zero, CAS update, stale conflict, immutable revision read, idempotency, and concurrent edit behavior.
- Build input and plan pin an exact shell revision/digest and verified asset bytes; a changed draft cannot change a queued build or publication.
- Explicit publish uses only configured targets, creates durable per-target build/CAS work, preserves the active artifact on failed targets, reports partial success, and retries failed targets without re-resolving the pinned revision.
- If a newer shell is published after an older pinned route artifact has been produced but before its Router CAS, the older activation fails as stale and leaves the route's active artifact and slot revision unchanged. This check is required at the activation boundary regardless of whether the newer publication lands during rendering or between render completion and activation.
- Admin browser acceptance covers visual tree/head editing, media selection/cancel/error, accessibility/keyboard, unsaved changes, preview, publication progress, partial failure, and retry against a disposable or mocked API.
- A template stores an independent exact shell snapshot; editing or deleting the template does not update pages already created from it.
- Applying page structure to one or more pages does not write or publish the global shell.
- Copying a template shell to the global draft is previewed, confirms the exact template revision, saves by the current shell-draft CAS, and never starts publication; stale draft conflicts leave the draft unchanged.
- Template records without a valid shell or with an unknown format are rejected. Reading and startup never migrate records.

## Requirements

### Requirement: Site document shell

Система MUST обеспечивать следующее поведение: Настроенные targets пересобираются явно, старые артефакты сохраняются до переключения. Полный контракт и ограничения приведены в разделе «Детальные требования».

#### Scenario: Проверка контракта

- **WHEN** Оператор публикует новую оболочку
- **THEN** Настроенные targets пересобираются явно, старые артефакты сохраняются до переключения
