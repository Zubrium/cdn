import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../../../../frontend/admin/src/api";
import { shardingSchemas } from "../../../../frontend/admin/src/domains/sharding/types";

describe("Sharding administration contract", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("rejects unknown shard states and migration phases", () => {
    expect(shardingSchemas.shards.safeParse([{ id: "system", state: "active" }]).success).toBe(true);
    expect(shardingSchemas.shards.safeParse([{ id: "system", state: "unknown" }]).success).toBe(false);
    expect(shardingSchemas.migration.safeParse({
      id: "a".repeat(64), module: "engine.website", namespace: "pages", partition: 0,
      generation: 1, source: "system", target: "second", phase: "unknown", automatic: false,
    }).success).toBe(false);
  });

  it("sends the same explicit idempotency key and CSRF proof for migration retries", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      workflow_id: "workflow", root_task_id: "task", state: "queued", created: false, migration_id: "a".repeat(64),
    }), { status: 202, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("window", { location: { origin: "http://localhost" }, localStorage: { getItem: () => null }, dispatchEvent: () => true });
    vi.stubGlobal("document", { cookie: "zubrium_admin_csrf=" + "a".repeat(43) });
    vi.stubGlobal("fetch", fetchMock);
    const input = { module: "engine.website", namespace: "pages", partition: 0, generation: 1, source: "system", target: "second" };
    await api.coordinator.sharding.migrate(input, "retry-key");
    await api.coordinator.sharding.migrate(input, "retry-key");
    for (const [, init] of fetchMock.mock.calls as unknown as Array<[string, RequestInit]>) {
      const headers = new Headers(init.headers);
      expect(headers.get("Idempotency-Key")).toBe("retry-key");
      expect(headers.get("X-CSRF-Token")).toBe("a".repeat(43));
      expect(JSON.parse(String(init.body))).toEqual(input);
    }
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
