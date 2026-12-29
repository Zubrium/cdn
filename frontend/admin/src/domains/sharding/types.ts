import { z } from "zod";

const count = z.number().int().nonnegative();
const permission = z.object({ read: z.boolean(), write: z.boolean() });
export const shardingSchemas = {
  permissions: z.object({ enabled: z.boolean(), monitoring: permission, shards: permission, balancing: permission, resources: permission, coordinator: permission, audit: permission }),
  shards: z.array(z.object({ id: z.string(), state: z.enum(["active", "draining", "detached"]) })),
  placement: z.object({ generation: count, strategy: z.enum(["single", "global", "hash", "affinity", "striped"]), partitions: count, stripes: count, owners: z.array(z.string()) }),
  migration: z.object({ id: z.string(), module: z.string(), namespace: z.string(), partition: count, generation: count, source: z.string(), target: z.string(), phase: z.enum(["copying", "cancelling", "fenced", "switched", "finished", "cancelled"]), automatic: z.boolean() }),
  receipt: z.object({ workflow_id: z.string(), root_task_id: z.string(), state: z.string(), created: z.boolean(), migration_id: z.string() }),
  balancing: z.object({ enabled: z.boolean() }),
  resources: z.array(z.object({ lane: z.string(), active: count, queued: count, limit: count, admitted: count, rejected: count, wait_ms: count })),
  pools: z.array(z.object({ class_id: z.string(), healthy: z.boolean(), failure: z.string().optional() })),
  audit: z.array(z.object({ id: z.string(), shard: z.string(), actor: z.string(), action: z.string(), at_us: count })),
};
export type ShardingPermissions = z.infer<typeof shardingSchemas.permissions>;
export type MigrationInput = { module: string; namespace: string; partition: number; generation: number; source: string; target: string };
