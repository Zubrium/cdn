// Types mirror the authoritative Go API contract. Timestamps are RFC 3339
// strings in UTC, IDs are UUID strings and nullable fields may be null.

import type { FeatureTokenDefinition, StructuredDesignSystem } from "@/domains/design-system/types";

export type JsonValue =
  | string
  | number
  | boolean
  | null
  | JsonValue[]
  | { [key: string]: JsonValue };

export type JsonObject = { [key: string]: JsonValue };

export interface DesignFont {
  family: string;
  mediaId: string;
  weight: string;
  style: "normal" | "italic";
  unicodeRange?: string;
}

export type GroupLevel = 0 | 1 | 2;
export type MediaStatus = "processing" | "ready" | "failed" | "deleted";

export interface ApiErrorDetail {
  path?: string;
  code?: string;
  message: string;
}

export interface ApiErrorPayload {
  code: string;
  message: string;
  details?: ApiErrorDetail[];
  request_id?: string;
}

export interface ListResponse<T> {
  items: T[];
  next_cursor: string | null;
}

export type AsyncOperationState = "queued" | "running" | "succeeded" | "failed" | "cancelled";
export type CoordinatorWorkflowState = AsyncOperationState;
export type FeatureImportState = AsyncOperationState;

export interface WebsiteFeatureImport {
  id: string;
  source_file_id: string;
  feature_id?: string;
  version?: string;
  file_set_id?: string;
  state: FeatureImportState;
  error_code?: string;
  source_deleted: boolean;
  created_at: string;
  updated_at: string;
}

export interface WebsiteFeatureVersion {
  feature_id: string;
  version: string;
  /** JSON manifest encoded as base64 by Go's []byte JSON representation. */
  manifest: string;
  file_set_id: string;
  files: Record<string, string>;
  digest: string;
  artifact_size: number;
  created_at: string;
  state: string;
}

export interface WebsiteFeatureVersionPage {
  items: WebsiteFeatureVersion[];
  next_cursor?: string | null;
}

export type WebsiteSnapshotState = "provisioning" | "ready" | "failed";

export interface WebsiteSnapshot {
  id: string;
  page_id: string;
  parent_id?: string;
  parent_name?: string;
  parent_sequence?: number;
  name: string;
  sequence: number;
  content_revision?: number;
  digest?: string;
  created_at?: string;
  created_by_name?: string;
  warnings?: string[];
  creation_summary?: SnapshotCreationSummary;
  revision: number;
  feature_pins: Record<string, string>;
  state: WebsiteSnapshotState;
  payload?: WebsiteSnapshotPayload;
}

export interface WebsiteSnapshotPayload {
  config: SiteConfig;
  metadata: SiteMetadata;
  designSystem?: StructuredDesignSystem;
}

export interface WebsiteSnapshotPage {
  items: WebsiteSnapshot[];
  next_cursor: string | null;
}

export type WebsitePageLifecycleState = "active" | "retiring" | "retired";
export type WebsitePageRetirementState = "queued" | "running" | "succeeded" | "retryable_failed";
export type WebsitePageRetirementRouteState = "pending" | "removed" | "retryable_failed";

export interface WebsitePage {
  id: string;
  name: string;
  template_enabled: boolean;
  revision: number;
  lifecycle_state: WebsitePageLifecycleState;
  retirement_job_id?: string;
  latest_snapshot_id: string;
  latest_snapshot_state: WebsiteSnapshotState;
  created_at: string;
}

export interface FeatureTreePlacement {
  id: string;
  parent_id: string;
  slot: string;
  feature: { key: string; version: string; digest: string };
  mode: FeatureRenderMode;
  arguments: JsonObject;
  bindings: JsonObject;
  policy: { insert_slots: string[]; argument_paths: string[]; binding_paths: string[] };
}

export interface FeaturePageConfig {
  format_version: 4;
  page: { id: string; name: string };
  tree: { placements: FeatureTreePlacement[] };
  dependency_lock?: Array<{ key: string; version: string; digest: string; api_version: string }>;
  inheritance?: {
    parent: { page_id: string; snapshot_id: string; revision: number };
    edits: {
      inserts: Array<{ placement: FeatureTreePlacement; before_id?: string }>;
      overrides: Array<{ placement_id: string; area: "arguments" | "bindings"; path: string; value: JsonValue }>;
    };
  };
}

export interface WebsitePageRetirementRoute {
  route_id: string;
  state: WebsitePageRetirementRouteState;
  error_code?: string;
}

export interface WebsitePageRetirement {
  id: string;
  page_id: string;
  state: WebsitePageRetirementState;
  routes: WebsitePageRetirementRoute[];
}

export interface WebsitePagePage {
  items: WebsitePage[];
  next_cursor?: string | null;
}

interface WebsitePageTemplateConfigurationFields {
  payload: {
    config: Omit<SiteConfig, "pages"> & { pages: [Omit<SitePage, "kind">] };
    metadata: SiteMetadata;
  };
  feature_pins: Record<string, string>;
  placement_slots?: Array<{ id: string; label: string }>;
  custom_fields: PageCustomFields;
}

export interface WebsitePageTemplateConfiguration extends WebsitePageTemplateConfigurationFields {
  schema_version: 3;
  document_shell: SiteDocumentShell;
}

export interface WebsitePageTemplateLegacyConfiguration extends WebsitePageTemplateConfigurationFields {
  schema_version: 2;
  document_shell?: never;
}

export type WebsitePageTemplateStoredConfiguration = WebsitePageTemplateConfiguration | WebsitePageTemplateLegacyConfiguration;

export type PageCustomFieldKind = "text" | "textarea" | "number" | "boolean" | "select" | "url";

export interface PageCustomFieldOption {
  value: string;
  label: string;
}

export interface PageCustomFieldDefinition {
  key: string;
  label: string;
  type: PageCustomFieldKind;
  required?: boolean;
  options?: PageCustomFieldOption[];
}

export interface PageCustomFields {
  schema: PageCustomFieldDefinition[];
  values: Record<string, string | number | boolean>;
}

export interface WebsitePageTemplate {
  id: string;
  name: string;
  description: string;
  revision: number;
  digest: string;
  configuration: WebsitePageTemplateStoredConfiguration;
  updated_at: string;
}

export interface WebsitePageTemplatePage {
  items: WebsitePageTemplate[];
  next_cursor?: string | null;
}

export interface WebsiteBuild {
  id: string;
  snapshot_id: string;
  route_id: string;
  route_revision: number;
  locale: string;
  locale_catalog_revision: number;
  input_digest: string;
  state: string;
  artifact_manifest_file_id?: string;
  error_code?: string;
  created_at: string;
  updated_at: string;
}

export type SiteDocumentShellHeadNode =
  | { kind: "seo" }
  | { kind: "meta"; name?: string; property?: string; content: string }
  | { kind: "stylesheet" | "script"; file_id: string }
  | { kind: "icon"; file_id: string; alt: string };

export type SiteDocumentShellBodyNode =
  | { kind: "element"; tag: string; attributes?: Record<string, string>; children?: SiteDocumentShellBodyNode[] }
  | { kind: "text"; text: string }
  | { kind: "image"; file_id: string; alt: string; width?: number; height?: number }
  | { kind: "main_placements" }
  | { kind: "outside_placements" };

export interface SiteDocumentShell {
  format_version: 1;
  head: SiteDocumentShellHeadNode[];
  body: SiteDocumentShellBodyNode[];
}

export interface WebsiteDocumentShell {
  draft_revision: number;
  draft_digest: string;
  published_revision: number;
  published_digest: string;
  configuration: SiteDocumentShell;
  updated_at?: string;
}

export interface WebsiteDocumentShellPublicationTarget {
  route_id: string;
  locale: string;
  state: "pending" | "running" | "built" | "success" | "failed";
  build_id?: string;
  artifact_manifest_file_id?: string;
  error_code?: string;
}

export interface WebsiteDocumentShellPublicationRun {
  run_id: string;
  revision: number;
  digest: string;
  locale: string;
  workflow_started: boolean;
  state: "starting" | "pending" | "running" | "built" | "success" | "failed";
  error_code?: string;
  targets: WebsiteDocumentShellPublicationTarget[];
}

export interface WebsiteDocumentShellPublication {
  revision: number;
  digest: string;
  runs: WebsiteDocumentShellPublicationRun[];
}

export interface WebsiteDocumentShellPublicationAccepted {
  shell: WebsiteDocumentShell;
  publication: WebsiteDocumentShellPublication;
}

export interface WebsiteMediaJob {
  id: string;
  source_file_id: string;
  profile_digest: string;
  processor_version: string;
  state: "queued" | "running" | "ready" | "retryable_failed" | "rejected" | "cancelled";
  outputs?: Record<string, string>;
  error_code?: string;
  created_at: string;
  updated_at: string;
}

export type FormFieldDefinition =
  | { type: "text" | "email"; required: boolean; min_length?: number; max_length?: number; pattern?: string }
  | { type: "number"; required: boolean; minimum?: number; maximum?: number }
  | { type: "boolean"; required: boolean }
  | { type: "select"; required: boolean; options: string[] }
  | { type: "file"; required: boolean; max_files: number; max_file_bytes: number; allowed_content_types: string[] };

export interface FormSchema {
  id: string;
  key: string;
  version: number;
  fields: Record<string, FormFieldDefinition>;
  revision: number;
}

export interface FormSubmissionFilter {
  key?: string;
  state?: string;
}

export interface FormSubmission {
  id: string;
  form_id: string;
  schema_version: number;
  state: string;
  values: Record<string, unknown>;
  created_at: string;
  revision: number;
}

export interface RouterCoreFileRouteTarget {
  kind: "core-file";
  file_id: string;
  disposition: "inline" | "attachment";
}

export interface RouterStaticSiteArtifactRouteTarget {
  kind: "static-site-artifact";
  default_locale: string;
  locale_targets: RouterLocaleArtifactTarget[];
}

export interface RouterLocaleArtifactTarget {
  locale: string;
  artifact_manifest_file_id: string;
}

export type RouterRouteTargetFile = RouterCoreFileRouteTarget | RouterStaticSiteArtifactRouteTarget;

export interface RouterRouteTargetOperation {
  kind: "registered-operation";
  operation_id: string;
  operation_config: Record<string, unknown>;
}

export type RouterRouteTarget = RouterRouteTargetFile | RouterRouteTargetOperation;
export type RouterRouteMatch = "exact" | "prefix";

export interface RouterRoute {
  id: string;
  path: string;
  match: RouterRouteMatch;
  target: RouterRouteTarget;
  state: string;
  revision: number;
  created_at: string;
  updated_at: string;
}

export interface RouterRoutePage {
  items: RouterRoute[];
  next_cursor?: string;
}

export interface RouterRouteCleanupPreview {
  token: string;
  route_count: number;
  idempotency_receipt_count: number;
  max_atomic_records: number;
  can_clear: boolean;
}

export interface RouterRouteCleanupResult {
  route_count: number;
  idempotency_receipt_count: number;
  remaining_route_count: number;
  remaining_idempotency_receipt_count: number;
  next_token: string;
  complete: boolean;
}

export interface RouterPublicOperation {
  id: string;
  contract_version: number;
  methods: string[];
  max_request_bytes: number;
  allowed_content_types: string[];
}

export interface RouterPublicOperationPage {
  items: RouterPublicOperation[];
}

export interface CoordinatorWorkflowSummary {
  id: string;
  owner_engine_id: string;
  state: CoordinatorWorkflowState;
  task_count: number;
  created_at: string;
  updated_at: string;
}

export interface CoordinatorWorkflowPage {
  items: CoordinatorWorkflowSummary[];
  next_cursor: string | null;
}

export interface CoordinatorWorkerReference {
  component_id: string;
  operation_id: string;
  contract_version: number;
}

export type CoordinatorTaskKind = "worker" | "join";

export interface CoordinatorTask {
  id: string;
  workflow_id: string;
  kind: CoordinatorTaskKind;
  worker?: CoordinatorWorkerReference;
  parent_task_id?: string;
  depends_on: string[];
  emission_key?: string;
  state: CoordinatorWorkflowState | "skipped";
  attempts: number;
  max_attempts: number;
  available_at: string;
  lease_until?: string;
  error_code?: string;
  created_at: string;
  updated_at: string;
}

export interface CoordinatorTaskPage {
  items: CoordinatorTask[];
  next_cursor?: string;
}

export interface CoordinatorWorkflowDetail {
  workflow: Omit<CoordinatorWorkflowSummary, "task_count"> & { root_task_id: string };
  tasks: CoordinatorTaskPage;
}

export interface CoordinatorWorkflowPermissions {
  can_retry_tasks: boolean;
}

export interface Principal {
  id: string;
  name: string;
  active: boolean;
  can_manage_administrators: boolean;
  group_access: Record<string, GroupLevel>;
}

export interface Credential {
  id: string;
  principal_id: string;
  created_at: string;
  expires_at: string | null;
  revoked_at: string | null;
}

export interface CreatedPrincipal {
  id: string;
  name: string;
  credential: string;
}

export interface IssuedCredential {
  id: string;
  principal_id: string;
  credential: string;
  expires_at?: string | null;
}

export interface AccessGroup {
  key: string;
  active: boolean;
  level: GroupLevel;
}

export type MediaSchemaKind = "arguments" | "dataInputs";

type MediaRenditionTarget =
  | { snapshotId: string; placementId: string; featureKey?: never; featureVersion?: never }
  | { featureKey: string; featureVersion: string; snapshotId?: never; placementId?: never };

export type MediaRenditionScope = MediaRenditionTarget & { schemaKind: MediaSchemaKind };
export type MediaRenditionContext = MediaRenditionScope & { fieldPath: string };
export type CreateMediaDerivativeInput = {
  schema_kind: MediaSchemaKind;
  field_path: string;
  source_file_id: string;
} & (
  | { snapshot_id: string; placement_id: string; feature_key?: never; feature_version?: never }
  | { feature_key: string; feature_version: string; snapshot_id?: never; placement_id?: never }
);

export interface FileLimits { maxBytes: number; partBytes: number; maxUploadParts: number }
export interface FileUploadPart { number: number; size: number; sha256: string }
export interface FileUploadSession { id: string; fileId?: string; partSize: number; state: "uploading" | "committing" | "committed" | "aborted"; expiresAt: string; parts: FileUploadPart[] }
export interface FileSet {
  id: string;
  namespace: string;
  name: string;
  managementGroup: string;
  revision: number;
  createdAt: string;
  updatedAt: string;
}
export interface Media {
  revision: number;
  sha256?: string;
  groups?: string[];
  id: string;
  object_key?: string;
  original_filename: string;
  content_type: string;
  size_bytes: number;
  status: MediaStatus;
  variants: Record<string, string>;
  uploaded_by?: string;
  created_at: string;
  updated_at: string;
}

export interface MediaListParams {
  status?: MediaStatus | "";
  type?: "image" | "video" | "pdf" | "";
  q?: string;
  created_from?: string;
  created_to?: string;
  min_size?: number;
  max_size?: number;
  sort?: MediaSort | "";
  limit?: number;
  cursor?: string | null;
}

export type MediaSort = "new" | "old" | "name" | "size_desc" | "size_asc";

export type FeatureRenderMode = "prerender" | "client";

export interface FeatureComposition {
  ui: boolean;
  document: boolean;
  modes: FeatureRenderMode[];
  slots: Array<{ id: string; accepts: string[]; min: number; max: number }>;
  library_api?: string;
  exports: string[];
  dependencies?: Array<{ key: string; range: string; api_version: string }>;
}

export interface FeatureManifest {
  designTokens?: FeatureTokenDefinition[];
  formatVersion: 3;
  key: string;
  name: string;
  version: string;
  engineApi: string;
  runtime?: JsonObject;
  slots: string[];
  composition: FeatureComposition;
  arguments: JsonObject;
  dataInputs: DataInputPort[];
}

export type DataModelFieldType = "text" | "longText" | "integer" | "number" | "boolean" | "date" | "dateTime" | "url" | "email" | "enum" | "media";

export interface DataInputField {
  path: string;
  type: DataModelFieldType;
  values?: string[];
  profile?: Record<string, JsonValue>;
}

export interface DataInputPort {
  key: string;
  kind: "scalar" | "record" | "collection";
  type?: DataModelFieldType;
  values?: string[];
  profile?: Record<string, JsonValue>;
  fields?: DataInputField[];
}

export interface DataInputFieldBinding {
  inputPath: string;
  fieldId: string;
}

export interface DataInputLookupBinding {
  argument: string;
  fieldId: string;
}

export interface DetailSEOFieldBindings {
  titleFieldId?: string;
  descriptionFieldId?: string;
  ogTitleFieldId?: string;
  ogDescriptionFieldId?: string;
  ogImageFieldId?: string;
}

export interface DataInputBinding {
  inputKey: string;
  entityId: string;
  fieldId?: string;
  fields?: DataInputFieldBinding[];
  lookup?: DataInputLookupBinding;
  detailSEO?: DetailSEOFieldBindings;
}

export interface DataModelField {
  id: string;
  key: string;
  name: string;
  type: DataModelFieldType;
  unique?: boolean;
  options?: string[];
}

export interface DataModelEntity {
  id: string;
  key: string;
  name: string;
  cardinality?: "many" | "singleton";
  fields: DataModelField[];
}

export interface DataModel {
  formatVersion: 1;
  entities: DataModelEntity[];
  positions?: Record<string, { x: number; y: number }>;
}

export interface ContentModel {
  version: 1;
  modelRevision: number;
  digest: string;
  dataModel: DataModel;
}

export interface FeatureBuild {
  id: string;
  featureId: string;
  key: string;
  name: string;
  version: string;
  schemaVersionId: string;
  digest: string;
  artifactSize: number;
  manifest: FeatureManifest;
  createdAt: string;
}

export interface FeatureArgumentRouteBinding {
  mode: "path";
  path: string;
  routeId?: string;
  formId?: string;
  schemaVersion?: number;
}

export interface FeatureArgumentBinding {
  source: "literal" | "path" | "query" | "route";
  value?: JsonValue;
  pathArg?: string;
  queryKey?: string;
  route?: FeatureArgumentRouteBinding;
}

export interface SitePlacement {
  id: string;
  build: { featureKey: string; version: string };
  slot: string;
  arguments?: Record<string, FeatureArgumentBinding>;
  detailLink?: { routeId: string; field: string; pathTemplate: string };
  dataBindings?: DataInputBinding[];
}

export interface SitePage {
  id: string;
  name: string;
  kind: "page" | "collection-list" | "detail";
  placements: SitePlacement[];
}

export interface RouteTreeNode {
  id: string;
  type: "site" | "path" | "index" | "static" | "param" | "regex" | "catchAll";
  path?: string;
  value?: string;
  name?: string;
  pattern?: string;
  pageId?: string;
  fileId?: string;
  children?: RouteTreeNode[];
}

/** Wire contract for one immutable Website page snapshot. */
export interface SiteConfig {
  format_version: 2 | 3;
  pages: [SitePage];
}

/** Local editor draft; Router topology and Content data models are not serialized here. */
export interface SiteEditorDraft {
  features?: { featureKey: string; version: string }[];
  systemPages?: Record<string, string>;
  formatVersion: 2 | 3;
  pages: SitePage[];
  routeTree: RouteTreeNode;
}

export interface SiteSnapshot {
  state: WebsiteSnapshotState;
  contentRevision?: number;
  id: string;
  pageId: string;
  revision?: number;
  parentSnapshotId?: string;
  parentSequence?: number;
  parentName?: string;
  sequence: number;
  name: string;
  digest: string;
  createdAt: string;
  warnings?: string[];
  createdByName?: string;
  creationSummary?: SnapshotCreationSummary;
}

export interface SnapshotCreationSummary {
  origin: "root" | "child" | "content_fork" | string;
  changes?: Array<"pages_routes" | "features" | "site_metadata" | "design_system" | string>;
  featureChanges?: Array<{
    featureKey: string;
    action: "added" | "removed" | "updated" | string;
    previousVersion?: string;
    version?: string;
  }>;
  inheritedModelContent?: Array<{
    entityKey: string;
    publishedRecords: number;
    draftRecords: number;
  }>;
}

export type ModelContentInputKind = "scalar" | "record" | "collection";

export interface ModelContentInputLookup {
  argument: string;
  fieldId: string;
}

export interface ModelContentFieldProjection {
  path: string;
  fieldId: string;
  type: DataModelFieldType;
  mediaAccept?: "image" | "raster-image" | "video" | "file";
}

export interface ModelContentPlacementField {
  inputPath: string;
  fieldId: string;
  type: DataModelFieldType;
  mediaAccept?: ModelContentFieldProjection["mediaAccept"];
}

export interface ModelContentPlacementInput {
  inputKey: string;
  kind: ModelContentInputKind;
  entityId: string;
  fields: ModelContentPlacementField[];
  lookup?: ModelContentInputLookup;
}

export interface ModelContentPlacement {
  id: string;
  pageId: string;
  pageName: string;
  featureKey: string;
  featureName: string;
  version: string;
  inputs: ModelContentPlacementInput[];
}

export interface ModelContentRecord {
  id: string;
  translationId: string;
  locale: string;
  entityId: string;
  sortOrder: number;
  values: JsonObject;
}

export interface ModelContentRecordInput {
  id?: string;
  clientKey?: string;
  translationId?: string;
  entityId: string;
  sortOrder: number;
  values: JsonObject;
}

export interface ModelContentSelection {
  pageId?: string;
  placementId: string;
  inputKey: string;
  mode: "all" | "ids";
  recordIds: string[];
}

export interface ModelContentPageSelections {
  pageId: string;
  pageSnapshotId: string;
  locale: string;
  pageRevision: number;
  pageDigest: string;
  revision: number;
  selectionRevision: number;
  selections: ModelContentSelection[];
  placements: ModelContentPlacement[];
  orphanedSelections: ModelContentSelection[];
}

export interface ModelContentWorkspace {
  snapshot: Pick<WebsiteSnapshot, "id" | "page_id">;
  pageSnapshotId: string;
  pageId: string;
  locale: string;
  localeCatalogRevision: number;
  modelRevision: number;
  modelDigest: string;
  pageRevision: number;
  pageDigest: string;
  dataModel: DataModel | null;
  revision: number;
  selectionRevision: number;
  publishedRevision: number;
  records: ModelContentRecord[];
  selections: ModelContentSelection[];
  placements: ModelContentPlacement[];
  clientRecordIDs?: Record<string, string>;
  clientTranslationIDs?: Record<string, string>;
}

export interface ContentLocaleConfig {
  revision: number;
  locales: string[];
  default_locale: string;
}

export interface ReplaceContentLocaleConfig {
  expected_revision: number;
  locales: string[];
  default_locale: string;
}

export interface ModelContentHistoryItem {
  id: string;
  draftRevision: number;
  contentRevision: number;
  createdAt: string;
  recordCount: number;
}

export interface ModelContentHistoryResponse {
  items: ModelContentHistoryItem[];
  nextCursor?: string;
}

export interface SiteMetadataOverride {
  noIndex?: boolean;
  siteName?: string | null;
  faviconMediaId?: string | null;
  description?: string | null;
  ogTitle?: string | null;
  ogDescription?: string | null;
  ogImageMediaId?: string | null;
  customFields?: PageCustomFields;
}

export interface SiteMetadata {
  language?: string;
  noIndex?: boolean;
  formatVersion: 1;
  siteName: string;
  faviconMediaId?: string;
  description?: string;
  ogTitle?: string;
  ogDescription?: string;
  ogImageMediaId?: string;
  pages?: Record<string, SiteMetadataOverride>;
}
