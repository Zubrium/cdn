import { randomUUID } from "node:crypto";
import { request as httpRequest } from "node:http";
import { expect, test, type APIRequestContext } from "@playwright/test";
import { adminGet, adminWrite } from "../helpers/api";
import { adminURL, idempotencyKey, loginAdmin, publicURL } from "../helpers/target";

interface Schema {
  id: string;
  revision: number;
  version: number;
}
interface Submission {
  id: string;
  schema_version: number;
  values: Record<string, unknown>;
}

test("FORMS-005 enforces CSV limits and discards a file completed after session expiry", async ({ browser, playwright }) => {
  const { context, headers } = await loginAdmin(browser);
  const visitor = await playwright.request.newContext({ baseURL: publicURL });
  try {
    const key = `qa-${randomUUID()}`;
    const created = await adminWrite<Schema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { key, expected_revision: 0, fields: {
        message: { type: "text", required: true, min_length: 1, max_length: 25_000 },
        document: { type: "file", required: false, max_files: 1, max_file_bytes: 1024, allowed_content_types: ["image/png"] },
      } },
    });
    expect(created.status).toBe(200);
    const schema = created.body;
    const fileSet = await adminWrite<{ id: string }>(context.request, headers, "POST", "/api/files/sets", {
      body: { namespace: "e2e", name: key, managementGroup: "features" },
    });
    expect(fileSet.status).toBe(201);
    const binding = { enabled: true, form_id: schema.id, schema_version: schema.version };
    const prefix = `/qa/${key}`;
    for (const [operation, config] of [
      ["form-session", binding],
      ["form-submit", binding],
      ["form-upload", { enabled: true, access_group: "features", file_set_id: fileSet.body.id,
        max_bytes: 1024, allowed_content_types: ["image/png"], form: binding }],
    ] as const) {
      const route = await adminWrite(context.request, headers, "POST", "/api/admin/router/routes", {
        body: { path: `${prefix}/${operation}`, match: "exact",
          target: { kind: "registered-operation", operation_id: `public.${operation}`, operation_config: config } },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`${key}-${operation}`) },
      });
      expect(route.status, JSON.stringify(route.body)).toBe(201);
    }

    const sessionPath = `${prefix}/form-session`;
    const exportPath = `/api/admin/forms/submissions/export?form_id=${schema.id}`;
    const submit = async (label: string, message: string) => {
      expect((await visitor.post(sessionPath)).status()).toBe(201);
      const response = await visitor.post(`${prefix}/form-submit`, {
        headers: { "Idempotency-Key": idempotencyKey(`${key}-${label}`) }, data: { values: { message } },
      });
      expect(response.status(), await response.text()).toBe(201);
      expect((await visitor.delete(sessionPath)).status()).toBe(204);
      return (await response.json()).id as string;
    };
    const expectLimitedExport = async () => {
      const response = await context.request.get(exportPath, { headers });
      expect(response.status(), await response.text()).toBe(413);
      expect(response.headers()["content-type"]).toContain("application/json");
      expect(await response.text()).toContain("export_limit_exceeded");
      expect(response.headers()["content-disposition"]).toBeUndefined();
    };
    await test.step("CSV bounds reject the whole export", async () => {
      const bigID = await submit("oversized", "x".repeat(20_000));
      await expectLimitedExport();
      const bigPath = `/api/admin/forms/submissions/${bigID}`;
      const big = await adminGet(context.request, headers, bigPath);
      expect((await adminWrite(context.request, headers, "DELETE", bigPath, {
        extraHeaders: { "If-Match": big.headers.etag! },
      })).status).toBe(204);
      await submit("one", "first");
      await submit("two", "second");
      const csv = await context.request.get(exportPath, { headers });
      expect(csv.status(), await csv.text()).toBe(200);
      expect(await csv.text()).toContain("first");
      expect(await csv.text()).toContain("second");
      await submit("three", "third");
      for (let index = 3; index <= 30; index++) {
        await submit(`row-${index}`, `row-${index}`);
      }
      await expectLimitedExport();
    });

    await test.step("expiry while upload has an open request body", async () => {
      const session = await visitor.post(sessionPath);
      expect(session.status()).toBe(201);
      const expiresAt = Date.parse((await session.json()).expires_at);
      const cookie = (session.headers()["set-cookie"] ?? "").split(";", 1)[0]!;
      expect(Number.isFinite(expiresAt)).toBe(true);
      expect(cookie).toMatch(/^zubrium_form_/);
      const bytes = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64");
      const wait = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, Math.max(0, ms)));
      await wait(expiresAt - Date.now() - 8000);
      expect((await visitor.get(sessionPath)).status()).toBe(200);
      const expiredResponse = await new Promise<{ status: number; cookie: string }>((resolve, reject) => {
        const request = httpRequest(publicURL + `${prefix}/form-upload?field=document`, {
          method: "POST",
          headers: { Cookie: cookie, "Idempotency-Key": idempotencyKey(`${key}-stale`),
            "Content-Type": "image/png", "Content-Length": bytes.length },
        }, (response) => {
          response.resume();
          response.on("end", () => resolve({ status: response.statusCode ?? 0, cookie: (response.headers["set-cookie"] ?? []).join(";") }));
          response.on("error", reject);
        });
        request.on("error", reject);
        request.setTimeout(20_000, () => request.destroy(new Error("expiry upload timed out")));
        request.write(bytes.subarray(0, 12));
        void wait(expiresAt - Date.now() + 1000).then(() => request.end(bytes.subarray(12)));
      });
      expect(expiredResponse.status).toBe(404);
      expect(expiredResponse.cookie).toContain("Max-Age=0");
      const members = await adminGet<{ items: unknown[] }>(context.request, headers, `/api/files/sets/${fileSet.body.id}/files`);
      expect(members.status).toBe(200);
      expect(members.body.items).toEqual([]);
    });
  } finally {
    await visitor.dispose();
    await context.close();
  }
});

test("FORMS-LIVE-008 enforces CSV export concurrency and whole-result limits", async ({ browser, playwright }) => {
  const { context, headers } = await loginAdmin(browser);
  const visitor = await playwright.request.newContext({ baseURL: publicURL });
  try {
    const unique = randomUUID();
    const key = `qa-${unique}`;
    const created = await adminWrite<Schema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { key, expected_revision: 0, fields: {
        message: { type: "text", required: true, min_length: 1, max_length: 25_000 },
      } },
    });
    expect(created.status, JSON.stringify(created.body)).toBe(200);
    const schema = created.body;
    const binding = { enabled: true, form_id: schema.id, schema_version: schema.version };
    const prefix = `/qa/${unique}`;
    for (const [name, operationID] of [
      ["form-session", "public.form-session"],
      ["form-submit", "public.form-submit"],
    ] as const) {
      const route = await adminWrite(context.request, headers, "POST", "/api/admin/router/routes", {
        body: {
          path: `${prefix}/${name}`, match: "exact",
          target: { kind: "registered-operation", operation_id: operationID, operation_config: binding },
        },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`${key}-${name}`) },
      });
      expect(route.status, `register ${name}: ${JSON.stringify(route.body)}`).toBe(201);
    }

    const sessionPath = `${prefix}/form-session`;
    const submitPath = `${prefix}/form-submit`;
    const exportPath = `/api/admin/forms/submissions/export?form_id=${schema.id}`;
    const submit = async (label: string, message: string): Promise<string> => {
      const session = await visitor.post(sessionPath);
      expect(session.status(), `create ${label} session`).toBe(201);
      const accepted = await visitor.post(submitPath, {
        headers: { "Idempotency-Key": idempotencyKey(`${key}-${label}`) },
        data: { values: { message } },
      });
      expect(accepted.status(), `submit ${label}: ${await accepted.text()}`).toBe(201);
      const receipt = await accepted.json() as { id: string };
      expect((await visitor.delete(sessionPath)).status(), `clear ${label} session`).toBe(204);
      return receipt.id;
    };

    for (let index = 0; index < 30; index++) {
      await submit(`concurrent-${index}`, `concurrent-${index}`);
    }

    const concurrent = await Promise.all([
      context.request.get(`${adminURL}${exportPath}`, { headers }),
      context.request.get(`${adminURL}${exportPath}`, { headers }),
    ]);
    const complete = concurrent.find((response) => response.status() === 200);
    const busy = concurrent.find((response) => response.status() === 429);
    expect(concurrent.map((response) => response.status()).sort()).toEqual([200, 429]);
    expect(complete, "exactly one concurrent export completes").toBeTruthy();
    expect(busy, "the other concurrent export is rejected").toBeTruthy();
    expect(busy!.headers()["retry-after"]).toBe("1");
    expect(await busy!.text()).toContain("export_busy");
    const csv = await complete!.text();
    expect(complete!.headers()["content-type"]).toContain("text/csv");
    expect(csv.split(/\r?\n/).filter(Boolean)).toHaveLength(31);
    for (let index = 0; index < 30; index++) {
      expect(csv).toContain(`concurrent-${index}`);
    }

    const oversizedID = await submit("oversized-bytes", "x".repeat(20_000));
    const oversized = await context.request.get(`${adminURL}${exportPath}`, { headers });
    expect(oversized.status()).toBe(413);
    expect(oversized.headers()["content-type"]).toContain("application/json");
    expect(oversized.headers()["content-disposition"]).toBeUndefined();
    expect(await oversized.text()).toContain("export_limit_exceeded");
    const oversizedDetails = await adminGet<Submission>(context.request, headers, `/api/admin/forms/submissions/${oversizedID}`);
    expect(oversizedDetails.status).toBe(200);
    expect((await adminWrite(context.request, headers, "DELETE", `/api/admin/forms/submissions/${oversizedID}`, {
      extraHeaders: { "If-Match": oversizedDetails.headers.etag! },
    })).status).toBe(204);

    await submit("rows-30", "rows-30");
    const rowLimited = await context.request.get(`${adminURL}${exportPath}`, { headers });
    expect(rowLimited.status()).toBe(413);
    expect(rowLimited.headers()["content-type"]).toContain("application/json");
    expect(rowLimited.headers()["content-disposition"]).toBeUndefined();
    expect(await rowLimited.text()).toContain("export_limit_exceeded");
  } finally {
    await visitor.dispose();
    await context.close();
  }
});

test("FORMS-LIVE-009 revokes the Forms file-service grant without creating files or memberships", async ({ browser, playwright }) => {
  const { context, headers } = await loginAdmin(browser);
  const visitor = await playwright.request.newContext({ baseURL: publicURL });
  const unique = randomUUID();
  const key = `qa-${unique}`;
  let managerRequest: APIRequestContext | undefined;
  let managerID = "";
  let managerCredential = "";
  let servicePrincipalID = "";
  let originalFeaturesLevel: number | undefined;
  let grantMutationAttempted = false;
  try {
    servicePrincipalID = process.env.E2E_FORMS_SERVICE_PRINCIPAL_ID ?? "";
    expect(servicePrincipalID, "dedicated Forms service principal is configured").toMatch(
      /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i,
    );

    const createdManager = await adminWrite<{ id: string; credential: string }>(context.request, headers, "POST", "/api/admin/principals", {
      body: { name: `Forms grant QA ${unique}`, can_manage_administrators: true, group_access: { features: 2 } },
    });
    expect(createdManager.status, JSON.stringify(createdManager.body)).toBe(201);
    managerID = createdManager.body.id;
    managerCredential = createdManager.body.credential;
    const managerHeaders = {
      Origin: adminURL,
      Authorization: `Bearer ${managerCredential}`,
      Accept: "application/json",
    };
    managerRequest = await playwright.request.newContext({ extraHTTPHeaders: managerHeaders });
    const managerGroup = await adminGet<{ level: number }>(managerRequest, managerHeaders,
      `/api/admin/principals/${servicePrincipalID}/groups/features`);
    expect(managerGroup.status).toBe(200);
    originalFeaturesLevel = managerGroup.body.level;
    expect(originalFeaturesLevel, "E2E service identity has write access before revocation").toBe(2);

    const schemaResult = await adminWrite<Schema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { key, expected_revision: 0, fields: {
        document: { type: "file", required: false, max_files: 1, max_file_bytes: 1024, allowed_content_types: ["image/png"] },
      } },
    });
    expect(schemaResult.status, JSON.stringify(schemaResult.body)).toBe(200);
    const schema = schemaResult.body;
    const fileSetResult = await adminWrite<{ id: string }>(context.request, headers, "POST", "/api/files/sets", {
      body: { namespace: "e2e", name: key, managementGroup: "features" },
    });
    expect(fileSetResult.status, JSON.stringify(fileSetResult.body)).toBe(201);
    const binding = { enabled: true, form_id: schema.id, schema_version: schema.version };
    const prefix = `/qa/${unique}`;
    for (const [name, config] of [
      ["form-session", binding],
      ["form-upload", { enabled: true, access_group: "features", file_set_id: fileSetResult.body.id,
        max_bytes: 1024, allowed_content_types: ["image/png"], form: binding }],
    ] as const) {
      const route = await adminWrite(context.request, headers, "POST", "/api/admin/router/routes", {
        body: { path: `${prefix}/${name}`, match: "exact",
          target: { kind: "registered-operation", operation_id: `public.${name}`, operation_config: config } },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`${key}-${name}`) },
      });
      expect(route.status, `register ${name}: ${JSON.stringify(route.body)}`).toBe(201);
    }

    const sessionPath = `${prefix}/form-session`;
    const uploadPath = `${prefix}/form-upload?field=document`;
    const session = await visitor.post(sessionPath);
    expect(session.status()).toBe(201);
    const sessionCookie = (session.headers()["set-cookie"] ?? "").split(";", 1)[0]!;
    expect(sessionCookie).toMatch(/^zubrium_form_/);

    const listFeatureFiles = async (): Promise<string[]> => {
      const fileIDs: string[] = [];
      let cursor = "";
      do {
        const query = new URLSearchParams({ group: "features", limit: "100" });
        if (cursor) query.set("cursor", cursor);
        const response = await managerRequest!.get(`${adminURL}/api/files?${query}`, { headers: managerHeaders });
        if (response.status() !== 200) {
          throw new Error(`list Core files returned ${response.status()}: ${await response.text()}`);
        }
        const page = await response.json() as { items: Array<{ id: string }>; nextCursor?: string };
        fileIDs.push(...page.items.map((file) => file.id));
        cursor = page.nextCursor ?? "";
      } while (cursor);
      return fileIDs.sort();
    };
    const listSetFiles = async (): Promise<string[]> => {
      const response = await managerRequest!.get(`${adminURL}/api/files/sets/${fileSetResult.body.id}/files`, {
        headers: managerHeaders,
      });
      if (response.status() !== 200) {
        throw new Error(`list FileSet files returned ${response.status()}: ${await response.text()}`);
      }
      const result = await response.json() as { items: Array<{ id: string }> };
      return result.items.map((file) => file.id).sort();
    };
    const filesBefore = await listFeatureFiles();
    expect(await listSetFiles()).toEqual([]);

    grantMutationAttempted = true;
    const revoked = await adminWrite(context.request, headers, "PUT",
      `/api/admin/principals/${servicePrincipalID}/groups/features`, { body: { level: 0 } });
    expect(revoked.status, JSON.stringify(revoked.body)).toBe(204);
    const currentGrant = await adminGet<{ level: number }>(managerRequest, managerHeaders,
      `/api/admin/principals/${servicePrincipalID}/groups/features`);
    expect(currentGrant.status).toBe(200);
    expect(currentGrant.body.level).toBe(0);

    const stillRouted = await visitor.post(sessionPath);
    expect(stillRouted.status(), await stillRouted.text()).toBe(200);
    const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64");
    const denied = await visitor.post(uploadPath, {
      headers: { "Content-Type": "image/png", "Idempotency-Key": idempotencyKey(`${key}-revoked`) },
      data: png,
    });
    const deniedText = await denied.text();
    expect(denied.status(), deniedText).toBe(503);
    expect((JSON.parse(deniedText) as { error?: string }).error).toBe("unavailable");
    expect(await listSetFiles()).toEqual([]);
    expect(await listFeatureFiles()).toEqual(filesBefore);
    expect((await visitor.delete(sessionPath)).status()).toBe(204);
  } finally {
    let cleanupError: unknown;
    try {
      if (managerRequest && managerID && servicePrincipalID && originalFeaturesLevel !== undefined && grantMutationAttempted) {
        const restored = await managerRequest.put(`${adminURL}/api/admin/principals/${servicePrincipalID}/groups/features`, {
          headers: {
            Origin: adminURL,
            Authorization: `Bearer ${managerCredential}`,
            Accept: "application/json",
          },
          data: { level: originalFeaturesLevel },
        });
        expect(restored.status(), await restored.text()).toBe(204);
      }
    } catch (error) {
      cleanupError = error;
    }
    try {
      if (managerRequest && managerID) {
        const response = await managerRequest.delete(`${adminURL}/api/admin/principals/${managerID}`, {
          headers: {
            Origin: adminURL,
            Authorization: `Bearer ${managerCredential}`,
            Accept: "application/json",
          },
        });
        expect(response.status(), await response.text()).toBe(204);
      }
    } catch (error) {
      cleanupError ??= error;
    } finally {
      await managerRequest?.dispose();
      await visitor.dispose();
      await context.close();
    }
    if (cleanupError) throw cleanupError;
  }
});

test("FORMS-LIVE-007 expires submitted sessions and retries attachment cleanup", async ({ browser, playwright }) => {
  test.setTimeout(180_000);
  const { context, headers } = await loginAdmin(browser);
  const visitor = await playwright.request.newContext({ baseURL: publicURL });
  try {
    const unique = randomUUID();
    const key = `qa-${unique}`;
    const created = await adminWrite<Schema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { key, expected_revision: 0, fields: {
        document: { type: "file", required: true, max_files: 2, max_file_bytes: 1024, allowed_content_types: ["image/png"] },
      } },
    });
    expect(created.status, JSON.stringify(created.body)).toBe(200);
    const schema = created.body;
    const fileSet = await adminWrite<{ id: string }>(context.request, headers, "POST", "/api/files/sets", {
      body: { namespace: "e2e", name: key, managementGroup: "features" },
    });
    expect(fileSet.status, JSON.stringify(fileSet.body)).toBe(201);
    const binding = { enabled: true, form_id: schema.id, schema_version: schema.version };
    const prefix = `/qa/${unique}`;
    for (const [name, config] of [
      ["form-session", binding],
      ["form-submit", binding],
      ["form-upload", { enabled: true, access_group: "features", file_set_id: fileSet.body.id,
        max_bytes: 1024, allowed_content_types: ["image/png"], form: binding }],
    ] as const) {
      const route = await adminWrite(context.request, headers, "POST", "/api/admin/router/routes", {
        body: { path: `${prefix}/${name}`, match: "exact",
          target: { kind: "registered-operation", operation_id: `public.${name}`, operation_config: config } },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`${key}-${name}`) },
      });
      expect(route.status, `register ${name}: ${JSON.stringify(route.body)}`).toBe(201);
    }

    const sessionPath = `${prefix}/form-session`;
    const uploadPath = `${prefix}/form-upload?field=document`;
    const submitPath = `${prefix}/form-submit`;
    const session = await visitor.post(sessionPath);
    expect(session.status()).toBe(201);
    const expiresAt = Date.parse((await session.json()).expires_at);
    expect(Number.isFinite(expiresAt)).toBe(true);
    const sessionCookie = (session.headers()["set-cookie"] ?? "").split(";", 1)[0]!;
    expect(sessionCookie).toMatch(/^zubrium_form_/);
    const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64");
    const upload = async (label: string) => {
      const response = await visitor.post(uploadPath, {
        headers: { "Content-Type": "image/png", "Idempotency-Key": idempotencyKey(`${key}-${label}`) }, data: png,
      });
      expect(response.status(), `upload ${label}: ${await response.text()}`).toBe(201);
      return await response.json() as { attachment_id: string };
    };
    const usedAttachment = await upload("used");
    await upload("unused");
    const accepted = await visitor.post(submitPath, {
      headers: { "Idempotency-Key": idempotencyKey(`${key}-submit`) },
      data: { values: { document: [usedAttachment.attachment_id] } },
    });
    expect(accepted.status(), await accepted.text()).toBe(201);
    const receipt = await accepted.json() as { id: string };
    const stored = await adminGet<Submission>(context.request, headers, `/api/admin/forms/submissions/${receipt.id}`);
    expect(stored.status).toBe(200);
    const usedFileID = (stored.body.values.document as string[])[0]!;
    const fileSetPath = `/api/files/sets/${fileSet.body.id}/files`;
    const beforeExpiry = await adminGet<{ items: Array<{ id: string }> }>(context.request, headers, fileSetPath);
    expect(beforeExpiry.status).toBe(200);
    expect(beforeExpiry.body.items).toHaveLength(2);
    expect(beforeExpiry.body.items.map((item) => item.id)).toContain(usedFileID);
    const unusedFileID = beforeExpiry.body.items.find((item) => item.id !== usedFileID)!.id;

    await new Promise<void>((resolve) => setTimeout(resolve, Math.max(0, expiresAt - Date.now() + 10_000)));
    const cleanupDeadline = Date.now() + 20_000;
    let remaining: Array<{ id: string }> = [];
    while (Date.now() < cleanupDeadline) {
      const members = await adminGet<{ items: Array<{ id: string }> }>(context.request, headers, fileSetPath);
      expect(members.status).toBe(200);
      remaining = members.body.items;
      if (remaining.length === 1 && remaining[0]!.id === usedFileID) break;
      await new Promise<void>((resolve) => setTimeout(resolve, 500));
    }
    expect(remaining.map((item) => item.id)).toEqual([usedFileID]);
    expect((await adminGet(context.request, headers, `/api/files/objects/${unusedFileID}`)).status).toBe(404);
    expect((await adminGet(context.request, headers, `/api/files/objects/${usedFileID}`)).status).toBe(200);

    const expiredGet = await visitor.get(sessionPath, { headers: { Cookie: sessionCookie } });
    expect(expiredGet.status()).toBe(404);
    expect(expiredGet.headers()["set-cookie"]).toContain("Max-Age=0");
    const expiredSubmit = await visitor.post(submitPath, {
      headers: { Cookie: sessionCookie, "Idempotency-Key": idempotencyKey(`${key}-after-expiry`) },
      data: { values: { document: [usedAttachment.attachment_id] } },
    });
    expect(expiredSubmit.status()).toBe(404);
    expect(expiredSubmit.headers()["set-cookie"]).toContain("Max-Age=0");
    for (let attempt = 0; attempt < 2; attempt++) {
      const cancelled = await visitor.delete(sessionPath, { headers: { Cookie: sessionCookie } });
      expect(cancelled.status()).toBe(204);
      expect(cancelled.headers()["set-cookie"]).toContain("Max-Age=0");
    }
    const afterExpiry = await adminGet<Submission>(context.request, headers, `/api/admin/forms/submissions/${receipt.id}`);
    expect(afterExpiry.status).toBe(200);
    expect(afterExpiry.body.values).toEqual(stored.body.values);
    const submissions = await adminGet<{ items: Submission[] }>(context.request, headers,
      `/api/admin/forms/submissions?form_id=${schema.id}&limit=10`);
    expect(submissions.status).toBe(200);
    expect(submissions.body.items.map((item) => item.id)).toEqual([receipt.id]);
  } finally {
    await visitor.dispose();
    await context.close();
  }
});

test("E2E-FORMS-001 submits one owned attachment, exports it, deletes it, and rejects the old schema", async ({ browser, playwright }) => {
  const { context, headers } = await loginAdmin(browser);
  const host = "forms-lifecycle.example.test";
  const visitor = await playwright.request.newContext({ baseURL: publicURL, extraHTTPHeaders: { Host: host } });
  try {
    const unique = randomUUID();
    const key = `qa-${unique}`;
    const fields = {
      message: { type: "text", required: true, min_length: 1, max_length: 100 },
      document: { type: "file", required: true, max_files: 1, max_file_bytes: 1024, allowed_content_types: ["image/png"] },
    };
    const created = await adminWrite<Schema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { key, fields, expected_revision: 0 },
    });
    expect(created.status).toBe(200);
    const schema = created.body;
    const sets = await adminWrite<{ id: string }>(context.request, headers, "POST", "/api/files/sets", {
      body: { namespace: "e2e", name: key, managementGroup: "features" },
    });
    expect(sets.status).toBe(201);
    const fileSetID = sets.body.id;
    const binding = { enabled: true, form_id: schema.id, schema_version: schema.version };
    const prefix = `/qa/${unique}`;
    for (const [name, routeConfig] of [
      ["form-session", binding],
      ["form-submit", binding],
      ["form-upload", { enabled: true, access_group: "features", file_set_id: fileSetID, max_bytes: 1024,
        allowed_content_types: ["image/png"], form: binding }],
    ] as const) {
      const route = await adminWrite(context.request, headers, "POST", "/api/admin/router/routes", {
        body: {
          path: `${prefix}/${name}`, match: "exact",
          target: { kind: "registered-operation", operation_id: `public.${name}`, operation_config: routeConfig },
        },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`${name}-${unique}`) },
      });
      expect(route.status, `register ${name}: ${JSON.stringify(route.body)}`).toBe(201);
    }

    const sessionPath = `${prefix}/form-session`;
    const createdSession = await visitor.post(sessionPath);
    expect(createdSession.status()).toBe(201);
    const cookie = createdSession.headers()["set-cookie"];
    expect(cookie).toContain("HttpOnly");
    expect(cookie).toContain("SameSite=Strict");
    expect(cookie).not.toContain("Domain=");
    expect(createdSession.headers()["cache-control"]).toBe("no-store");
    const visitorSession = await createdSession.json();
    expect(visitorSession.token).toBeUndefined();
    const resumed = await visitor.post(sessionPath);
    expect(resumed.status()).toBe(200);
    expect((await resumed.json()).id).toBe(visitorSession.id);

    const bytes = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64");
    const uploadHeaders = { "Content-Type": "image/png", "Idempotency-Key": idempotencyKey(`form-file-${unique}`) };
    const upload = () => visitor.post(`${prefix}/form-upload?field=document`, { headers: uploadHeaders, data: bytes });
    const uploaded = await upload();
    expect(uploaded.status(), await uploaded.text()).toBe(201);
    const attachment = await uploaded.json();
    const repeatedUpload = await upload();
    expect(repeatedUpload.status()).toBe(200);
    expect((await repeatedUpload.json()).attachment_id).toBe(attachment.attachment_id);

    const fileSetPath = `/api/files/sets/${fileSetID}/files`;
    const members = await adminGet<{ items: Array<{ id: string }> }>(context.request, headers, fileSetPath);
    expect(members.status, JSON.stringify(members.body)).toBe(200);
    expect(members.body.items).toHaveLength(1);
    const fileID = members.body.items[0]!.id;
    const submitPath = `${prefix}/form-submit`;
    const values = { message: "=2+2", document: [attachment.attachment_id] };
    const submit = (formValues: typeof values) => visitor.post(submitPath, {
      headers: { "Idempotency-Key": idempotencyKey(`form-submit-${unique}`) },
      data: { values: formValues },
    });
    const accepted = await submit(values);
    expect(accepted.status(), await accepted.text()).toBe(201);
    const receipt = await accepted.json();
    expect((await (await submit(values)).json()).id).toBe(receipt.id);
    expect((await submit({ ...values, message: "changed" })).status()).toBe(409);
    const submissionPath = `/api/admin/forms/submissions/${receipt.id}`;
    const stored = await adminGet<Submission>(context.request, headers, submissionPath);
    expect(stored.status).toBe(200);
    expect(stored.body.values).toEqual({ message: values.message, document: [fileID] });
    expect(stored.body.schema_version).toBe(schema.version);

    const csv = await context.request.get(`/api/admin/forms/submissions/export?form_id=${schema.id}`, { headers });
    expect(csv.status()).toBe(200);
    expect(csv.headers()["content-type"]).toContain("text/csv");
    expect(await csv.text()).toContain("'=2+2");
    const deleted = await adminWrite(context.request, headers, "DELETE", submissionPath, {
      extraHeaders: { "If-Match": stored.headers.etag! },
    });
    expect(deleted.status, String(deleted.body)).toBe(204);
    expect((await adminGet(context.request, headers, submissionPath)).status).toBe(404);
    expect((await adminGet(context.request, headers, `/api/files/objects/${fileID}`)).status).toBe(404);
    expect((await adminGet<{ items: unknown[] }>(context.request, headers, fileSetPath)).body.items).toEqual([]);

    const active = await visitor.post(sessionPath);
    expect(active.status()).toBe(201);
    const cancelledUpload = await visitor.post(`${prefix}/form-upload?field=document`, {
      headers: { ...uploadHeaders, "Idempotency-Key": idempotencyKey(`cancelled-upload-${unique}`) },
      data: bytes,
    });
    expect(cancelledUpload.status()).toBe(201);
    const beforeCancel = await adminGet<{ items: Array<{ id: string }> }>(context.request, headers, fileSetPath);
    expect(beforeCancel.body.items).toHaveLength(1);
    const cancelledFileID = beforeCancel.body.items[0]!.id;
    const cancelled = await visitor.delete(sessionPath);
    expect(cancelled.status()).toBe(204);
    expect(cancelled.headers()["set-cookie"]).toContain("Max-Age=0");
    expect((await adminGet(context.request, headers, `/api/files/objects/${cancelledFileID}`)).status).toBe(404);
    expect((await adminGet<{ items: unknown[] }>(context.request, headers, fileSetPath)).body.items).toEqual([]);
    expect((await visitor.get(sessionPath)).status()).toBe(404);
    expect((await visitor.post(sessionPath)).status()).toBe(201);
    const updated = await adminWrite<Schema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { schema_id: schema.id, key, expected_revision: schema.revision, fields: { ...fields, note: { type: "text", required: false } } },
    });
    expect(updated.status).toBe(200);
    expect(updated.body.version).toBe(schema.version + 1);
    const stale = await visitor.post(sessionPath);
    expect(stale.status()).toBe(404);
    expect(stale.headers()["set-cookie"]).toContain("Max-Age=0");
    const renamed = await adminWrite<Schema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { schema_id: schema.id, key: `${key}-v2`, expected_revision: updated.body.revision, fields },
    });
    expect(renamed.status).toBe(200);
    expect(renamed.body.version).toBe(updated.body.version + 1);
    const loaded = await adminGet<Schema>(context.request, headers, `/api/admin/forms/schemas/${schema.id}`);
    expect(loaded.body.revision).toBe(renamed.body.revision);
  } finally {
    await visitor.dispose();
    await context.close();
  }
});

test("E2E-ROUTER-PATH-004 scopes upload replay by path and payload, independent of Host", async ({ browser, playwright }) => {
  const { context, headers } = await loginAdmin(browser);
  const publicHost = "first-upload-host.example.test";
  const visitor = await playwright.request.newContext({ baseURL: publicURL, extraHTTPHeaders: { Host: publicHost } });
  const aliasVisitor = await playwright.request.newContext({ baseURL: publicURL, extraHTTPHeaders: { Host: publicHost } });
  try {
    const unique = randomUUID();
    const key = `qa-${unique}`;
    const fields = {
      document: { type: "file", required: true, max_files: 1, max_file_bytes: 1024, allowed_content_types: ["image/png"] },
    };
    const created = await adminWrite<Schema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { key, fields, expected_revision: 0 },
    });
    expect(created.status).toBe(200);
    const schema = created.body;
    const fileSet = await adminWrite<{ id: string }>(context.request, headers, "POST", "/api/files/sets", {
      body: { namespace: "e2e", name: key, managementGroup: "features" },
    });
    expect(fileSet.status).toBe(201);
    const binding = { enabled: true, form_id: schema.id, schema_version: schema.version };
    const prefix = `/qa/${unique}`;
    const routes = [
      { name: "form-session", operationID: "public.form-session", config: binding },
      { name: "form-upload", operationID: "public.form-upload", config: { enabled: true, access_group: "features", file_set_id: fileSet.body.id,
        max_bytes: 1024, allowed_content_types: ["image/png"], form: binding } },
      { name: "form-upload-alias", operationID: "public.form-upload", config: { enabled: true, access_group: "features", file_set_id: fileSet.body.id,
        max_bytes: 1024, allowed_content_types: ["image/png"], form: binding } },
    ] as const;
    for (const route of routes) {
      const registered = await adminWrite(context.request, headers, "POST", "/api/admin/router/routes", {
        body: {
          path: `${prefix}/${route.name}`, match: "exact",
          target: { kind: "registered-operation", operation_id: route.operationID, operation_config: route.config },
        },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`${route.name}-${unique}`) },
      });
      expect(registered.status, `register ${route.name}: ${JSON.stringify(registered.body)}`).toBe(201);
    }

    const sessionPath = `${prefix}/form-session`;
    expect((await visitor.post(sessionPath)).status()).toBe(201);
    expect((await aliasVisitor.post(sessionPath)).status()).toBe(201);
    const bytes = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64");
    const requestKey = idempotencyKey(`same-upload-${unique}`);
    const upload = (context: typeof visitor, path: string, host: string, body: Buffer) => context.post(`${path}?field=document`, {
      headers: { "Content-Type": "image/png", "Idempotency-Key": requestKey, Host: host, "X-Forwarded-Host": "spoofed.example.test" },
      data: body,
    });

    const first = await upload(visitor, `${prefix}/form-upload`, publicHost, bytes);
    expect(first.status(), await first.text()).toBe(201);
    const firstAttachment = (await first.json()).attachment_id as string;
    const replay = await upload(visitor, `${prefix}/form-upload`, "second-upload-host.example.test", bytes);
    expect(replay.status(), await replay.text()).toBe(200);
    expect((await replay.json()).attachment_id).toBe(firstAttachment);

    const changedBytes = Buffer.from(bytes);
    changedBytes[0] = changedBytes[0]! ^ 0xff;
    expect((await upload(visitor, `${prefix}/form-upload`, publicHost, changedBytes)).status()).toBe(409);

    const otherPath = await upload(aliasVisitor, `${prefix}/form-upload-alias`, publicHost, bytes);
    expect(otherPath.status(), await otherPath.text()).toBe(201);
    expect((await otherPath.json()).attachment_id).not.toBe(firstAttachment);
  } finally {
    await aliasVisitor.dispose();
    await visitor.dispose();
    await context.close();
  }
});
