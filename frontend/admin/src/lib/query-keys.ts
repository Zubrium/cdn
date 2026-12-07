export const queryKeys = {
  website: {
    documentShell: ["website", "document-shell"] as const,
    documentShellPublication: (revision: number) => ["website", "document-shell", "publication", revision] as const,
  },
  coordinator: {
    workflows: ["coordinator", "workflows"] as const,
    workflowList: (params: Record<string, unknown> = {}) => ["coordinator", "workflows", "list", params] as const,
    workflow: (id: string) => ["coordinator", "workflows", "detail", id] as const,
    workflowPermissions: ["coordinator", "workflows", "permissions"] as const,
  },
  features: {
    all: ["features"] as const,
    list: (params: Record<string, unknown> = {}) => ["features", "list", params] as const,
    detail: (id: string) => ["features", "detail", id] as const,
    draft: (id: string) => ["features", "draft", id] as const,
    versions: (id: string) => ["features", "versions", id] as const,
  },
  content: {
    catalog: ["content", "catalog"] as const,
    settings: (featureId: string) => ["content", "settings", featureId] as const,
    snapshots: ["content", "snapshots"] as const,
    snapshotFeatures: (snapshotId: string) => ["content", "snapshot-features", snapshotId] as const,
    snapshotWorkspace: (snapshotId: string, featureKey: string) => ["content", "snapshot-workspace", snapshotId, featureKey] as const,
  },
  entries: {
    all: ["entries"] as const,
    list: (featureId: string, params: Record<string, unknown> = {}) =>
      ["entries", "list", featureId, params] as const,
    detail: (id: string) => ["entries", "detail", id] as const,
    versions: (id: string) => ["entries", "versions", id] as const,
  },
  submissions: {
    all: ["submissions"] as const,
    list: (formKey: string, params: Record<string, unknown> = {}) =>
      ["submissions", "list", formKey, params] as const,
    detail: (id: string) => ["submissions", "detail", id] as const,
  },
  media: {
    all: ["media"] as const,
    list: (params: Record<string, unknown> = {}) => ["media", "list", params] as const,
    detail: (id: string) => ["media", "detail", id] as const,
  },
  tokens: {
    all: ["tokens"] as const,
    list: (principalID: string) => ["tokens", "list", principalID] as const,
    detail: (id: string) => ["tokens", "detail", id] as const,
  },
  health: ["health"] as const,
};
