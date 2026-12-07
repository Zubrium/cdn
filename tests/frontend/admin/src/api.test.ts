import { afterEach, describe, expect, it, vi } from "vitest";
import { api, getSyntheticDataMode, subscribeSyntheticDataMode } from "../../../../frontend/admin/src/api";
import type { FormFieldDefinition, SiteConfig, SiteDocumentShell } from "../../../../frontend/admin/src/types";

function stubAdminBrowser(fetchMock: ReturnType<typeof vi.fn>) {
  vi.stubGlobal("window", {
    location: { origin: "http://localhost" },
    localStorage: { getItem: () => null },
    dispatchEvent: () => true,
  });
  vi.stubGlobal("document", { cookie: `zubrium_admin_csrf=${"a".repeat(43)}` });
  vi.stubGlobal("fetch", fetchMock);
}

describe("Website pagination API", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("loads every snapshot page without repeating or guessing cursors", async () => {
    const fetchMock = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({
        items: [{ id: "snapshot-1", page_id: "home", name: "One", sequence: 1, revision: 1, feature_pins: {}, dependency_lock: [], state: "ready" }],
        next_cursor: "cursor-2",
      }), { status: 200, headers: { "Content-Type": "application/json" } }))
      .mockImplementationOnce(async () => new Response(JSON.stringify({
        items: [{ id: "snapshot-2", page_id: "home", name: "Two", sequence: 2, revision: 1, feature_pins: {}, dependency_lock: [], state: "ready" }],
        next_cursor: null,
      }), { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("window", {
      location: { origin: "http://localhost" },
      localStorage: { getItem: () => null },
      dispatchEvent: () => true,
    });
    vi.stubGlobal("fetch", fetchMock);

    const snapshots = await api.website.allSnapshots();
    const [firstInput] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const [secondInput] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(new URL(firstInput, "http://localhost").searchParams.has("cursor")).toBe(false);
    expect(new URL(secondInput, "http://localhost").searchParams.get("cursor")).toBe("cursor-2");
    expect(snapshots.map((snapshot) => snapshot.id)).toEqual(["snapshot-1", "snapshot-2"]);
  });

  it("starts media derivative jobs using the Website HTTP contract", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ id: "job-1", state: "queued" }), {
      status: 202, headers: { "Content-Type": "application/json" },
    }));
    stubAdminBrowser(fetchMock);
    const input = { snapshot_id: "snapshot-id", placement_id: "placement-id", schema_kind: "dataInputs" as const, field_path: "/product/image", source_file_id: "media-id" };
    await api.website.createMediaDerivative(input, "media-request-1234");
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/admin/media/derivatives");
    expect(JSON.parse(String(init.body))).toEqual(input);
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("media-request-1234");
  });

  it("accepts page template configuration schema v2 with typed custom fields", async () => {
    const template = {
      id: "55555555-5555-4555-8555-555555555555",
      name: "Landing",
      description: "",
      revision: 1,
      digest: "a".repeat(64),
      updated_at: "2026-12-07T10:00:00Z",
      configuration: {
        schema_version: 2,
        payload: {
          config: { format_version: 3, pages: [{ id: "template-page", name: "Landing", placements: [] }] },
          metadata: { formatVersion: 1, siteName: "Landing", pages: {} },
        },
        feature_pins: {},
        placement_slots: [],
        custom_fields: {
          schema: [
            { key: "eyebrow", label: "Надзаголовок", type: "text" },
            { key: "show_cta", label: "Показывать кнопку", type: "boolean", required: true },
            { key: "target", label: "Ссылка", type: "url" },
          ],
          values: { eyebrow: "Лето", show_cta: false, target: "https://example.test/offer" },
        },
      },
    };
    stubAdminBrowser(vi.fn(async () => new Response(JSON.stringify(template), {
      status: 200, headers: { "Content-Type": "application/json" },
    })));

    await expect(api.website.pageTemplate(template.id)).resolves.toMatchObject({
      configuration: { schema_version: 2, custom_fields: template.configuration.custom_fields },
    });
  });

  it("requires a valid complete shell in schema v3 template responses", async () => {
    const base = {
      id: "55555555-5555-4555-8555-555555555555",
      name: "Landing",
      description: "",
      revision: 1,
      digest: "a".repeat(64),
      updated_at: "2026-12-07T10:00:00Z",
      configuration: {
        schema_version: 3,
        payload: {
          config: { format_version: 3, pages: [{ id: "template-page", name: "Landing", placements: [] }] },
          metadata: { formatVersion: 1, siteName: "Landing", pages: {} },
        },
        feature_pins: {},
        placement_slots: [],
        custom_fields: { schema: [], values: {} },
      },
    };
    const shell: SiteDocumentShell = {
      format_version: 1,
      head: [{ kind: "seo" }],
      body: [
        { kind: "element", tag: "main", children: [{ kind: "main_placements" }] },
        { kind: "outside_placements" },
      ],
    };
    stubAdminBrowser(vi.fn(async () => new Response(JSON.stringify({
      ...base, configuration: { ...base.configuration, document_shell: shell },
    }), { status: 200, headers: { "Content-Type": "application/json" } })));
    await expect(api.website.pageTemplate(base.id)).resolves.toMatchObject({
      configuration: { schema_version: 3, document_shell: shell },
    });

    stubAdminBrowser(vi.fn(async () => new Response(JSON.stringify(base), {
      status: 200, headers: { "Content-Type": "application/json" },
    })));
    await expect(api.website.pageTemplate(base.id)).rejects.toMatchObject({ status: 502, code: "invalid_response" });
  });

  it("migrates a legacy template with exact template and shell draft pins", async () => {
    const shell: SiteDocumentShell = {
      format_version: 1,
      head: [{ kind: "seo" }],
      body: [
        { kind: "element", tag: "main", children: [{ kind: "main_placements" }] },
        { kind: "outside_placements" },
      ],
    };
    const migrated = {
      id: "55555555-5555-4555-8555-555555555555",
      name: "Landing",
      description: "",
      revision: 2,
      digest: "b".repeat(64),
      updated_at: "2026-12-07T10:00:00Z",
      configuration: {
        schema_version: 3,
        payload: {
          config: { format_version: 3, pages: [{ id: "template-page", name: "Landing", placements: [] }] },
          metadata: { formatVersion: 1, siteName: "Landing", pages: {} },
        },
        feature_pins: {},
        placement_slots: [],
        custom_fields: { schema: [], values: {} },
        document_shell: shell,
      },
    };
    const fetchMock = vi.fn(async () => new Response(JSON.stringify(migrated), {
      status: 200, headers: { "Content-Type": "application/json" },
    }));
    stubAdminBrowser(fetchMock);

    await expect(api.website.migratePageTemplateShell(migrated.id, 1, 0, "a".repeat(64))).resolves.toMatchObject({ revision: 2 });

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe(`/api/admin/templates/${migrated.id}/shell-migrations`);
    expect(init.method).toBe("POST");
    expect(new Headers(init.headers).get("If-Match")).toBe('"1"');
    expect(JSON.parse(String(init.body))).toEqual({ expected_shell_draft_revision: 0, expected_shell_draft_digest: "a".repeat(64) });
  });
});

describe("Website document shell API", () => {
  afterEach(() => vi.unstubAllGlobals());

  const shell: SiteDocumentShell = {
    format_version: 1,
    head: [{ kind: "seo" }],
    body: [
      { kind: "element", tag: "main", children: [{ kind: "main_placements" }] },
      { kind: "outside_placements" },
    ],
  };

  it("loads system-scoped shell state without snapshot or page parameters", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      draft_revision: 0,
      draft_digest: "a".repeat(64),
      published_revision: 0,
      published_digest: "a".repeat(64),
      configuration: shell,
      updated_at: "0001-01-01T00:00:00Z",
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    await api.website.documentShell();

    const [url] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/admin/site/document-shell");
    expect(url).not.toContain("snapshot");
  });

  it("saves the visual tree with both optimistic revision and idempotency headers", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      draft_revision: 1,
      draft_digest: "b".repeat(64),
      published_revision: 0,
      published_digest: "a".repeat(64),
      configuration: shell,
      updated_at: "2026-12-07T10:00:00Z",
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    await api.website.saveDocumentShell(0, shell, "document-shell-save:1234567890");

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/admin/site/document-shell");
    expect(init.method).toBe("PUT");
    expect(new Headers(init.headers).get("If-Match")).toBe('"0"');
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("document-shell-save:1234567890");
    expect(JSON.parse(String(init.body))).toEqual({ configuration: shell });
  });

  it("publishes an exact shell revision with publication CAS and reads durable target outcomes", async () => {
    const fetchMock = vi.fn(async (input: string | URL | Request) => {
      const url = String(input);
      if (url.endsWith("/publications")) return new Response(JSON.stringify({
        shell: { draft_revision: 1, draft_digest: "b".repeat(64), published_revision: 1, published_digest: "b".repeat(64), configuration: shell, updated_at: "2026-12-07T10:00:00Z" },
        publication: { revision: 1, digest: "b".repeat(64), runs: [{
          revision: 1, digest: "b".repeat(64), locale: "en-US", run_id: "11111111-1111-4111-8111-111111111111",
          workflow_started: true, state: "running", targets: [{ route_id: "22222222-2222-4222-8222-222222222222", locale: "en-US", state: "pending" }],
        }] },
      }), { status: 202, headers: { "Content-Type": "application/json" } });
      return new Response(JSON.stringify({ revision: 1, digest: "b".repeat(64), runs: [] }), {
        status: 200, headers: { "Content-Type": "application/json" },
      });
    });
    stubAdminBrowser(fetchMock);

    const accepted = await api.website.publishDocumentShell(1, 0, "document-shell-publish:1234567890");
    const status = await api.website.documentShellPublication(1);

    expect(accepted.publication.runs[0]?.run_id).toBe("11111111-1111-4111-8111-111111111111");
    expect(status).toEqual({ revision: 1, digest: "b".repeat(64), runs: [] });
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/admin/site/document-shell/publications");
    expect(init.method).toBe("POST");
    expect(new Headers(init.headers).get("If-Match")).toBe('"1"');
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("document-shell-publish:1234567890");
    expect(JSON.parse(String(init.body))).toEqual({ expected_published_revision: 0 });
    expect(String((fetchMock.mock.calls[1] as unknown as [string])[0])).toBe("/api/admin/site/document-shell/publications/1");
  });

  it("retries a durable locale run with exact shell and draft revisions", async () => {
    const run = {
      revision: 1, digest: "b".repeat(64), locale: "en-US", run_id: "11111111-1111-4111-8111-111111111111",
      workflow_started: true, state: "running",
      targets: [{ route_id: "22222222-2222-4222-8222-222222222222", locale: "en-US", state: "running" }],
    };
    const fetchMock = vi.fn(async () => new Response(JSON.stringify(run), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    await expect(api.website.retryDocumentShellPublication(1, 2, run.run_id, "document-shell-retry:1234567890")).resolves.toMatchObject({ state: "running" });

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe(`/api/admin/site/document-shell/publications/1/runs/${run.run_id}/retry`);
    expect(init.method).toBe("POST");
    expect(new Headers(init.headers).get("If-Match")).toBe('"2"');
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("document-shell-retry:1234567890");
  });
});

describe("Forms schema API contract", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("round-trips explicit field types and sends the optimistic revision", async () => {
    const fields: Record<string, FormFieldDefinition> = {
      name: { type: "text", required: true, min_length: 2, max_length: 80 },
      email: { type: "email", required: true },
      age: { type: "number", required: false, minimum: 18, maximum: 120 },
      consent: { type: "boolean", required: true },
      topic: { type: "select", required: false, options: ["Sales", "Support"] },
      attachment: { type: "file", required: false, max_files: 2, max_file_bytes: 5242880, allowed_content_types: ["application/pdf"] },
    };
    const schema = {
      id: "44444444-4444-4444-8444-444444444444",
      key: "contact_request",
      version: 2,
      revision: 8,
      fields,
    };
    const fetchMock = vi.fn(async () => new Response(JSON.stringify(schema), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }));
    stubAdminBrowser(fetchMock);

    const saved = await api.formsEngine.saveSchema({
      schema_id: schema.id,
      key: schema.key,
      fields,
      expected_revision: 7,
    });

    expect(saved).toEqual(schema);
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/admin/forms/schemas");
    expect(init.method).toBe("PUT");
    expect(JSON.parse(String(init.body))).toEqual({ expected_revision: 7, schema_id: schema.id, key: schema.key, fields });
  });

  it("loads global schema pages without a snapshot scope", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      items: [{ id: "44444444-4444-4444-8444-444444444444", key: "contact_request", version: 1, revision: 1, fields: { email: { type: "email", required: true } } }],
      next_cursor: null,
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    const page = await api.formsEngine.schemas("cursor-1", 20);

    const [input] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const url = new URL(input, "http://localhost");
    expect(url.pathname).toBe("/api/admin/forms/schemas");
    expect(url.searchParams.has("snapshot_id")).toBe(false);
    expect(url.searchParams.get("cursor")).toBe("cursor-1");
    expect(url.searchParams.get("limit")).toBe("20");
    expect(page.items[0]?.key).toBe("contact_request");
  });

  it("rejects an invalid server schema instead of exposing malformed constraints", async () => {
    const invalid = {
      id: "44444444-4444-4444-8444-444444444444",
      key: "contact_request",
      version: 1,
      revision: 1,
      fields: { attachment: { type: "file", required: false, max_files: 1, max_file_bytes: 1024, allowed_content_types: ["IMAGE/SVG+XML"] } },
    };
    stubAdminBrowser(vi.fn(async () => new Response(JSON.stringify(invalid), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    })));

    await expect(api.formsEngine.schema(invalid.id)).rejects.toMatchObject({ code: "invalid_response" });
  });
});

describe("development fixture response mode", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("announces the synthetic engine profile from the Core-backed admin session response", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ principal: {
      id: "principal-1", name: "Operator", active: true,
      can_manage_administrators: true, group_access: { features: 2 },
    } }), {
      status: 200,
      headers: {
        "Content-Type": "application/json",
        "X-Zubrium-Data-Mode": "synthetic",
      },
    }));
    vi.stubGlobal("window", {
      location: { origin: "http://localhost" },
      localStorage: { getItem: () => null },
      dispatchEvent: () => true,
    });
    vi.stubGlobal("fetch", fetchMock);
    const notify = vi.fn();
    const unsubscribe = subscribeSyntheticDataMode(notify);

    try {
      const principal = await api.auth.me();
      expect(principal.id).toBe("principal-1");
      expect(fetchMock).toHaveBeenCalledWith("/api/admin/session", expect.any(Object));
      expect(getSyntheticDataMode()).toBe(true);
      expect(notify).toHaveBeenCalledTimes(1);
    } finally {
      unsubscribe();
    }
  });
});

describe("identity and browser session API", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("exchanges a one-time credential for a cookie session without persisting it", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ principal: {
      id: "principal-1", name: "Operator", active: true,
      can_manage_administrators: true, group_access: { features: 2 },
    } }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }));
    const getItem = vi.fn(() => null);
    vi.stubGlobal("window", {
      location: { origin: "http://localhost" },
      localStorage: { getItem },
      dispatchEvent: () => true,
    });
    vi.stubGlobal("fetch", fetchMock);

    const principal = await api.auth.login("secret-credential");

    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(input).toBe("/api/admin/session");
    expect(init.method).toBe("POST");
    expect(init.credentials).toBe("same-origin");
    expect(new Headers(init.headers).get("Authorization")).toBeNull();
    expect(JSON.parse(String(init.body))).toEqual({ credential: "secret-credential" });
    expect(principal.group_access.features).toBe(2);
    expect(getItem).not.toHaveBeenCalled();
  });

  it("sends CSRF proof on cookie-authenticated writes", async () => {
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }));
    vi.stubGlobal("window", {
      location: { origin: "http://localhost" },
      dispatchEvent: () => true,
    });
    vi.stubGlobal("document", { cookie: `zubrium_admin_csrf=${"a".repeat(43)}` });
    vi.stubGlobal("fetch", fetchMock);

    await api.auth.logout();

    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(init.method).toBe("DELETE");
    expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
    expect(new Headers(init.headers).get("Authorization")).toBeNull();
  });
});

describe("Coordinator workflows API", () => {
  afterEach(() => vi.unstubAllGlobals());

  function stubBrowser(fetchMock: ReturnType<typeof vi.fn>) {
    vi.stubGlobal("window", {
      location: { origin: "http://localhost" },
      dispatchEvent: () => true,
    });
    vi.stubGlobal("fetch", fetchMock);
  }

  it("lists workflows with state filter and an opaque continuation cursor", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      items: [],
      next_cursor: "opaque-cursor",
    }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }));
    stubBrowser(fetchMock);

    const page = await api.coordinator.workflows.list({
      state: "failed",
      limit: 50,
      before: "cursor+with/special=chars",
    });

    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const url = new URL(input, "http://localhost");
    expect(url.pathname).toBe("/api/coordinator/workflows");
    expect(url.searchParams.has("type")).toBe(false);
    expect(url.searchParams.get("state")).toBe("failed");
    expect(url.searchParams.get("limit")).toBe("50");
    expect(url.searchParams.get("before")).toBe("cursor+with/special=chars");
    expect(new Headers(init.headers).get("Authorization")).toBeNull();
    expect(init.credentials).toBe("same-origin");
    expect(page.next_cursor).toBe("opaque-cursor");
  });

  it("reads task retry permission and retries one task inside its workflow", async () => {
    const fetchMock = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({ can_retry_tasks: false }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }))
      .mockImplementationOnce(async () => new Response(null, { status: 204 }));
    stubBrowser(fetchMock);

    await expect(api.coordinator.workflows.permissions()).resolves.toEqual({ can_retry_tasks: false });
    await expect(api.coordinator.workflows.retryTask("workflow/id with space", "task/id with space")).resolves.toBeUndefined();

    const [permissionsInput, permissionsInit] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const [retryInput, retryInit] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(permissionsInput).toBe("/api/coordinator/workflows/permissions");
    expect(new Headers(permissionsInit.headers).get("Authorization")).toBeNull();
    expect(permissionsInit.credentials).toBe("same-origin");
    expect(retryInput).toBe("/api/coordinator/workflows/workflow%2Fid%20with%20space/tasks/task%2Fid%20with%20space/retry");
    expect(retryInit.method).toBe("POST");
    expect(retryInit.credentials).toBe("same-origin");
    expect(retryInit.body).toBeUndefined();
  });

  it("loads a workflow's paged task graph by ID", async () => {
    const workflow = {
      workflow: {
        id: "workflow-1", owner_engine_id: "engine.example", state: "running",
        root_task_id: "task-root", created_at: "2026-11-17T10:30:00Z", updated_at: "2026-11-17T10:35:00Z",
      },
      tasks: { items: [{ id: "task-root", workflow_id: "workflow-1", kind: "worker", state: "succeeded", depends_on: [] }] },
    };
    const fetchMock = vi.fn(async () => new Response(JSON.stringify(workflow), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }));
    stubBrowser(fetchMock);

    await expect(api.coordinator.workflows.detail("workflow/id", { limit: 100, before: "opaque" })).resolves.toEqual(workflow);
    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const url = new URL(input, "http://localhost");
    expect(url.pathname).toBe("/api/coordinator/workflows/workflow%2Fid");
    expect(url.searchParams.get("limit")).toBe("100");
    expect(url.searchParams.get("before")).toBe("opaque");
    expect(init.credentials).toBe("same-origin");
  });
});

describe("Core-backed file upload API", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("sends upload intent to Loader with explicit access groups and no visibility flag", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      id: "upload-1", state: "uploading", partSize: 8, parts: [], expiresAt: "2026-11-18T12:00:00Z",
    }), { status: 201, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("window", { location: { origin: "http://localhost" }, dispatchEvent: () => true });
    vi.stubGlobal("document", { cookie: `zubrium_admin_csrf=${"a".repeat(43)}` });
    vi.stubGlobal("fetch", fetchMock);

    await api.media.createUpload({
      name: "asset.bin", size: 7, sha256: "a".repeat(64),
      contentType: "application/octet-stream", groups: ["content_assets"],
    }, "upload-intent-0000000001");

    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(input).toBe("/api/files/uploads");
    expect(JSON.parse(String(init.body))).toEqual({
      name: "asset.bin", size: 7, sha256: "a".repeat(64),
      contentType: "application/octet-stream", groups: ["content_assets"],
    });
    expect(JSON.parse(String(init.body))).not.toHaveProperty("visibility");
    expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("upload-intent-0000000001");
  });
});

describe("Website feature catalog API", () => {
  afterEach(() => vi.unstubAllGlobals());

  function stubBrowser(fetchMock: ReturnType<typeof vi.fn>) {
    vi.stubGlobal("window", {
      location: { origin: "http://localhost" },
      dispatchEvent: () => true,
    });
    vi.stubGlobal("document", { cookie: `zubrium_admin_csrf=${"a".repeat(43)}` });
    vi.stubGlobal("fetch", fetchMock);
  }

  function encodedManifest(key: string, name: string, version: string) {
    const manifest = JSON.stringify({
      formatVersion: 2,
      key,
      name,
      version,
      engineApi: "2",
      slots: ["main"],
      arguments: { type: "object", properties: {} },
      dataInputs: [],
    });
    return btoa(Array.from(new TextEncoder().encode(manifest), (byte) => String.fromCharCode(byte)).join(""));
  }

  function encodedManifestJSON(manifest: Record<string, unknown>) {
    const text = JSON.stringify(manifest);
    return btoa(Array.from(new TextEncoder().encode(text), (byte) => String.fromCharCode(byte)).join(""));
  }

  it("loads every catalog page and decodes immutable manifest metadata", async () => {
    const fetchMock = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({
        items: [{
          feature_id: "feature-1",
          version: "1.2.0",
          manifest: encodedManifest("header", "Заголовок", "1.2.0"),
          file_set_id: "set-1",
          files: { "entry.js": "file-1" },
          digest: "a".repeat(64),
          artifact_size: 321,
          created_at: "2026-11-18T10:00:00Z",
          state: "ready",
        }],
        next_cursor: "cursor-2",
      }), { status: 200, headers: { "Content-Type": "application/json" } }))
      .mockImplementationOnce(async () => new Response(JSON.stringify({
        items: [{
          feature_id: "feature-2",
          version: "2.0.0",
          manifest: encodedManifest("footer", "Подвал", "2.0.0"),
          file_set_id: "set-2",
          files: { "entry.js": "file-2" },
          digest: "b".repeat(64),
          artifact_size: 456,
          created_at: "2026-11-18T11:00:00Z",
          state: "ready",
        }],
        next_cursor: null,
      }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubBrowser(fetchMock);

    const result = await api.website.featureBuilds();

    expect(result.items.map(({ key, name, version }) => [key, name, version])).toEqual([
      ["header", "Заголовок", "1.2.0"],
      ["footer", "Подвал", "2.0.0"],
    ]);
    expect(result.items[0]?.schemaVersionId).toBe("set-1");
    expect(result.items[0]?.manifest.key).toBe("header");
    const [firstInput, firstInit] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const [secondInput, secondInit] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(new URL(firstInput, "http://localhost").pathname).toBe("/api/admin/features");
    expect(new URL(firstInput, "http://localhost").searchParams.has("limit")).toBe(false);
    expect(new URL(secondInput, "http://localhost").searchParams.get("cursor")).toBe("cursor-2");
    expect(new Headers(firstInit.headers).get("Authorization")).toBeNull();
    expect(firstInit.credentials).toBe("same-origin");
    expect(new Headers(secondInit.headers).get("Authorization")).toBeNull();
  });

  it("decodes v3 placement dependencies and provider packages while rejecting invalid runtime metadata", async () => {
    const runtime = { abi: "static-lifecycle", entry: "src/index.mjs", styles: [], sharedStyles: [], origins: [], sdk: [] };
    const provider = {
      formatVersion: 3, kind: "provider", key: "ui-kit", name: "UI Kit", version: "1.2.0",
      engineApi: "website-runtime-api/v2", apiVersion: "1.0.0", exports: ["mountButton"], dependencies: [],
      slots: [], arguments: {}, dataInputs: [], runtime,
    };
    const consumer = {
      formatVersion: 3, kind: "placement", key: "catalog", name: "Catalog", version: "1.0.0",
      engineApi: "website-runtime-api/v2", dependencies: [{
        featureKey: "ui-kit", range: "^1.0.0", apiVersion: "1.0.0", exports: ["mountButton"],
      }], slots: ["main"], arguments: {}, dataInputs: [], runtime,
    };
    const fetchCatalog = (manifest: Record<string, unknown>) => {
      const fetchMock = vi.fn(async () => new Response(JSON.stringify({ items: [{
        feature_id: manifest.key, version: manifest.version, manifest: encodedManifestJSON(manifest),
        file_set_id: "set-1", files: { "src/index.mjs": "file-1" }, digest: "a".repeat(64),
        artifact_size: 12, created_at: "2026-12-07T10:00:00Z", state: "ready",
      }], next_cursor: null }), { status: 200, headers: { "Content-Type": "application/json" } }));
      stubBrowser(fetchMock);
      return api.website.featureBuilds();
    };

    await expect(fetchCatalog(provider)).resolves.toMatchObject({ items: [{ manifest: { kind: "provider", apiVersion: "1.0.0", exports: ["mountButton"] } }] });
    await expect(fetchCatalog(consumer)).resolves.toMatchObject({ items: [{ manifest: { kind: "placement", dependencies: [{ featureKey: "ui-kit" }] } }] });
    await expect(fetchCatalog({ ...provider, runtime: { ...runtime, origins: ["https://*"] } }))
      .rejects.toMatchObject({ code: "invalid_response" });
    await expect(fetchCatalog({ ...provider, runtime: { ...runtime, origins: ["https://api.example.test:443"] } }))
      .rejects.toMatchObject({ code: "invalid_response" });
    await expect(fetchCatalog({ ...provider, slots: ["main"] }))
      .rejects.toMatchObject({ code: "invalid_response" });
    await expect(fetchCatalog({ ...consumer, dependencies: [{ ...consumer.dependencies[0], exports: ["bad-name"] }] }))
      .rejects.toMatchObject({ code: "invalid_response" });
  });

  it("begins an import from a Core file ID with cookie CSRF and idempotency", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      id: "job-1",
      source_file_id: "file-1",
      state: "queued",
      source_deleted: false,
      created_at: "2026-11-18T10:00:00Z",
      updated_at: "2026-11-18T10:00:00Z",
    }), { status: 202, headers: { "Content-Type": "application/json" } }));
    stubBrowser(fetchMock);

    await api.website.beginFeatureImport("file-1", "feature-import:request-0001", "c".repeat(64));

    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(input).toBe("/api/admin/feature-imports");
    expect(init.method).toBe("POST");
    expect(init.credentials).toBe("same-origin");
    expect(new Headers(init.headers).get("Authorization")).toBeNull();
    expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("feature-import:request-0001");
    expect(JSON.parse(String(init.body))).toEqual({ source_file_id: "file-1", expected_sha256: "c".repeat(64) });
  });

  it("reads import job state through its durable resource URL", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      id: "11111111-1111-4111-8111-111111111111",
      source_file_id: "file-1",
      state: "succeeded",
      source_deleted: true,
      created_at: "2026-11-18T10:00:00Z",
      updated_at: "2026-11-18T10:01:00Z",
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubBrowser(fetchMock);

    await api.website.featureImport("11111111-1111-4111-8111-111111111111");

    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(input).toBe("/api/admin/feature-imports/11111111-1111-4111-8111-111111111111");
    expect(init.method).toBe("GET");
    expect(init.credentials).toBe("same-origin");
    expect(new Headers(init.headers).get("Authorization")).toBeNull();
  });
});

describe("Content workspace API", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("adds the model field type to Website placement bindings", async () => {
    const snapshotID = "11111111-1111-4111-8111-111111111111";
    const fieldID = "22222222-2222-4222-8222-222222222222";
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      snapshot_id: snapshotID,
      page_snapshot_id: snapshotID,
      page_id: "home",
      model_revision: 1,
      model_digest: "a".repeat(64),
      page_revision: 1,
      page_digest: "b".repeat(64),
      locale: "ru",
      locale_catalog_revision: 1,
      selection_revision: 0,
      data_model: { formatVersion: 1, entities: [{
        id: "33333333-3333-4333-8333-333333333333", key: "article", name: "Article", cardinality: "many",
        fields: [{ id: fieldID, key: "image", name: "Image", type: "media" }],
      }] },
      revision: 0, published_revision: 0, records: [], selections: [],
      placements: [{ id: "placement-1", page_id: "page-1", page_name: "Home", feature_key: "hero", feature_name: "Hero", version: "1.0.0",
        inputs: [{ input_key: "article", kind: "record", entity_id: "33333333-3333-4333-8333-333333333333", fields: [{ input_path: "image", field_id: fieldID, media_accept: "raster-image" }] }],
      }],
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    const workspace = await api.contentEngine.workspace("ru");

    expect(workspace.placements[0]?.inputs[0]?.fields[0]?.type).toBe("media");
    expect(workspace.placements[0]?.inputs[0]?.fields[0]?.mediaAccept).toBe("raster-image");
  });

  it("preserves history cursors for the next request", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      items: [{
        id: "history-1", draft_revision: 4, content_revision: 2,
        created_at: "2026-11-18T10:00:00Z", record_count: 3,
      }],
      next_cursor: "opaque-history-cursor",
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("window", { location: { origin: "http://localhost" }, dispatchEvent: () => true });
    vi.stubGlobal("fetch", fetchMock);

    const page = await api.contentEngine.history("ru", "before", 25);

    const [input] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const url = new URL(input, "http://localhost");
    expect(url.pathname).toBe("/api/admin/content/history");
    expect(url.searchParams.get("locale")).toBe("ru");
    expect(url.searchParams.get("cursor")).toBe("before");
    expect(url.searchParams.get("limit")).toBe("25");
    expect(page.nextCursor).toBe("opaque-history-cursor");
    expect(page.items[0]?.contentRevision).toBe(2);
  });
});

describe("modular Website, Content, Forms and Router clients", () => {
  afterEach(() => vi.unstubAllGlobals());

  function stubApi(fetchMock: ReturnType<typeof vi.fn>) {
    vi.stubGlobal("window", { location: { origin: "http://localhost" }, dispatchEvent: () => true });
    vi.stubGlobal("document", { cookie: `zubrium_admin_csrf=${"a".repeat(43)}` });
    vi.stubGlobal("fetch", fetchMock);
  }

  it("lists Website snapshots through the typed, paginated API contract", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      items: [{ id: "22222222-2222-4222-8222-222222222222", page_id: "home", name: "Homepage", sequence: 1, revision: 3, feature_pins: {}, dependency_lock: [], state: "ready" }],
      next_cursor: "next-page",
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubApi(fetchMock);

    const page = await api.website.snapshots("home", "first-page", 20);

    const [input] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const url = new URL(input, "http://localhost");
    expect(url.pathname).toBe("/api/admin/snapshots");
    expect(url.searchParams.get("page_id")).toBe("home");
    expect(url.searchParams.get("cursor")).toBe("first-page");
    expect(url.searchParams.get("limit")).toBe("20");
    expect(page.next_cursor).toBe("next-page");
    expect(page.items[0]?.id).toBe("22222222-2222-4222-8222-222222222222");
  });

  it("preserves lifecycle state in the site editor snapshot choices", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      items: [{ id: "22222222-2222-4222-8222-222222222222", page_id: "home", name: "Child", sequence: 2, revision: 1, feature_pins: {}, dependency_lock: [], state: "provisioning" }],
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubApi(fetchMock);

    const page = await api.siteBuilder.contentSnapshots();

    expect(page.items[0]?.state).toBe("provisioning");
  });

  it("rejects snapshot lifecycle states outside the Website contract", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      id: "22222222-2222-4222-8222-222222222222",
      name: "Homepage",
      sequence: 1,
      revision: 1,
      feature_pins: {},
      dependency_lock: [],
      state: "draft",
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubApi(fetchMock);

    await expect(api.website.snapshot("22222222-2222-4222-8222-222222222222"))
      .rejects.toMatchObject({ code: "invalid_response", status: 502 });
  });

  it("creates a complete child snapshot idempotently and deletes by revision", async () => {
    const snapshotID = "22222222-2222-4222-8222-222222222222";
    const fetchMock = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({
      id: snapshotID, page_id: "homepage", parent_id: "11111111-1111-4111-8111-111111111111",
        name: "Child", sequence: 2, revision: 1, feature_pins: {}, dependency_lock: [], state: "provisioning",
      }), { status: 202, headers: { "Content-Type": "application/json" } }))
      .mockImplementationOnce(async () => new Response(null, { status: 204 }));
    stubApi(fetchMock);

    await api.website.createSnapshot({
      page_id: "homepage",
      parent_id: "11111111-1111-4111-8111-111111111111",
      name: "Child",
      expected_revision: 4,
      expected_content_revision: 8,
      payload: {
        config: {
          formatVersion: 3,
          pages: [{ id: "homepage", name: "Homepage", kind: "page", placements: [] }],
          routeTree: { id: "root", type: "site", children: [] },
          dataModel: { formatVersion: 1, entities: [] },
        } as unknown as SiteConfig,
        metadata: { formatVersion: 1, siteName: "Example", pages: {} },
      },
    }, "create-snapshot:request-0001");
    await api.website.deleteSnapshot(snapshotID, 7);

    const [createInput, createInit] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(createInput).toBe("/api/admin/snapshots");
    expect(createInit.method).toBe("POST");
    const createBody = JSON.parse(String(createInit.body));
    expect(createBody).toMatchObject({
      page_id: "homepage",
      expected_revision: 4,
      expected_content_revision: 8,
      payload: { config: { format_version: 3, pages: [{ id: "homepage" }] } },
    });
    expect(createBody.payload.config).not.toHaveProperty("routeTree");
    expect(createBody.payload.config).not.toHaveProperty("dataModel");
    expect(createBody.payload).not.toHaveProperty("design_system");
    expect(new Headers(createInit.headers).get("Idempotency-Key")).toBe("create-snapshot:request-0001");
    expect(new Headers(createInit.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
    const [deleteInput, deleteInit] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(deleteInput).toBe(`/api/admin/snapshots/${snapshotID}`);
    expect(deleteInit.method).toBe("DELETE");
    expect(new Headers(deleteInit.headers).get("If-Match")).toBe('"7"');
    expect(new Headers(deleteInit.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
  });

  it("uses the Website build contract with request idempotency and cookie CSRF", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      id: "build-1", snapshot_id: "snapshot-1", route_id: "route-1", route_revision: 2,
      locale: "ru-RU", locale_catalog_revision: 4,
      input_digest: "a".repeat(64), state: "queued",
      created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z",
    }), { status: 202, headers: { "Content-Type": "application/json" } }));
    stubApi(fetchMock);

    await api.website.buildSnapshot("snapshot-1", 3, "route-1", "ru-RU", "website-build:request-0001");

    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(input).toBe("/api/admin/builds");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({
      snapshot_id: "snapshot-1", expected_snapshot_revision: 3, route_id: "route-1", locale: "ru-RU",
    });
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("website-build:request-0001");
    expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
    expect(new Headers(init.headers).get("Authorization")).toBeNull();
    expect(init.credentials).toBe("same-origin");
  });

  it("rejects a Website build response without locale-bound required fields", async () => {
    stubApi(vi.fn(async () => new Response(JSON.stringify({
      id: "build-1", snapshot_id: "snapshot-1", state: "queued",
      created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z",
    }), { status: 202, headers: { "Content-Type": "application/json" } })));

    await expect(api.website.buildSnapshot("snapshot-1", 3, "route-1", "ru-RU", "website-build:request-0002"))
      .rejects.toMatchObject({ code: "invalid_response", status: 502 });
  });

  it("uses global Content locale contracts and global Forms submission revisions", async () => {
    const fetchMock = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({
        model_revision: 1,
        model_digest: "a".repeat(64),
        locale: "ru",
        locale_catalog_revision: 1,
        data_model: null,
        revision: 3, published_revision: 2, records: [],
      }), { status: 200, headers: { "Content-Type": "application/json" } }))
      .mockImplementationOnce(async () => new Response(null, { status: 204 }));
    stubApi(fetchMock);

    await api.contentEngine.saveWorkspaceDraft("ru", 2, [
      { clientKey: "draft-row-1", entityId: "model-1", sortOrder: 0, values: { title: "Draft" } },
    ], "content-save:request-0001");
    await api.formsEngine.deleteSubmission("submission-1", 7);

    const [contentInput, contentInit] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const contentURL = new URL(contentInput, "http://localhost");
    expect(contentURL.pathname).toBe("/api/admin/content/workspace");
    expect(contentURL.searchParams.get("locale")).toBe("ru");
    expect(contentInit.method).toBe("PUT");
    expect(JSON.parse(String(contentInit.body))).toEqual({
      expected_revision: 2,
      records: [{ client_key: "draft-row-1", entity_id: "model-1", sort_order: 0, values: { title: "Draft" } }],
    });
    expect(new Headers(contentInit.headers).get("Idempotency-Key")).toBe("content-save:request-0001");
    expect(new Headers(contentInit.headers).get("X-CSRF-Token")).toBe("a".repeat(43));

    const [formsInput, formsInit] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    const formsURL = new URL(formsInput, "http://localhost");
    expect(formsURL.pathname).toBe("/api/admin/forms/submissions/submission-1");
    expect(formsURL.searchParams.has("snapshot_id")).toBe(false);
    expect(formsInit.method).toBe("DELETE");
    expect(new Headers(formsInit.headers).get("If-Match")).toBe('"r7"');
    expect(new Headers(formsInit.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
  });

  it("reads and saves selections by stable page ID with both locale and page CAS", async () => {
    const pageID = "22222222-2222-4222-8222-222222222222";
    const selection = { page_id: pageID, placement_id: "33333333-3333-4333-8333-333333333333", input_key: "items", mode: "ids", record_ids: ["44444444-4444-4444-8444-444444444444"] };
    const response = (revision: number, selectionRevision: number) => ({
      page_id: pageID,
      page_snapshot_id: "55555555-5555-4555-8555-555555555555",
      locale: "ru",
      page_revision: 2,
      page_digest: "a".repeat(64),
      revision,
      selection_revision: selectionRevision,
      selections: [selection],
      placements: [{ id: selection.placement_id, page_id: pageID, page_name: "Главная", feature_key: "hero", feature_name: "Hero", version: "1.0.0", inputs: [] }],
      orphaned_selections: [],
    });
    const fetchMock = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify(response(7, 2)), { status: 200, headers: { "Content-Type": "application/json" } }))
      .mockImplementationOnce(async () => new Response(JSON.stringify(response(8, 3)), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);
    const model = { modelRevision: 1, modelDigest: "b".repeat(64), dataModel: { formatVersion: 1 as const, entities: [] } };

    const current = await api.contentEngine.pageSelections(pageID, "ru", model);
    expect(current.pageId).toBe(pageID);
    expect(current.revision).toBe(7);
    expect(current.selections[0]?.recordIds).toEqual([selection.record_ids[0]]);
    const saved = await api.contentEngine.savePageSelections(pageID, "ru", 7, 2, current.selections, "content-page-save:1", model);
    expect(saved.revision).toBe(8);
    expect(saved.selectionRevision).toBe(3);

    const [readInput] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(new URL(readInput, "http://localhost").pathname).toBe(`/api/admin/content/pages/${pageID}/selections`);
    const [saveInput, saveInit] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    const saveURL = new URL(saveInput, "http://localhost");
    expect(saveURL.pathname).toBe(`/api/admin/content/pages/${pageID}/selections`);
    expect(saveURL.searchParams.get("locale")).toBe("ru");
    expect(JSON.parse(String(saveInit.body))).toEqual({
      expected_revision: 7,
      expected_selection_revision: 2,
      selections: [{ placement_id: selection.placement_id, input_key: "items", mode: "ids", record_ids: selection.record_ids }],
    });
    expect(new Headers(saveInit.headers).get("Idempotency-Key")).toBe("content-page-save:1");
  });

  it("does not send Forms mutations with a zero revision", async () => {
    const fetchMock = vi.fn();
    stubApi(fetchMock);

    await expect(api.formsEngine.deleteSubmission("submission-1", 0))
      .rejects.toMatchObject({ code: "invalid_revision", status: 400 });
    await expect(api.formsEngine.setSubmissionStatus("submission-1", "read", 0))
      .rejects.toMatchObject({ code: "invalid_revision", status: 400 });
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("requires a form ID and filters submissions by the optional form key", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ items: [], next_cursor: "next" }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }));
    stubApi(fetchMock);

    await expect(api.formsEngine.submissions("", {})).rejects.toMatchObject({ code: "invalid_request", status: 400 });
    const page = await api.formsEngine.submissions("form-1", { key: "contact_request", state: "new" }, "cursor-1", 20);

    const [input] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const url = new URL(input, "http://localhost");
    expect(url.pathname).toBe("/api/admin/forms/submissions");
    expect(url.searchParams.get("form_id")).toBe("form-1");
    expect(url.searchParams.get("key")).toBe("contact_request");
    expect(url.searchParams.get("state")).toBe("new");
    expect(url.searchParams.get("cursor")).toBe("cursor-1");
    expect(url.searchParams.get("limit")).toBe("20");
    expect(url.searchParams.has("snapshot_id")).toBe(false);
    expect(page.next_cursor).toBe("next");
  });

  it("downloads a complete Forms CSV using the selected global filters", async () => {
    const fetchMock = vi.fn(async () => new Response("id,form_id,schema_version,state,created_at,values_json\n", {
      status: 200,
      headers: {
        "Content-Type": "text/csv; charset=utf-8",
        "Content-Disposition": 'attachment; filename="forms-form-1-submissions.csv"',
      },
    }));
    stubApi(fetchMock);

    const result = await api.formsEngine.exportSubmissions("form-1", { key: "contact_request", state: "new" });
    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const url = new URL(input, "http://localhost");
    expect(url.pathname).toBe("/api/admin/forms/submissions/export");
    expect(url.searchParams.has("snapshot_id")).toBe(false);
    expect(url.searchParams.get("form_id")).toBe("form-1");
    expect(url.searchParams.get("key")).toBe("contact_request");
    expect(url.searchParams.get("state")).toBe("new");
    expect(new Headers(init.headers).get("Accept")).toBe("text/csv");
    expect(init.credentials).toBe("same-origin");
    expect(result.filename).toBe("forms-form-1-submissions.csv");
    expect(result.blob.type).toBe("text/csv;charset=utf-8");
  });

  it("rejects non-CSV Forms export responses", async () => {
    const fetchMock = vi.fn(async () => new Response("{}", {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }));
    stubApi(fetchMock);

    await expect(api.formsEngine.exportSubmissions("form-1"))
      .rejects.toMatchObject({ code: "invalid_response", status: 502 });
  });

  it("creates and revises Router routes through idempotency and ETag contracts", async () => {
    const routeID = "01938f7a-68af-7c10-a51d-78b6ca125301";
    const route = {
      id: routeID, path: "/uploads/file",
      match: "exact", target: { kind: "core-file", file_id: "01938f7a-68af-7c10-a51d-78b6ca125302", disposition: "inline" }, state: "active",
      revision: 4, created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z",
    } as const;
    const fetchMock = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify(route), { status: 201, headers: { "Content-Type": "application/json" } }))
      .mockImplementationOnce(async () => new Response(JSON.stringify({ ...route, revision: 5 }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubApi(fetchMock);

    await api.router.routes.create({ path: route.path, match: route.match, target: route.target }, "router-route:request-0001");
    await api.router.routes.replaceTarget(routeID, { kind: "core-file", file_id: "01938f7a-68af-7c10-a51d-78b6ca125303", disposition: "inline" }, 4);

    const [createInput, createInit] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(createInput).toBe("/api/admin/router/routes");
    expect(new Headers(createInit.headers).get("Idempotency-Key")).toBe("router-route:request-0001");
    expect(JSON.parse(String(createInit.body))).toEqual({ path: route.path, match: route.match, target: route.target });
    expect(new Headers(createInit.headers).get("X-CSRF-Token")).toBe("a".repeat(43));

    const [replaceInput, replaceInit] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(replaceInput).toBe(`/api/admin/router/routes/${routeID}/target`);
    expect(new Headers(replaceInit.headers).get("If-Match")).toBe('"4"');
    expect(JSON.parse(String(replaceInit.body))).toEqual({ target: { kind: "core-file", file_id: "01938f7a-68af-7c10-a51d-78b6ca125303", disposition: "inline" } });
  });

  it("previews and clears all Router routes with a typed confirmation contract", async () => {
    const token = "a".repeat(64);
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({
        token, route_count: 3, idempotency_receipt_count: 4, max_atomic_records: 20, can_clear: true,
      }), { status: 200, headers: { "Content-Type": "application/json" } }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ route_count: 3, idempotency_receipt_count: 4,
        remaining_route_count: 0, remaining_idempotency_receipt_count: 0, next_token: "b".repeat(64), complete: true }), {
        status: 200, headers: { "Content-Type": "application/json" },
      }));
    stubApi(fetchMock);

    await expect(api.router.routes.cleanupPreview()).resolves.toMatchObject({ route_count: 3, idempotency_receipt_count: 4, can_clear: true });
    await expect(api.router.routes.clearBatch(token)).resolves.toMatchObject({ route_count: 3, idempotency_receipt_count: 4, complete: true });

    const [previewURL] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(previewURL).toBe("/api/admin/router/routes/clear-preview");
    const [clearURL, clearInit] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(clearURL).toBe("/api/admin/router/routes/clear");
    expect(clearInit.method).toBe("POST");
    expect(JSON.parse(String(clearInit.body))).toEqual({ expected_inventory: token, confirmation: "CLEAR ALL ROUTER ROUTES" });
    expect(new Headers(clearInit.headers).get("X-CSRF-Token")).toBe("a".repeat(43));
  });

  it("rejects cleanup preview counts that disagree with the atomic bound", async () => {
    stubApi(vi.fn().mockResolvedValue(new Response(JSON.stringify({
      token: "a".repeat(64), route_count: 2, idempotency_receipt_count: 3, max_atomic_records: 4, can_clear: true,
    }), { status: 200, headers: { "Content-Type": "application/json" } })));
    await expect(api.router.routes.cleanupPreview()).rejects.toMatchObject({ status: 502, code: "invalid_response" });
  });

  it("rejects malformed Router routes before UI code consumes them", async () => {
    const route = {
      id: "01938f7a-68af-7c10-a51d-78b6ca125301", path: "/uploads/file",
      match: "exact", target: { kind: "core-file", file_id: "01938f7a-68af-7c10-a51d-78b6ca125302", disposition: "inline" }, state: "active",
      revision: 4, created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z",
    };
    const cases = [
      { name: "route ID", value: { ...route, id: "route-id" } },
      { name: "legacy host-scoped route", value: { ...route, host: "old.example.test" } },
      { name: "unknown match mode", value: { ...route, match: "regex" } },
      { name: "prefix file route", value: { ...route, match: "prefix" } },
      { name: "missing disposition", value: { ...route, target: { kind: "core-file", file_id: route.target.file_id } } },
      { name: "unknown disposition", value: { ...route, target: { ...route.target, disposition: "download" } } },
      { name: "file ID", value: { ...route, target: { kind: "core-file", file_id: "file-id", disposition: "inline" } } },
      { name: "invalid upload FileSet ID", value: { ...route, target: {
        kind: "registered-operation", operation_id: "public.form-upload",
        operation_config: { enabled: true, access_group: "uploads", max_bytes: 1024, allowed_content_types: ["image/png"], file_set_id: "set-id" },
      } } },
    ];
    for (const testCase of cases) {
      const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ items: [testCase.value] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }));
      stubAdminBrowser(fetchMock);

      await expect(api.router.routes.list(), testCase.name).rejects.toMatchObject({ status: 502, code: "invalid_response" });
    }
  });

  it("accepts a Loader upload route with an optional FileSet search index", async () => {
    const route = {
      id: "01938f7a-68af-7c10-a51d-78b6ca125301", path: "/upload",
      match: "exact", target: { kind: "registered-operation", operation_id: "public.form-upload", operation_config: {
        enabled: true, access_group: "uploads", file_set_id: "01938f7a-68af-7c10-a51d-78b6ca125399",
        max_bytes: 1024, allowed_content_types: ["image/png", "application/pdf"],
      } }, state: "active", revision: 4,
      created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z",
    };
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ items: [route], next_cursor: null }), {
      status: 200, headers: { "Content-Type": "application/json" },
    }));
    stubAdminBrowser(fetchMock);

    const page = await api.router.routes.list();

    expect(page.items[0]?.target).toEqual(route.target);
    expect(page.next_cursor).toBeUndefined();
  });

  it("accepts localized static artifact routes from the Router API", async () => {
    const target = {
      kind: "static-site-artifact" as const,
      default_locale: "en-US",
      locale_targets: [
        { locale: "en-US", artifact_manifest_file_id: "01938f7a-68af-7c10-a51d-78b6ca125302" },
        { locale: "de-DE", artifact_manifest_file_id: "01938f7a-68af-7c10-a51d-78b6ca125303" },
      ],
    };
    const route = {
      id: "01938f7a-68af-7c10-a51d-78b6ca125301", path: "/site",
      match: "exact", target, state: "active", revision: 4,
      created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z",
    };
    stubAdminBrowser(vi.fn().mockResolvedValue(new Response(JSON.stringify({ items: [route] }), {
      status: 200, headers: { "Content-Type": "application/json" },
    })));

    await expect(api.router.routes.list()).resolves.toMatchObject({ items: [{ target }] });
  });

  it("accepts global form bindings and rejects snapshot-scoped route configs", async () => {
    const target = { kind: "registered-operation" as const, operation_id: "public.form-session", operation_config: {
      enabled: true, form_id: "44444444-4444-4444-8444-444444444444", schema_version: 3,
    } };
    const route = {
      id: "01938f7a-68af-7c10-a51d-78b6ca125301", path: "/forms/contact",
      match: "exact", target, state: "active", revision: 4,
      created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z",
    };
    stubAdminBrowser(vi.fn().mockResolvedValue(new Response(JSON.stringify({ items: [route] }), {
      status: 200, headers: { "Content-Type": "application/json" },
    })));

    await expect(api.router.routes.list()).resolves.toMatchObject({ items: [{ target }] });

    stubAdminBrowser(vi.fn().mockResolvedValue(new Response(JSON.stringify({ items: [{
      ...route,
      target: { ...target, operation_config: { ...target.operation_config, snapshot_id: "01938f7a-68af-7c10-a51d-78b6ca125399" } },
    }] }), { status: 200, headers: { "Content-Type": "application/json" } })));
    await expect(api.router.routes.list()).rejects.toMatchObject({ status: 502, code: "invalid_response" });
  });

  it("resolves route arguments before creating a Website snapshot", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      id: "snapshot-1", page_id: "home", name: "Home", sequence: 1, revision: 1, feature_pins: {}, dependency_lock: [], state: "ready",
      payload: { config: {
        format_version: 3,
        pages: [{ id: "home", name: "Home", kind: "page", placements: [{
          id: "placement-1", build: { featureKey: "form", version: "1.0.0" }, slot: "main",
          arguments: { formUrl: { source: "literal", value: "https://forms.example.test/forms/contact" } },
        }] }],
      }, metadata: { formatVersion: 1, siteName: "Example", pages: {} } },
    }), { status: 201, headers: { "Content-Type": "application/json" } }));
    stubApi(fetchMock);

    await api.siteBuilder.createSnapshotFrom({
      name: "Home",
      pageID: "home",
      config: {
        formatVersion: 3,
        pages: [{ id: "home", name: "Home", kind: "page", placements: [{
          id: "placement-1", build: { featureKey: "form", version: "1.0.0" }, slot: "main",
          arguments: { formUrl: { source: "route", route: { mode: "path", path: "/forms/contact", formId: "form-1", schemaVersion: 1 } } },
        }] }],
        routeTree: { id: "root", type: "site", children: [] },
      },
      metadata: { formatVersion: 1, siteName: "Example", pages: {} },
    });

    const [input, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(input).toBe("/api/admin/snapshots");
    const body = JSON.parse(String(init.body));
    expect(body.payload.config.pages[0].placements[0].arguments.formUrl).toEqual({
        source: "literal", value: "/forms/contact",
    });
    expect(JSON.stringify(body)).not.toContain("schemaVersion");
    expect(JSON.stringify(body)).not.toContain("routeTree");
  });

  it("reads the compiled Router operation limits and MIME allowlist", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ items: [{
      id: "public.form-upload", contract_version: 1, methods: ["POST"], max_request_bytes: 1048576,
      allowed_content_types: ["image/png", "application/pdf"],
    }] }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    const operations = await api.router.operations.list();
    const [input] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];

    expect(input).toBe("/api/admin/router/operations");
    expect(operations.items[0]).toEqual({
      id: "public.form-upload", contract_version: 1, methods: ["POST"], max_request_bytes: 1048576,
      allowed_content_types: ["image/png", "application/pdf"],
    });
  });

  it("rejects unsafe or malformed Router operation descriptors", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ items: [{
      id: "public.form-upload", contract_version: 1, methods: ["POST"], max_request_bytes: 1048576,
      allowed_content_types: ["text/html"],
    }] }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    await expect(api.router.operations.list()).rejects.toMatchObject({ status: 502, code: "invalid_response" });
  });

  it("lists FileSets using the Loader pagination contract for optional upload indexing", async () => {
    const fileSet = {
      id: "01938f7a-68af-7c10-a51d-78b6ca125399",
      namespace: "router/uploads",
      name: "Public uploads",
      managementGroup: "router_uploads",
      revision: 3,
      createdAt: "2026-11-18T10:00:00Z",
      updatedAt: "2026-11-18T10:00:00Z",
    };
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({
      items: [fileSet], nextCursor: "next-set-cursor",
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    const page = await api.media.fileSets({ query: "uploads", limit: 25, cursor: "previous-cursor" });
    const [input] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const url = new URL(input, "http://localhost");

    expect(url.pathname).toBe("/api/files/sets");
    expect(url.searchParams.get("q")).toBe("uploads");
    expect(url.searchParams.get("limit")).toBe("25");
    expect(url.searchParams.get("cursor")).toBe("previous-cursor");
    expect(page.items).toEqual([fileSet]);
    expect(page.next_cursor).toBe("next-set-cursor");
  });

  it("rejects malformed FileSet metadata before it can be used as upload configuration", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({
      items: [{ id: "set-id", namespace: "router/uploads", name: "Uploads", managementGroup: "router_uploads", revision: 1,
        createdAt: "2026-11-18T10:00:00Z", updatedAt: "2026-11-18T10:00:00Z" }],
      nextCursor: null,
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    stubAdminBrowser(fetchMock);

    await expect(api.media.fileSets()).rejects.toMatchObject({ status: 502, code: "invalid_response" });
  });
});
