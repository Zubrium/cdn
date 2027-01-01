import type { FeaturePageConfig } from "@/types";

export interface ShopSource {
  id: string;
  github: { owner: string; repository: string; repository_id: number; installation_id: number };
  enabled: boolean;
  poll_interval_seconds: number;
  next_check: string;
  scan_id?: string;
  last_error?: string;
  revision: number;
}
export interface ShopFeature {
  key: string;
  version: string;
  asset: string;
  sha256: string;
  asset_id: number;
  size: number;
}
export interface ShopRelease {
  id: number;
  tag: string;
  prerelease: boolean;
  features: ShopFeature[] | null;
  error?: string;
  blocked?: Record<string, string>;
}
export interface ShopPolicy {
  key: string;
  enabled: boolean;
  channel: "stable" | "prerelease";
  min_inclusive: string;
  max_exclusive: string;
  revision: number;
}
export interface ShopOwner { key: string; source_id: string; revision: number }
export interface ShopImport {
  id: string;
  source_id: string;
  release_id: number;
  feature: ShopFeature;
  state: "queued" | "file_ready" | "importing" | "ready" | "failed";
  error?: string;
}
export interface ShopProposal {
  id: string;
  import_id: string;
  page_id: string;
  parent_id?: string;
  plan: {
    request: { page_id: string; snapshot_id: string; revision: number; key: string; version: string; digest: string };
    original: FeaturePageConfig;
    proposed: FeaturePageConfig;
    valid: boolean;
    error?: string;
  };
  state: "review" | "invalid" | "validating" | "saving" | "saved" | "conflict" | "failed" | "blocked";
  error?: string;
  revision: number;
  created_snapshot_id?: string;
}
export interface ShopList<T> { items: T[]; next_cursor?: string }
export type ShopKind = "sources" | "policies" | "owners" | "versions" | "imports" | "proposals";
