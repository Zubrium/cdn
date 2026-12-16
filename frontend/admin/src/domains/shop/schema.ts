import { z } from "zod";
import type { ShopKind, ShopList } from "./types";

const pin = z.object({ key: z.string(), version: z.string(), digest: z.string() });
const policy = z.object({
  insert_slots: z.array(z.string()), argument_paths: z.array(z.string()), binding_paths: z.array(z.string()),
});
const placement = z.object({
  id: z.string(), parent_id: z.string(), slot: z.string(), feature: pin,
  mode: z.enum(["prerender", "client"]), arguments: z.record(z.unknown()), bindings: z.record(z.unknown()), policy,
});
const page = z.object({
  format_version: z.literal(4), page: z.object({ id: z.string(), name: z.string() }),
  tree: z.object({ placements: z.array(placement) }),
  dependency_lock: z.array(pin.extend({ api_version: z.string() })).nullable().optional(),
  inheritance: z.object({
    parent: z.object({ page_id: z.string(), snapshot_id: z.string(), revision: z.number().int().positive() }),
    edits: z.object({
      inserts: z.array(z.object({ placement, before_id: z.string().optional() })),
      overrides: z.array(z.object({ placement_id: z.string(), area: z.enum(["arguments", "bindings"]), path: z.string(), value: z.unknown() })),
    }),
  }).optional(),
});
export const shopSourceSchema = z.object({
  id: z.string(), github: z.object({ owner: z.string(), repository: z.string(),
    repository_id: z.number().int(), installation_id: z.number().int() }),
  enabled: z.boolean(), poll_interval_seconds: z.number().int(), next_check: z.string(),
  scan_id: z.string().optional(), last_error: z.string().optional(), revision: z.number().int().positive(),
});
export const shopPolicySchema = z.object({
  key: z.string(), enabled: z.boolean(), channel: z.enum(["stable", "prerelease"]),
  min_inclusive: z.string(), max_exclusive: z.string(), revision: z.number().int().nonnegative(),
});
const feature = z.object({ key: z.string(), version: z.string(), asset: z.string(),
  sha256: z.string(), asset_id: z.number().int(), size: z.number().int() });
const release = z.object({
  id: z.number().int(), tag: z.string(), prerelease: z.boolean(), features: z.array(feature).nullable(),
  error: z.string().optional(), blocked: z.record(z.string()).optional(),
});
const proposal = z.object({
  id: z.string(), import_id: z.string(), page_id: z.string(), parent_id: z.string().optional(),
  plan: z.object({
    request: z.object({ page_id: z.string(), snapshot_id: z.string(), revision: z.number().int(),
      key: z.string(), version: z.string(), digest: z.string() }),
    original: page, proposed: page, valid: z.boolean(), error: z.string().optional(),
  }),
  state: z.enum(["review", "invalid", "validating", "saving", "saved", "conflict", "failed", "blocked"]),
  revision: z.number().int().positive(), error: z.string().optional(), created_snapshot_id: z.string().optional(),
});
const records = {
  sources: shopSourceSchema,
  policies: shopPolicySchema,
  owners: z.object({ key: z.string(), source_id: z.string(), revision: z.number().int().positive() }),
  versions: z.object({ key: z.string(), source_id: z.string(), version: z.string(), sha256: z.string() }),
  imports: z.object({ id: z.string(), source_id: z.string(), release_id: z.number().int(), feature,
    state: z.enum(["queued", "file_ready", "importing", "ready", "failed"]), error: z.string().optional() }),
  proposals: proposal,
  releases: release,
};

export function parseShopList<T>(kind: ShopKind | "releases", value: unknown): ShopList<T> {
  const result = z.object({ items: z.array(records[kind]), next_cursor: z.string().optional() }).safeParse(value);
  if (!result.success) throw new Error("Сервер вернул некорректный каталог магазина");
  return result.data as unknown as ShopList<T>;
}
export const shopWorkflowSchema = z.object({ workflow_id: z.string().min(1) });
