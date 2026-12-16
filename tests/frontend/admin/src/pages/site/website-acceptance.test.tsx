import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../../../../../../frontend/admin/src/api";

const specification = readFileSync(
  new URL("../../../../../../spec/presentation/openapi/website.yaml", import.meta.url),
  "utf8",
);

function stubAdminWrite(fetchMock: ReturnType<typeof vi.fn>) {
  vi.stubGlobal("window", { location: { origin: "http://localhost" }, dispatchEvent: () => true });
  vi.stubGlobal("document", { cookie: `zubrium_admin_csrf=${"a".repeat(43)}` });
  vi.stubGlobal("fetch", fetchMock);
}

describe("Website contract acceptance", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("keeps the Website OpenAPI contract versioned in metadata only and flat in paths", () => {
    expect(specification).toContain("openapi: 3.1.0");
    expect(specification).toMatch(/^\s{2}version:/m);
    expect(specification).not.toMatch(/\/api\/v\d+\//);
    expect(specification).toContain("operationId: createSnapshot");
    expect(specification).toContain("required: [page_id, parent_id, name, expected_revision, payload]");
    expect(specification).toContain("additionalProperties: false");
    expect(specification).toContain("'409': { $ref: '#/components/responses/Error' }");
  });

  it("sends a feature tree snapshot without Router or record data", async () => {
    const pageID = "22222222-2222-4222-8222-222222222222";
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      id: "33333333-3333-4333-8333-333333333333", page_id: pageID,
      name: "Structural child", sequence: 2, revision: 1, feature_pins: {}, state: "provisioning",
    }), { status: 202, headers: { "Content-Type": "application/json" } }));
    stubAdminWrite(fetchMock);
    const config = { format_version: 4 as const, page: { id: pageID, name: "Home" }, tree: { placements: [] } };
    await api.website.createFeatureTreeSnapshot({
      page_id: pageID, parent_id: "11111111-1111-4111-8111-111111111111",
      name: "Structural child", expected_revision: 1,
      payload: { config, metadata: { formatVersion: 1, siteName: "Example", pages: {} } },
    }, "website-acceptance:snapshot-0001");
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/admin/snapshots");
    expect(init.method).toBe("POST");
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("website-acceptance:snapshot-0001");
    expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
    expect(new Headers(init.headers).get("Authorization")).toBeNull();
    expect(JSON.parse(String(init.body)).payload.config).toEqual(config);
  });

  it("exposes page inheritance without standalone template or shell endpoints", async () => {
    expect(specification).not.toMatch(/^  \/api\/admin\/(templates|site\/document-shell)/m);
    expect(specification).not.toContain("/template-applications:");
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      id: "22222222-2222-4222-8222-222222222222", name: "Template",
      revision: 1, template_enabled: true, lifecycle_state: "active",
      latest_snapshot_id: "11111111-1111-4111-8111-111111111111",
      latest_snapshot_state: "ready", created_at: "2026-11-22T10:00:00Z",
    }), { status: 201, headers: { "Content-Type": "application/json" } }));
    stubAdminWrite(fetchMock);
    const config = { format_version: 4 as const, page: { id: "", name: "Template" },
      tree: { placements: [] } };
    await api.website.createPage({ name: "Template", template_enabled: true, feature_config: config }, "tree-create-0001");
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/admin/pages");
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("tree-create-0001");
    expect(JSON.parse(String(init.body))).toEqual({ name: "Template", template_enabled: true, feature_config: config });
  });

  it("uses the idempotent build contract and rejects unknown snapshot lifecycle states", async () => {
    const buildMock = vi.fn(async () => new Response(JSON.stringify({
      id: "build-1", snapshot_id: "snapshot-1", route_id: "route-1", route_revision: 2,
      locale: "ru-RU", locale_catalog_revision: 4,
      input_digest: "a".repeat(64), state: "queued",
      created_at: "2026-11-22T10:00:00Z", updated_at: "2026-11-22T10:00:00Z",
    }), { status: 202, headers: { "Content-Type": "application/json" } }));
    stubAdminWrite(buildMock);
    await api.website.buildSnapshot("snapshot-1", 3, "route-1", "ru-RU", "website-acceptance:build-0001");

    const [input, init] = buildMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(input).toBe("/api/admin/builds");
    expect(JSON.parse(String(init.body))).toEqual({
      snapshot_id: "snapshot-1", expected_snapshot_revision: 3, route_id: "route-1", locale: "ru-RU",
    });
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("website-acceptance:build-0001");
    expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("a".repeat(43));

    stubAdminWrite(vi.fn(async () => new Response(JSON.stringify({
      id: "33333333-3333-4333-8333-333333333333",
      name: "Unknown", sequence: 1, revision: 1, feature_pins: {}, state: "draft",
    }), { status: 200, headers: { "Content-Type": "application/json" } })));
    await expect(api.website.snapshot("33333333-3333-4333-8333-333333333333"))
      .rejects.toMatchObject({ code: "invalid_response", status: 502 });
  });
});
