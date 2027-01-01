import { createHash, randomUUID } from "node:crypto";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";

const adminURL = required("E2E_ADMIN_URL").replace(/\/+$/, "");
const publicURL = required("E2E_PUBLIC_URL").replace(/\/+$/, "");
const credential = required("E2E_BOOTSTRAP_CREDENTIAL");
const runId = required("E2E_RUN_ID");
const statePath = required("E2E_STATE_FILE");
const modelEntityID = "d6f6bc4f-7d24-4e6e-8d9c-c80c72cfb6a1";
const modelTitleFieldID = "eb61e434-98a1-4f2c-a6d0-43a6e25de1cb";
const modelMediaFieldID = "a070e7f2-b014-4f8c-8d77-079c8f3e16ae";
const mode = process.argv[2];
if (!["study", "study-replay", "provision-services", "prepare", "fixtures", "baseline", "loader-resume", "build-recovery-start", "build-recovery-assert", "forms-pending-prepare", "forms-submit-interrupted", "forms-resume", "forms-accepted-assert", "provider-prepare", "provider-fixtures", "provider-publish", "provider-baseline"].includes(mode)) {
  throw new Error("usage: setup.mjs study|study-replay|provision-services|prepare|fixtures|baseline|loader-resume|build-recovery-start|build-recovery-assert|forms-pending-prepare|forms-submit-interrupted|forms-resume|forms-accepted-assert|provider-prepare|provider-fixtures|provider-publish|provider-baseline");
}

function required(name) {
  const value = process.env[name];
  if (!value || !value.trim()) throw new Error(`missing ${name}`);
  return value;
}

function key(kind) {
  return `e2e-${runId}-${kind}`.replace(/[^A-Za-z0-9._:-]/g, "-").slice(0, 128);
}

function sha256(data) {
  return createHash("sha256").update(data).digest("hex");
}

function deterministicSubmissionID(sessionID, idempotencyKey) {
  const digest = createHash("sha256")
    .update(`forms-submission-v1\0${sessionID}\0${sha256(idempotencyKey)}`)
    .digest()
    .subarray(0, 16);
  digest[6] = (digest[6] & 0x0f) | 0x50;
  digest[8] = (digest[8] & 0x3f) | 0x80;
  const hex = digest.toString("hex");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

class AdminClient {
  constructor(loginCredential = credential) {
    this.origin = adminURL;
    this.cookies = new Map();
    this.csrf = "";
    this.loginCredential = loginCredential;
  }

  async request(method, path, options = {}) {
    const url = new URL(path, this.origin);
    const headers = { Origin: this.origin, ...(options.headers ?? {}) };
    if (this.cookies.size > 0) {
      headers.Cookie = [...this.cookies].map(([name, value]) => `${name}=${value}`).join("; ");
    }
    if (this.csrf) headers["X-CSRF-Token"] = this.csrf;
    let body;
    if (options.body !== undefined) {
      headers["Content-Type"] = "application/json";
      body = JSON.stringify(options.body);
    } else if (options.raw !== undefined) {
      body = options.raw;
    }
    const response = await fetch(url, { method, headers, body });
    for (const value of response.headers.getSetCookie?.() ?? []) {
      const pair = value.split(";", 1)[0];
      const index = pair.indexOf("=");
      if (index > 0) this.cookies.set(pair.slice(0, index), pair.slice(index + 1));
    }
    const text = await response.text();
    let payload = text;
    if ((response.headers.get("content-type") ?? "").includes("application/json") && text) {
      try {
        payload = JSON.parse(text);
      } catch {
        // Keep raw text for better diagnostics.
      }
    }
    if (!response.ok) {
      const detail = typeof payload === "string" ? payload.slice(0, 300) : JSON.stringify(payload).slice(0, 300);
      throw new Error(`${method} ${url.pathname} returned ${response.status}: ${detail}`);
    }
    return { status: response.status, headers: response.headers, body: payload };
  }

  async login() {
    const response = await this.request("POST", "/api/admin/session", {
      body: { credential: this.loginCredential },
      headers: { "Content-Type": "application/json" },
    });
    if (!response.body?.principal) throw new Error("admin login returned no principal");
    this.principal = response.body.principal;
    this.csrf = this.cookies.get("zubrium_admin_csrf") ?? "";
    if (!this.csrf) throw new Error("admin login returned no CSRF cookie");
    return this;
  }

  async json(method, path, body, extraHeaders) {
    const response = await this.request(method, path, { body, headers: extraHeaders });
    return response.body;
  }

  async poll(path, predicate, label, timeoutMs = 180_000) {
    const deadline = Date.now() + timeoutMs;
    let last;
    while (Date.now() < deadline) {
      last = await this.json("GET", path);
      if (predicate(last)) return last;
      await new Promise((resolve) => setTimeout(resolve, 1_000));
    }
    throw new Error(`${label} timed out: ${JSON.stringify(last).slice(0, 400)}`);
  }
}

async function workflowDiagnostics(client, owner = "engine.publication") {
  try {
    const page = await client.json("GET", "/api/coordinator/workflows?limit=100");
    const workflows = (page?.items ?? [])
      .filter((workflow) => workflow.owner_engine_id === owner)
      .slice(0, 20);
    return await Promise.all(workflows.map(async (workflow) => {
      const detail = await client.json(
        "GET",
        `/api/coordinator/workflows/${encodeURIComponent(workflow.id)}?limit=100`,
      );
      return {
        id: workflow.id,
        state: detail?.workflow?.state ?? workflow.state,
        tasks: (detail?.tasks?.items ?? []).map((task) => ({
          operation_id: task.worker?.operation_id,
          emission_key: task.emission_key,
          state: task.state,
          attempts: task.attempts,
          max_attempts: task.max_attempts,
          error_code: task.error_code,
          ...(owner === "engine.publication" ? { result: task.result } : {}),
        })),
      };
    }));
  } catch (error) {
    return { unavailable: String(error).slice(0, 300) };
  }
}

const crcTable = (() => {
  const table = new Uint32Array(256);
  for (let index = 0; index < 256; index += 1) {
    let value = index;
    for (let bit = 0; bit < 8; bit += 1) {
      value = value & 1 ? 0xedb88320 ^ (value >>> 1) : value >>> 1;
    }
    table[index] = value >>> 0;
  }
  return table;
})();

function crc32(buffer) {
  let value = 0xffffffff;
  for (const byte of buffer) value = crcTable[(value ^ byte) & 0xff] ^ (value >>> 8);
  return (value ^ 0xffffffff) >>> 0;
}

function makeZip(entries) {
  const locals = [];
  const centrals = [];
  let offset = 0;
  for (const [name, content] of entries) {
    const nameBuffer = Buffer.from(name, "utf8");
    const data = Buffer.isBuffer(content) ? content : Buffer.from(content, "utf8");
    const checksum = crc32(data);
    const local = Buffer.alloc(30 + nameBuffer.length);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(0, 6);
    local.writeUInt16LE(0, 8);
    local.writeUInt16LE(0, 10);
    local.writeUInt16LE(0x0021, 12);
    local.writeUInt32LE(checksum, 14);
    local.writeUInt32LE(data.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(nameBuffer.length, 26);
    local.writeUInt16LE(0, 28);
    nameBuffer.copy(local, 30);
    locals.push(local, data);

    const central = Buffer.alloc(46 + nameBuffer.length);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(20, 4);
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0, 8);
    central.writeUInt16LE(0, 10);
    central.writeUInt16LE(0, 12);
    central.writeUInt16LE(0x0021, 14);
    central.writeUInt32LE(checksum, 16);
    central.writeUInt32LE(data.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(nameBuffer.length, 28);
    central.writeUInt16LE(0, 30);
    central.writeUInt16LE(0, 32);
    central.writeUInt16LE(0, 34);
    central.writeUInt16LE(0, 36);
    central.writeUInt32LE(0, 38);
    central.writeUInt32LE(offset, 42);
    nameBuffer.copy(central, 46);
    centrals.push(central);
    offset += local.length + data.length;
  }
  const centralSize = centrals.reduce((sum, entry) => sum + entry.length, 0);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(0, 4);
  end.writeUInt16LE(0, 6);
  end.writeUInt16LE(centrals.length, 8);
  end.writeUInt16LE(centrals.length, 10);
  end.writeUInt32LE(centralSize, 12);
  end.writeUInt32LE(offset, 16);
  end.writeUInt16LE(0, 20);
  return Buffer.concat([...locals, ...centrals, end]);
}

async function readState() {
  return JSON.parse(await readFile(statePath, "utf8"));
}

async function writeState(state) {
  await writeFile(statePath, `${JSON.stringify(state, null, 2)}\n`, { mode: 0o600 });
}

async function uploadFile(client, bytes, { name = "e2e-feature.zip", contentType = "application/zip" } = {}) {
  const digest = sha256(bytes);
  const begin = await client.json(
    "POST",
    "/api/files/uploads",
    {
      name,
      contentType,
      size: bytes.length,
      sha256: digest,
      groups: ["features"],
    },
    { "Idempotency-Key": key(`upload-${name}`) },
  );
  if (begin.state === "committed" && begin.fileId) return { id: begin.fileId, digest };
  let session = begin;
  const partSize = session.partSize;
  for (let index = 0; index * partSize < bytes.length; index += 1) {
    const part = bytes.subarray(index * partSize, (index + 1) * partSize);
    session = await client.request(
      "PUT",
      `/api/files/uploads/${encodeURIComponent(session.id)}/parts/${index + 1}`,
      {
        raw: part,
        headers: {
          "Content-Type": "application/octet-stream",
          "X-Content-SHA256": sha256(part),
        },
      },
    ).then((response) => response.body);
  }
  const committed = await client.request(
    "POST",
    `/api/files/uploads/${encodeURIComponent(session.id)}/commit`,
    {},
  );
  return { id: committed.body.id, digest };
}

function canonicalJSON(value) {
  if (Array.isArray(value)) return `[${value.map(canonicalJSON).join(",")}]`;
  if (value && typeof value === "object") {
    return `{${Object.keys(value).sort().map((key) => `${JSON.stringify(key)}:${canonicalJSON(value[key])}`).join(",")}}`;
  }
  return JSON.stringify(value);
}

async function uploadBootstrapArtifact(client, locale) {
  const html = Buffer.from(`<!doctype html><html lang="${locale}"><main>bootstrap ${locale}</main></html>`);
  const document = await uploadFile(client, html, { name: `bootstrap-${locale}.html`, contentType: "text/html; charset=utf-8" });
  const manifest = {
    format: "static-page-artifact/v1",
    digest: "",
    document: { file_id: document.id, content_type: "text/html; charset=utf-8", sha256: document.digest, size: html.length },
    assets: {},
  };
  const { digest: _digest, ...payload } = manifest;
  manifest.digest = `sha256:${sha256(canonicalJSON(payload))}`;
  const encoded = Buffer.from(JSON.stringify(manifest));
  const uploaded = await uploadFile(client, encoded, { name: `bootstrap-${locale}.json`, contentType: "application/json" });
  return uploaded.id;
}

function localeManifestFileID(route, locale) {
  const target = route.target;
  if (target?.kind !== "static-site-artifact") return undefined;
  return target.locale_targets?.find((entry) => entry.locale === locale)
    ?.artifact_manifest_file_id;
}

async function publishWorkspace(client, locale) {
  const workspace = await client.json(
    "GET",
    `/api/admin/content/workspace?locale=${encodeURIComponent(locale)}`,
  );
  await client.json(
    "POST",
    `/api/admin/content/workspace/publish?locale=${encodeURIComponent(locale)}`,
    {
      expected_revision: workspace.revision,
    },
    { "Idempotency-Key": key(`prepare-publish-${locale}`) },
  );
}

async function buildArtifact(client, snapshotID, locale) {
  const job = await client.json(
    "POST",
    "/api/admin/builds",
    { snapshot_id: snapshotID, locale },
    { "Idempotency-Key": key(`build-${locale}`) },
  );
  const ready = await client.poll(
    `/api/admin/builds/${encodeURIComponent(job.id)}`,
    (value) => value.state === "ready" || value.state === "failed",
    `build ${locale}`,
  );
  if (ready.state !== "ready" || !ready.artifact_manifest_file_id) {
    throw new Error(`build ${locale} failed: ${JSON.stringify(ready).slice(0, 400)}`);
  }
  return ready.artifact_manifest_file_id;
}

async function providerBuildDiagnostic(client, page) {
  try {
    const snapshot = await client.json("GET", `/api/admin/snapshots/${encodeURIComponent(page.snapshotID)}`);
    const job = await client.json("POST", "/api/admin/builds", {
      snapshot_id: page.snapshotID,
      expected_snapshot_revision: snapshot.revision,
      route_id: page.routeID,
      locale: "en-US",
    }, { "Idempotency-Key": key(`provider-diagnostic-build-${page.routeID}`) });
    const result = await client.poll(
      `/api/admin/builds/${encodeURIComponent(job.id)}`,
      (value) => value.state === "ready" || value.state === "failed",
      `provider diagnostic build ${page.path}`,
      600_000,
    );
    return { route_id: page.routeID, snapshot_id: page.snapshotID, build_id: job.id,
      state: result.state, error_code: result.error_code, artifact_manifest_file_id: result.artifact_manifest_file_id };
  } catch (error) {
    return { route_id: page.routeID, snapshot_id: page.snapshotID, error: String(error).slice(0, 800) };
  }
}

const client = await new AdminClient().login();

function multipartFixture() {
  // The disposable configuration sets this Loader part size explicitly.
  return Buffer.concat([Buffer.alloc(1_048_576, 0x41), Buffer.from("resumed after restart")]);
}

async function beginUpload(client, name, bytes) {
  return client.json("POST", "/api/files/uploads", {
    name, contentType: "application/octet-stream", size: bytes.length,
    sha256: sha256(bytes), groups: ["features"],
  }, { "Idempotency-Key": key(name) });
}

async function putPart(client, uploadID, number, bytes) {
  return client.request("PUT", `/api/files/uploads/${uploadID}/parts/${number}`, {
    raw: bytes,
    headers: { "Content-Type": "application/octet-stream", "X-Content-SHA256": sha256(bytes) },
  });
}

if (mode === "provision-services") {
  const specifications = [
    { key: "router", name: `Router file service ${runId}`, group_access: { router_routes: 2, features: 2 } },
    { key: "forms", name: `Forms file service ${runId}`, group_access: { features: 2 } },
    { key: "content", name: `Content service ${runId}`, group_access: { content: 2, features: 1 } },
    { key: "website", name: `Website service ${runId}`, group_access: { features: 2, coordinator_jobs: 2 } },
  ];
  const serviceCredentials = {};
  for (const specification of specifications) {
    const created = await client.json("POST", "/api/admin/principals", {
      name: specification.name,
      can_manage_administrators: false,
      group_access: specification.group_access,
    });
    const authenticated = await new AdminClient(created.credential).login();
    if (authenticated.principal?.id !== created.id) {
      throw new Error(`${specification.key} credential did not authenticate the principal created for this run`);
    }
    serviceCredentials[specification.key] = { id: created.id, credential: created.credential };
  }
  await writeState({ runId, serviceCredentials });
  process.stdout.write(`Compose service identities provisioned and authenticated: ${Object.keys(serviceCredentials).join(", ")}\n`);
} else if (mode === "build-recovery-start") {
  const state = await readState();
  const snapshot = await client.json(
    "GET",
    `/api/admin/snapshots/${encodeURIComponent(state.snapshotID)}`,
  );
  const route = state.routes?.[0];
  if (!route?.id || snapshot.state !== "ready" || snapshot.revision < 1) {
    throw new Error("WEB-038 requires a ready snapshot and its configured route");
  }
  process.stdout.write(`WEB-038 request input: snapshot=${snapshot.id} revision=${snapshot.revision} route=${route.id} locale=en-US\n`);
  const job = await client.json("POST", "/api/admin/builds", {
    snapshot_id: snapshot.id,
    expected_snapshot_revision: snapshot.revision,
    route_id: route.id,
    locale: "en-US",
  }, { "Idempotency-Key": key("website-build-recovery") });
  process.stdout.write(`WEB-038 request returned before injected crash: build=${job.id} state=${job.state}\n`);
} else if (mode === "build-recovery-assert") {
  const state = await readState();
  const buildID = required("E2E_BUILD_RECOVERY_ID");
  const snapshot = await client.json(
    "GET",
    `/api/admin/snapshots/${encodeURIComponent(state.snapshotID)}`,
  );
  const route = state.routes?.[0];
  if (!route?.id || snapshot.state !== "ready" || snapshot.revision < 1) {
    throw new Error("WEB-038 recovery inputs changed unexpectedly");
  }
  const path = `/api/admin/builds/${encodeURIComponent(buildID)}`;
  const job = await client.poll(
    path,
    (value) => value.state === "ready" || value.state === "failed" || value.state === "cancelled",
    "recovered production prerender build",
    240_000,
  );
  if (job.state !== "ready") {
    throw new Error(`WEB-038 recovered build did not become ready: ${JSON.stringify(job).slice(0, 500)}`);
  }
  const replay = await client.json("POST", "/api/admin/builds", {
    snapshot_id: snapshot.id,
    expected_snapshot_revision: snapshot.revision,
    route_id: route.id,
    locale: "en-US",
  }, { "Idempotency-Key": key("website-build-recovery") });
  if (replay.id !== buildID || replay.state !== "ready") {
    throw new Error(`WEB-038 idempotency replay changed build identity/state: ${JSON.stringify(replay).slice(0, 400)}`);
  }
  process.stdout.write(`WEB-038 production build recovered and replayed: build=${buildID} state=${job.state}\n`);
} else if (mode === "prepare") {
  await client.json(
    "PUT",
    "/api/admin/content/locales",
    {
      expected_revision: 0,
      locales: ["en-US", "de-DE"],
      default_locale: "en-US",
    },
    { "Idempotency-Key": key("locales") },
  );
  await client.json("PUT", "/api/admin/model", {
    expected_revision: 0,
    data_model: {
      formatVersion: 1,
      entities: [{
        id: modelEntityID,
        key: "e2e_article",
        name: "E2E Article",
        cardinality: "many",
        fields: [
          { id: modelTitleFieldID, key: "title", name: "Title", type: "text" },
          { id: modelMediaFieldID, key: "cover", name: "Private cover", type: "media" },
        ],
      }],
    },
  });
  const fileSet = await client.json("POST", "/api/files/sets", {
    namespace: "e2e",
    name: `e2e-features-${runId}`,
    managementGroup: "features",
  });
  const formsService = await client.json("POST", "/api/admin/principals", {
    name: `Forms file service ${runId}`,
    can_manage_administrators: false,
    group_access: { features: 2 },
  });
  await writeState({ runId, fileSetID: fileSet.id,
    formsServicePrincipalID: formsService.id, formsServiceCredential: formsService.credential });
  process.stdout.write(`E2E prepare complete (run ${runId})\n`);
} else if (mode === "baseline") {
  // Preparation publications resume only after the final config supplies their
  // route bindings. Wait for every expected locale workflow to settle before
  // checking all configured route targets. Coordinator task completion alone
  // does not prove that each publication target activated successfully.
  const state = await readState();
  let workflowPage;
  try {
    workflowPage = await client.poll(
      "/api/coordinator/workflows?limit=100",
      (page) => {
        const workflows = (page?.items ?? []).filter((workflow) => workflow.owner_engine_id === "engine.publication");
        return workflows.length >= state.locales.length && workflows.every(
          (workflow) => ["succeeded", "failed", "cancelled"].includes(workflow.state),
        );
      },
      "baseline locale publication workflows",
    );
  } catch (error) {
    const diagnostics = await workflowDiagnostics(client);
    throw new Error(`${error.message}; publication_workflows=${JSON.stringify(diagnostics).slice(0, 6000)}`);
  }

  const settledRoutes = await Promise.all(state.routes.map(async (route) => ({
    route,
    view: await client.json("GET", `/api/admin/router/routes/${encodeURIComponent(route.id)}`),
  })));
  const unsettled = settledRoutes.flatMap(({ route, view }) => state.locales.flatMap((locale) => {
    const current = localeManifestFileID(view, locale);
    return current && current !== route.initial[locale]
      ? []
      : [{ route_id: route.id, path: route.path, locale, initial: route.initial[locale], current }];
  }));
  if (unsettled.length > 0) {
    const workflows = (workflowPage?.items ?? []).filter((workflow) => workflow.owner_engine_id === "engine.publication");
    const diagnostics = await workflowDiagnostics(client);
    const message = `baseline publication left route targets unchanged: ${JSON.stringify(unsettled)}; ` +
      `workflow_states=${JSON.stringify(workflows.map(({ id, state }) => ({ id, state })))}; ` +
      `publication_workflows=${JSON.stringify(diagnostics).slice(0, 6000)}`;
    throw new Error(message);
  }
  for (const { route, view } of settledRoutes) {
    route.initial = Object.fromEntries(state.locales.map((locale) => [locale, localeManifestFileID(view, locale)]));
  }
  await writeState(state);
  process.stdout.write(`E2E baseline complete (run ${runId})\n`);
} else if (mode === "fixtures") {
  const state = await readState();
  const featureKey = "e2e-page";
  const featureVersion = "1.0.0";
  const manifest = {
    formatVersion: 3,
    key: featureKey,
    name: "E2E Page",
    version: featureVersion,
    engineApi: "website-runtime-api/v2",
    composition: { ui: true, document: false, modes: ["prerender", "client"], slots: [], exports: [] },
    arguments: { type: "object", properties: {
      secondary: { type: "string" },
      hero: { type: "string", format: "media", title: "Hero image", "x-media": { accept: "image" } },
    } },
    dataInputs: [{
      key: "articles", kind: "collection",
      fields: [
        { path: "/title", type: "text" },
        { path: "/cover", type: "media", profile: { "x-media": { accept: "file" } } },
      ],
    }],
    designTokens: [
      { key: "heading-size", label: "Heading size", group: "Typography", kind: "length", default: { number: 24, unit: "px" } },
      { key: "heading-font", label: "Heading font", group: "Typography", kind: "font", default: { font: "system-ui" } },
      { key: "accent", label: "Accent", group: "Color", kind: "color", default: { color: { hex: "#445566", opacity: 100 } } },
    ],
    runtime: { abi: "static-lifecycle", origins: [], entry: "assets/app.js", styles: ["assets/feature.css"] },
  };
  const archive = makeZip([
    ["manifest.json", `${JSON.stringify(manifest)}\n`],
    ["assets/app.js", `
export function render(root, context) {
  if (context.arguments.secondary) {
    const heading = document.createElement('h2');
    heading.textContent = context.arguments.secondary;
    root.append(heading);
    return;
  }
  const title = document.createElement('h1');
  title.className = 'e2e-theme-probe';
  title.textContent = context.content.articles?.[0]?.title || context.route.path;
  title.dataset.rendered = context.locale;
  title.dataset.route = context.route.path;
  root.append(title);
  if (context.systemAssets?.logoUrl) {
    const logo = document.createElement('img');
    logo.src = context.systemAssets.logoUrl;
    logo.alt = 'E2E theme logo';
    root.prepend(logo);
  }
}
export function hydrate(root, context) {
  if (context.arguments.secondary) {
    root.dataset.hydrateAttempted = 'true';
    throw new Error('test sibling hydrate failure');
  }
  root.querySelector('h1').dataset.hydrated = 'true';
}
export function update() {}
export function dispose() {}
`],
    ["assets/feature.css", ".e2e-theme-probe { color: var(--feature-e2e-page-accent); font-size: var(--feature-e2e-page-heading-size); font-family: var(--feature-e2e-page-heading-font); }\nh2 { text-decoration: underline; }\n"],
  ]);
  const uploaded = await uploadFile(client, archive);

  const importJob = await client.json(
    "POST",
    "/api/admin/feature-imports",
    { source_file_id: uploaded.id, expected_sha256: uploaded.digest },
    { "Idempotency-Key": key("feature-import") },
  );
  const imported = await client.poll(
    `/api/admin/feature-imports/${encodeURIComponent(importJob.id)}`,
    (value) => value.state === "ready" || value.state === "succeeded" || value.state === "failed" || value.state === "cancelled",
    "feature import",
  );
  if (imported.state !== "succeeded" && imported.state !== "ready") {
    const diagnostics = await workflowDiagnostics(client, "worker.archive");
    throw new Error(`feature import failed: ${JSON.stringify(imported).slice(0, 400)}; workflows=${JSON.stringify(diagnostics).slice(0, 6000)}`);
  }

  const feature = await client.json("GET", `/api/admin/features/${featureKey}/versions/${featureVersion}`);
  const documentManifest = JSON.parse(await readFile(join(required("E2E_FEATURE_TREE_FIXTURE_ROOT"), "document", "manifest.json"), "utf8"));
  documentManifest.key = "e2e-document";
  documentManifest.composition.slots[0].accepts = [featureKey];
  const documentEntry = await readFile(join(required("E2E_FEATURE_TREE_FIXTURE_ROOT"), "document", "entry.mjs"));
  const documentStyle = await readFile(join(required("E2E_FEATURE_TREE_FIXTURE_ROOT"), "document", "style.css"));
  const documentArchive = makeZip([
    ["manifest.json", JSON.stringify(documentManifest)], ["entry.mjs", documentEntry], ["style.css", documentStyle],
  ]);
  const documentFile = await uploadFile(client, documentArchive, { name: "e2e-document.zip" });
  const documentJob = await client.json("POST", "/api/admin/feature-imports",
    { source_file_id: documentFile.id, expected_sha256: documentFile.digest },
    { "Idempotency-Key": key("document-import") });
  const documentImport = await client.poll(`/api/admin/feature-imports/${documentJob.id}`,
    (value) => ["ready", "succeeded", "failed", "cancelled"].includes(value.state), "document import");
  if (!["ready", "succeeded"].includes(documentImport.state)) throw new Error("document import failed");
  const documentFeature = await client.json("GET", "/api/admin/features/e2e-document/versions/1.0.0");
  const place = (id, pin, parent_id, slot) => ({
    id, parent_id, slot, feature: { key: pin.feature_id, version: pin.version, digest: pin.digest },
    mode: "prerender", arguments: {}, bindings: {},
    policy: { insert_slots: [], argument_paths: [], binding_paths: [] },
  });
  const root = place("document", documentFeature, "", "");
  const first = place("primary", feature, root.id, "content");
  first.bindings = { articles: { inputKey: "articles", entityId: modelEntityID, fields: [
    { inputPath: "/title", fieldId: modelTitleFieldID }, { inputPath: "/cover", fieldId: modelMediaFieldID },
  ] } };
  const second = place("secondary", feature, root.id, "content");
  second.arguments = { secondary: "Sibling </script> marker" };
  const page = await client.json("POST", "/api/admin/pages", {
    name: `E2E ${runId}`, template_enabled: false,
    feature_config: { format_version: 4, page: { id: "", name: `E2E ${runId}` },
      tree: { placements: [root, first, second] } },
  }, { "Idempotency-Key": key("page") });
  const snapshot = await client.json("GET", `/api/admin/snapshots/${encodeURIComponent(page.latest_snapshot_id)}`);
  if (snapshot.state !== "ready") throw new Error("created page snapshot is not ready");
  const placementID = snapshot.payload.config.tree.placements[1].id;

  const logo = await uploadFile(client,
    Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64"),
    { name: `theme-logo-${runId}.png`, contentType: "image/png" });
  const font = await uploadFile(client,
    Buffer.from("d09GMgABAAAAAAGsAAoAAAAABNwAAAFjAAEAAAAAAAAAAAAAAAAAAAAAAAAAAAAABmAAgXIKQEoBNgIkAwYLBgAEIAWDZgcmGycEAI7DdGsnyxTlnLD5YsTD11j6/u4GECyDiiVHOD5CxQjUEb6y5xuhS7Yd3+qz6NoFydjRB0aDNneKr+hP3Tz/e5AHn6KvNBubpkDgA/MsDDiQEk+XcISRxJ7qSdbVK0TnIHt5lJxOgtQoEAvU7OEGxrinjKpFHvcJEP9SBeMgIaNbFmO++I2yFniqVjFOFMp326GQQEFCEzoABYQodU01LaXp+rKxaMweKlTx8O1rqR8Wvvh+IBBsTan/us37Xx/5L/xZQW1Ze+JbWQLBrfxYOsF8BgkAQKQTDIGkToAEAIBm7wKEDgRI6nQIkI3oF6AYsCJAjSYHOKjV55QUpUGY9DjHSatnnG36wMWi77hGbzQ3tWZjMq/s39z5cfzcVv9aMu7zxhd0U+DkY1tnIQFn3rZSp/aYvDqwbzeY7DpwLJboDD6rSswQ2rJhwaz56KCo4J5w2PfqUlOkjRA6rQmnAQA=", "base64"),
    { name: `theme-font-${runId}.woff2`, contentType: "font/woff2" });
  const parentDesignPath = `/api/admin/snapshots/${encodeURIComponent(snapshot.id)}/design-system`;
  const parentDesignResponse = await client.request("GET", parentDesignPath);
  const parentDesignSystem = parentDesignResponse.body.designSystem;
  const groupID = randomUUID();
  const sizeTokenID = randomUUID();
  const fontTokenID = randomUUID();
  const breakpointID = randomUUID();
  const fontFamily = "Zubrium QA Display";
  const designSystem = {
    formatVersion: 2,
    groups: [{ id: groupID, name: "Typography" }],
    baseTokens: [
      { id: sizeTokenID, name: "Heading size", groupId: groupID, kind: "length", value: { number: 20, unit: "px" } },
      { id: fontTokenID, name: "Display family", groupId: groupID, kind: "font", value: { font: fontFamily } },
    ],
    featureValues: {
      [`${featureKey}/heading-size`]: { baseTokenId: sizeTokenID },
      [`${featureKey}/heading-font`]: { baseTokenId: fontTokenID },
      [`${featureKey}/accent`]: { color: { hex: "#1253A4", opacity: 100 } },
    },
    breakpoints: [{
      id: breakpointID,
      name: "Tablet",
      minWidthPx: 768,
      baseValues: { [sizeTokenID]: { number: 32, unit: "px" } },
      featureValues: {},
    }],
    fonts: [{ family: fontFamily, mediaId: font.id, weight: "400", style: "normal" }],
    brandLogoMediaId: logo.id,
  };
  const savedThemeResponse = await client.request("POST", parentDesignPath, {
    body: { name: "E2E runtime theme", designSystem },
    headers: {
      "If-Match": parentDesignResponse.headers.get("etag"),
      "Idempotency-Key": key("runtime-theme"),
    },
  });
  if (savedThemeResponse.status !== 202 && savedThemeResponse.status !== 201) {
    throw new Error(`design child create returned ${savedThemeResponse.status}`);
  }
  if (savedThemeResponse.body.parent_id !== snapshot.id ||
      canonicalJSON(savedThemeResponse.body.payload?.designSystem) !== canonicalJSON(designSystem)) {
    throw new Error("design child did not preserve the submitted theme or parent identity");
  }
  const themeSnapshot = await client.poll(
    `/api/admin/snapshots/${encodeURIComponent(savedThemeResponse.body.id)}`,
    (value) => value.state === "ready" || value.state === "failed",
    "runtime design child",
  );
  if (themeSnapshot.state !== "ready") throw new Error(`design child failed: ${JSON.stringify(themeSnapshot).slice(0, 400)}`);
  const savedTheme = await client.request("GET", `/api/admin/snapshots/${encodeURIComponent(themeSnapshot.id)}/design-system`);
  if (canonicalJSON(savedTheme.body.designSystem) !== canonicalJSON(designSystem)) {
    throw new Error("ready design child did not preserve its saved theme");
  }
  const unchangedParent = await client.request("GET", parentDesignPath);
  if (canonicalJSON(unchangedParent.body.designSystem) !== canonicalJSON(parentDesignSystem)) {
    throw new Error("saving the design child mutated its parent snapshot");
  }

  const privateBytes = Buffer.from(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jr4sAAAAASUVORK5CYII=",
    "base64",
  );
  const privateMedia = await uploadFile(client, privateBytes, {
    name: `private-media-${runId}.png`,
    contentType: "image/png",
  });
  const alternateMedia = await uploadFile(client, privateBytes, {
    name: `alternate-media-${runId}.png`,
    contentType: "image/png",
  });
  const mediaJob = await client.json(
    "POST",
    "/api/admin/media/derivatives",
    {
      snapshot_id: snapshot.id,
      placement_id: placementID,
      schema_kind: "dataInputs",
      field_path: "/articles/cover",
      source_file_id: privateMedia.id,
    },
    { "Idempotency-Key": key("private-media-derivative") },
  );
  const preparedMedia = await client.poll(
    `/api/admin/media/jobs/${encodeURIComponent(mediaJob.id)}`,
    (value) => ["ready", "retryable_failed", "rejected", "cancelled"].includes(value.state),
    "Content media derivative",
  );
  if (preparedMedia.state !== "ready" || !preparedMedia.outputs?.original) {
    throw new Error(`Content media derivative failed: ${JSON.stringify(preparedMedia).slice(0, 400)}`);
  }
  const workspace = await client.json("GET", "/api/admin/content/workspace?locale=en-US");
  await client.json(
    "PUT",
    "/api/admin/content/workspace?locale=en-US",
    {
      expected_revision: workspace.revision,
      records: [{
        client_key: "published-article",
        entity_id: modelEntityID,
        sort_order: 0,
        values: { title: `published-${runId}`, cover: privateMedia.id },
      }],
    },
    { "Idempotency-Key": key("content-record") },
  );
  const savedWorkspace = await client.json("GET", "/api/admin/content/workspace?locale=en-US");
  const record = savedWorkspace.records?.find((item) => item.values?.title === `published-${runId}`);
  if (!record?.id) throw new Error("Content draft record was not persisted");
  const pageSelections = await client.json(
    "GET",
    `/api/admin/content/pages/${encodeURIComponent(page.id)}/selections?locale=en-US`,
  );
  await client.json(
    "PUT",
    `/api/admin/content/pages/${encodeURIComponent(page.id)}/selections?locale=en-US`,
    {
      expected_revision: pageSelections.revision,
      expected_selection_revision: pageSelections.selection_revision,
      selections: [{
        placement_id: placementID,
        input_key: "articles",
        mode: "ids",
        record_ids: [record.id],
      }],
    },
    { "Idempotency-Key": key("content-selection") },
  );

  for (const locale of ["en-US", "de-DE"]) await publishWorkspace(client, locale);

  const artifacts = {};
  for (const locale of ["en-US", "de-DE"]) {
    artifacts[locale] = await uploadBootstrapArtifact(client, locale);
  }

  const routes = [];
  for (const suffix of ["a", "b"]) {
    const route = await client.json(
      "POST",
      "/api/admin/router/routes",
      {
        path: `/e2e-${runId}-${suffix}`,
        match: "prefix",
        target: {
          kind: "static-site-artifact",
          default_locale: "en-US",
          locale_targets: [
            { locale: "en-US", artifact_manifest_file_id: artifacts["en-US"] },
            { locale: "de-DE", artifact_manifest_file_id: artifacts["de-DE"] },
          ],
        },
      },
      { "Idempotency-Key": key(`route-${suffix}`) },
    );
    routes.push({
      id: route.id,
      path: route.path,
      initial: { "en-US": artifacts["en-US"], "de-DE": artifacts["de-DE"] },
      bootstrap: { "en-US": artifacts["en-US"], "de-DE": artifacts["de-DE"] },
    });
  }

  const contentRuntimeRoute = await client.json(
    "POST",
    "/api/admin/router/routes",
    {
      path: `/e2e-${runId}-content`,
      match: "exact",
      target: {
        kind: "registered-operation",
        operation_id: "public.content-runtime",
        operation_config: {
          enabled: true,
          page_snapshot_id: themeSnapshot.id,
          locale: "en-US",
        },
      },
    },
    { "Idempotency-Key": key("content-runtime-route") },
  );

  const form = await client.json("PUT", "/api/admin/forms/schemas", {
    key: `e2e-${runId}`,
    fields: { message: { type: "text", required: true, min_length: 1, max_length: 200 } },
    expected_revision: 0,
  });
  const formSessionPath = `/e2e-${runId}-form-session`;
  await client.json("POST", "/api/admin/router/routes", {
    path: formSessionPath,
    match: "exact",
    target: {
      kind: "registered-operation",
      operation_id: "public.form-session",
      operation_config: { enabled: true, form_id: form.id, schema_version: form.version },
    },
  }, { "Idempotency-Key": key("form-session-route") });
  const formSessionResponse = await fetch(publicURL + formSessionPath, { method: "POST" });
  if (formSessionResponse.status !== 201 || !formSessionResponse.headers.get("set-cookie")) {
    throw new Error("failed to create the pre-restart Forms session");
  }
  const formSessionID = (await formSessionResponse.json()).id;
  const formSessionCookie = formSessionResponse.headers.get("set-cookie").split(";", 1)[0];
  const multipart = multipartFixture();
  const upload = await beginUpload(client, "multipart-restart", multipart);
  if (upload.state !== "uploading" || upload.partSize !== 1_048_576) {
    throw new Error("wrong initial multipart upload state or configured part size");
  }
  await putPart(client, upload.id, 1, multipart.subarray(0, upload.partSize));

  await writeState({
    ...state,
    pageID: page.id,
    contentPlacementID: placementID,
    snapshotID: themeSnapshot.id,
    themeParentSnapshotID: snapshot.id,
    themeSnapshotID: themeSnapshot.id,
    themeSystem: designSystem,
    themeParentDesignSystem: parentDesignSystem,
    themeFontID: font.id,
    themeLogoID: logo.id,
    sourceFileID: uploaded.id,
    featureKey,
    featureVersion,
    contentEntityID: modelEntityID,
    contentRuntimePath: contentRuntimeRoute.path,
    privateMediaID: privateMedia.id,
    alternateMediaID: alternateMedia.id,
    publishedRecordID: record.id,
    formSchemaID: form.id,
    formSessionPath,
    formSessionID,
    formSessionCookie,
    multipartUploadId: upload.id,
    locales: ["en-US", "de-DE"],
    routes,
  });
  process.stdout.write(`E2E fixtures complete (run ${runId})\n`);
}

async function checkStudy(study) {
  const response = await fetch(publicURL + study.path, {
    method: "POST",
    headers: { Cookie: study.cookie, "Content-Type": "application/json", "Idempotency-Key": study.key },
    body: JSON.stringify({ values: study.values }),
  });
  if (response.status !== 201 || (await response.json()).id !== study.id) {
    throw new Error(`study submission mismatch HTTP ${response.status}`);
  }
  const submissions = await client.json("GET", `/api/admin/forms/submissions?form_id=${study.schema}&limit=10`);
  if (submissions.items?.length !== 1 || submissions.items[0].id !== study.id) throw new Error("study duplicate or missing");
  const saved = await client.json("GET", `/api/admin/forms/submissions/${study.id}`);
  if (saved.values.document.length !== 3) throw new Error("missing study files");
  return saved.values.document;
}

if (mode === "study-replay") {
  const { study } = await readState();
  if (canonicalJSON(await checkStudy(study)) !== canonicalJSON(study.files)) throw new Error("study files changed");
}

if (mode === "forms-pending-prepare" || mode === "study") {
  const state = await readState();
  const study = mode === "study";
  const maxBytes = study ? 4194304 : 1024;
  const types = [study ? "video/mp4" : "image/png"];
  const schema = await client.json("PUT", "/api/admin/forms/schemas", {
    key: `forms-${runId}-restart`,
    fields: {
      message: { type: "text", required: true, min_length: 1, max_length: 100 },
      document: { type: "file", required: true, max_files: study ? 3 : 1, max_file_bytes: maxBytes, allowed_content_types: types },
    },
    expected_revision: 0,
  }, { "Idempotency-Key": key("forms-recovery-schema") });
  const binding = { enabled: true, form_id: schema.id, schema_version: schema.version };
  const prefix = `/e2e-${runId}-forms-recovery`;
  const fileSet = await client.json("POST", "/api/files/sets", {
    namespace: "e2e", name: `forms-recovery-${runId}`, managementGroup: "features",
  }, { "Idempotency-Key": key("forms-recovery-file-set") });
  const recoveryFileSetID = fileSet.id;
  const fileSetPath = `/api/files/sets/${encodeURIComponent(recoveryFileSetID)}/files`;
  const before = await client.json("GET", fileSetPath);
  const previousFileIDs = new Set((before.items ?? []).map((item) => item.id));
  for (const [name, operationID, config] of [
    ["form-session", "public.form-session", binding],
    ["form-submit", "public.form-submit", binding],
    ["form-upload", "public.form-upload", {
      enabled: true, access_group: "features", file_set_id: recoveryFileSetID,
      max_bytes: maxBytes, allowed_content_types: types, form: binding,
    }],
  ]) {
    await client.json("POST", "/api/admin/router/routes", {
      path: `${prefix}/${name}`, match: "exact",
      target: { kind: "registered-operation", operation_id: operationID, operation_config: config },
    }, { "Idempotency-Key": key(`forms-recovery-route-${name}`) });
  }

  const sessionPath = `${prefix}/form-session`;
  const created = await fetch(publicURL + sessionPath, { method: "POST" });
  if (created.status !== 201) throw new Error(`Forms recovery session returned HTTP ${created.status}`);
  const cookie = (created.headers.get("set-cookie") ?? "").split(";", 1)[0];
  if (!cookie.startsWith("zubrium_form_")) throw new Error("Forms recovery session did not issue its capability cookie");
  const session = await created.json();
  if (study) {
    const digests = [];
    const ids = await Promise.all([0, 1, 2].map(async (index) => {
      // Synthetic ISO BMFF header and payload. No participant media.
      const bytes = Buffer.alloc(maxBytes, index);
      Buffer.from("000000186674797069736f6d0000000069736f6d6d703432", "hex").copy(bytes);
      digests[index] = sha256(bytes);
      const response = await fetch(`${publicURL}${prefix}/form-upload?field=document`, {
        method: "POST", body: bytes,
        headers: { Cookie: cookie, "Content-Type": types[0], "Idempotency-Key": key(`study-upload-${index}`) },
      });
      if (response.status !== 201) throw new Error(`study upload HTTP ${response.status}`);
      return (await response.json()).attachment_id;
    }));
    const submitKey = key("study-submit");
    const trial = { path: prefix + "/form-submit", cookie, key: submitKey, schema: schema.id,
      id: deterministicSubmissionID(session.id, submitKey), digests, values: { message: "study", document: ids } };
    trial.files = await checkStudy(trial);
    await writeState({ ...state, study: trial });
  } else {
    const bytes = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64");
    const attachmentResponse = await fetch(`${publicURL}${prefix}/form-upload?field=document`, {
      method: "POST",
      headers: { Cookie: cookie, "Content-Type": "image/png", "Idempotency-Key": key("forms-recovery-upload") },
      body: bytes,
    });
    if (attachmentResponse.status !== 201) {
      throw new Error(`Forms recovery attachment returned HTTP ${attachmentResponse.status}: ${(await attachmentResponse.text()).slice(0, 200)}`);
    }
    const attachment = await attachmentResponse.json();
    const after = await client.json("GET", fileSetPath);
    const addedFiles = (after.items ?? []).filter((item) => !previousFileIDs.has(item.id));
    if (addedFiles.length !== 1) throw new Error(`expected one new Forms attachment in FileSet, got ${addedFiles.length}`);
    const values = { message: `recover-${runId}`, document: [attachment.attachment_id] };
    const submissionKey = key("forms-recovery-submit");
    const formsRecovery = {
      schemaID: schema.id,
      schemaVersion: schema.version,
      schemaKey: `forms-${runId}-restart`,
      fileSetID: recoveryFileSetID,
      sessionID: session.id,
      sessionPath,
      submitPath: `${prefix}/form-submit`,
      cookie,
      submitKey: submissionKey,
      expectedSubmissionID: deterministicSubmissionID(session.id, submissionKey),
      attachmentID: attachment.attachment_id,
      fileID: addedFiles[0].id,
      values,
    };
    await writeState({ ...state, formsRecovery });
    process.stdout.write("Forms recovery fixture has one Router-uploaded attachment\n");
  }
} else if (mode === "forms-submit-interrupted") {
  const { formsRecovery } = await readState();
  if (!formsRecovery) throw new Error("Forms recovery fixture is missing from private E2E state");
  const response = await fetch(publicURL + formsRecovery.submitPath, {
    method: "POST",
    headers: {
      Cookie: formsRecovery.cookie,
      "Content-Type": "application/json",
      "Idempotency-Key": formsRecovery.submitKey,
    },
    body: JSON.stringify({ values: formsRecovery.values }),
  });
  const body = await response.text();
  if (response.status !== 503) {
    throw new Error(`injected Forms submission failure returned HTTP ${response.status}: ${body.slice(0, 240)}`);
  }
  process.stdout.write("Forms submission failed after the durable reservation (HTTP 503)\n");
} else if (mode === "forms-resume") {
  const state = await readState();
  const recovery = state.formsRecovery;
  if (!recovery) throw new Error("Forms pending submission fixture is missing from private E2E state");
  const resumedSession = await fetch(publicURL + recovery.sessionPath, { headers: { Cookie: recovery.cookie } });
  if (resumedSession.status !== 200 || (await resumedSession.json()).id !== recovery.sessionID) {
    throw new Error(`Forms visitor session did not survive process restart: HTTP ${resumedSession.status}`);
  }
  const response = await fetch(publicURL + recovery.submitPath, {
    method: "POST",
    headers: {
      Cookie: recovery.cookie,
      "Content-Type": "application/json",
      "Idempotency-Key": recovery.submitKey,
    },
    body: JSON.stringify({ values: recovery.values }),
  });
  if (response.status !== 201) {
    throw new Error(`Forms pending submission recovery returned HTTP ${response.status}: ${(await response.text()).slice(0, 240)}`);
  }
  const receipt = await response.json();
  if (receipt.id !== recovery.expectedSubmissionID) {
    throw new Error(`Forms recovery changed its deterministic submission ID: ${receipt.id}`);
  }
  const submission = await client.json("GET", `/api/admin/forms/submissions/${encodeURIComponent(receipt.id)}`);
  const expectedStoredValues = { message: recovery.values.message, document: [recovery.fileID] };
  if (submission.id !== receipt.id || submission.form_id !== recovery.schemaID ||
      submission.schema_version !== recovery.schemaVersion ||
      canonicalJSON(submission.values) !== canonicalJSON(expectedStoredValues)) {
    throw new Error(`recovered immutable submission differs from its reservation: ${JSON.stringify({
      submission, expected: { id: recovery.expectedSubmissionID, form_id: recovery.schemaID,
        schema_version: recovery.schemaVersion, values: expectedStoredValues },
    }).slice(0, 600)}`);
  }
  const submissions = await client.json("GET", `/api/admin/forms/submissions?form_id=${encodeURIComponent(recovery.schemaID)}&limit=10`);
  if ((submissions.items ?? []).length !== 1 || submissions.items[0].id !== receipt.id) {
    throw new Error("Forms recovery created a missing or duplicate submission");
  }
  const stateAfterSubmit = await fetch(publicURL + recovery.sessionPath, { headers: { Cookie: recovery.cookie } });
  const statePayload = await stateAfterSubmit.json();
  if (stateAfterSubmit.status !== 200 || statePayload.completed !== true) {
    throw new Error("Forms session did not reach submitted state after recovery");
  }
  const members = await client.json("GET", `/api/files/sets/${encodeURIComponent(recovery.fileSetID)}/files`);
  if (!(members.items ?? []).some((item) => item.id === recovery.fileID)) {
    throw new Error("Forms recovery lost the attachment FileSet membership");
  }
  process.stdout.write("PASS FORMS-LIVE-010\n");
} else if (mode === "forms-accepted-assert") {
  const { formsRecovery: recovery } = await readState();
  if (!recovery) throw new Error("Forms recovery fixture is missing");
  const submission = await client.json("GET", `/api/admin/forms/submissions/${encodeURIComponent(recovery.expectedSubmissionID)}`);
  const expected = { message: recovery.values.message, document: [recovery.fileID] };
  if (submission.id !== recovery.expectedSubmissionID || submission.form_id !== recovery.schemaID ||
      submission.schema_version !== recovery.schemaVersion || canonicalJSON(submission.values) !== canonicalJSON(expected)) {
    throw new Error("Accepted Forms submission changed after restart");
  }
  const submissions = await client.json("GET", `/api/admin/forms/submissions?form_id=${encodeURIComponent(recovery.schemaID)}&limit=10`);
  const members = await client.json("GET", `/api/files/sets/${encodeURIComponent(recovery.fileSetID)}/files`);
  if ((submissions.items ?? []).length !== 1 || submissions.items[0].id !== submission.id ||
      !(members.items ?? []).some((item) => item.id === recovery.fileID)) {
    throw new Error("Accepted Forms submission or attachment changed after restart");
  }
  process.stdout.write("PASS FORMS-ACCEPTED-RESTART\n");
} else if (mode === "loader-resume") {
  const state = await readState();
  const resumedForm = await fetch(publicURL + state.formSessionPath, {
    headers: { Cookie: state.formSessionCookie },
  });
  if (resumedForm.status !== 200 || (await resumedForm.json()).id !== state.formSessionID) {
    throw new Error(`Forms session did not survive process restart: HTTP ${resumedForm.status}`);
  }
  process.stdout.write("Forms visitor session resumed across process restart\n");
  const path = `/api/files/uploads/${state.multipartUploadId}`;
  const bytes = multipartFixture();
  const started = await client.json("GET", path);
  if (started.state !== "uploading" || started.parts.length !== 1 ||
      started.parts[0].number !== 1 || started.parts[0].sha256 !== sha256(bytes.subarray(0, started.partSize)) ||
      started.fileId) {
    throw new Error("restart lost a staged part or exposed an uncommitted file");
  }
  await putPart(client, started.id, 2, bytes.subarray(started.partSize));
  const committed = await client.request("POST", `${path}/commit`);
  const replayed = await client.request("POST", `${path}/commit`);
  const file = committed.body;
  if (committed.status !== 201 || replayed.body.id !== file.id || file.sha256 !== sha256(bytes) || file.size !== bytes.length) {
    throw new Error("multipart commit or replay did not preserve file identity and checksum");
  }
  const publicPath = `/e2e-${runId}-verified-file`;
  if ((await fetch(publicURL + publicPath)).status !== 404) {
    throw new Error("private file was publicly available before Router registration");
  }
  await client.json("POST", "/api/admin/router/routes", {
    path: publicPath, match: "exact",
    target: { kind: "core-file", file_id: file.id, disposition: "attachment" },
  }, { "Idempotency-Key": key("verified-file-route") });
  const published = await fetch(publicURL + publicPath);
  if (published.status !== 200 || !published.headers.get("content-disposition")?.startsWith("attachment") ||
      sha256(Buffer.from(await published.arrayBuffer())) !== file.sha256 ||
      (await fetch(publicURL + publicPath + "/other")).status !== 404) {
    throw new Error("exact Router registration changed verified bytes or exposed a nearby path");
  }
  const restricted = await client.json("POST", "/api/admin/principals", {
    name: `Loader QA ${runId}`, can_manage_administrators: false, group_access: { features: 2, content: 1 },
  });
  const writer = await new AdminClient(restricted.credential).login();
  const staged = await beginUpload(writer, "multipart-revoked", bytes);
  await putPart(writer, staged.id, 1, bytes.subarray(0, staged.partSize));
  await putPart(writer, staged.id, 2, bytes.subarray(staged.partSize));
  await client.request("PUT", `/api/admin/principals/${restricted.id}/groups/features`, { body: { level: 1 } });
  const denied = await fetch(adminURL + `/api/files/uploads/${staged.id}/commit`, {
    method: "POST",
    headers: { Origin: adminURL, "X-CSRF-Token": writer.csrf,
      Cookie: [...writer.cookies].map(([name, value]) => `${name}=${value}`).join("; ") },
  });
  const deniedUpload = await writer.json("GET", `/api/files/uploads/${staged.id}`);
  if (denied.status !== 404 || deniedUpload.state !== "uploading" || deniedUpload.fileId) {
    throw new Error(`revoked writer can still commit an upload: HTTP ${denied.status}`);
  }
  const fileSet = await client.request("POST", "/api/files/sets", {
    body: { namespace: "e2e", name: `loader-restart-${runId}`, managementGroup: "content" },
  });
  await client.request("PUT", `/api/files/sets/${fileSet.body.id}/files/${file.id}`, {
    headers: { "If-Match": fileSet.headers.get("etag") },
  });
  await client.request("PUT", `/api/admin/principals/${restricted.id}/groups/features`, { body: { level: 0 } });
  await writer.json("GET", `/api/files/sets/${fileSet.body.id}`);
  const inaccessible = await fetch(adminURL + `/api/files/objects/${file.id}/content`, {
    headers: { Cookie: [...writer.cookies].map(([name, value]) => `${name}=${value}`).join("; ") },
  });
  if (inaccessible.status !== 404) {
    throw new Error(`FileSet membership allowed access to file bytes: HTTP ${inaccessible.status}`);
  }
  process.stdout.write("PASS LOADER-005\n");
}

if (mode === "provider-prepare") {
  await client.json("PUT", "/api/admin/content/locales", {
    expected_revision: 0,
    locales: ["en-US"],
    default_locale: "en-US",
  }, { "Idempotency-Key": key("provider-locales") });
  // Content workspace reads require an explicit system-wide Website model,
  // even when these button-only fixtures do not bind any Content inputs.
  const contentModel = await client.json("PUT", "/api/admin/model", {
    expected_revision: 0,
    data_model: { formatVersion: 1, entities: [] },
  }, { "Idempotency-Key": key("provider-content-model") });
  if (contentModel.model_revision !== 1 || contentModel.data_model?.formatVersion !== 1 ||
      !Array.isArray(contentModel.data_model.entities) || contentModel.data_model.entities.length !== 0) {
    throw new Error(`provider QA did not initialize its empty system-wide Content model: ${JSON.stringify(contentModel)}`);
  }
  const workspace = await client.json("GET", "/api/admin/content/workspace?locale=en-US");
  if (workspace.locale !== "en-US" || workspace.revision !== 0 || !Array.isArray(workspace.records) || workspace.records.length !== 0) {
    throw new Error(`provider QA did not initialize the empty system-wide Content workspace: ${JSON.stringify(workspace)}`);
  }
  const fileSet = await client.json("POST", "/api/files/sets", {
    namespace: "e2e",
    name: `feature-provider-${runId}`,
    managementGroup: "features",
  }, { "Idempotency-Key": key("provider-file-set") });
  if (!fileSet.id) throw new Error("provider feature FileSet creation returned no ID");
  await writeState({ runId, fileSetID: fileSet.id, providerPages: [] });
  process.stdout.write(`Provider QA prepared isolated locale and FileSet for ${runId}\n`);
}

if (mode === "provider-fixtures") {
  const state = await readState();
  if (state.runId !== runId || !state.fileSetID) throw new Error("provider QA preparation state is missing or belongs to another run");
  const fixtureRoot = required("E2E_FEATURE_FIXTURE_ROOT");
  const featureFixtures = [
    ["qa-ui-kit", "ui-kit"],
    ["qa-primary-button", "primary-button"],
    ["qa-secondary-button", "secondary-button"],
  ];
  const featureImports = [];
  for (const [featureKey, fixtureDirectory] of featureFixtures) {
    const directory = join(fixtureRoot, fixtureDirectory);
    const manifestBytes = await readFile(join(directory, "manifest.json"));
    const manifest = JSON.parse(manifestBytes.toString("utf8"));
    const entryBytes = await readFile(join(directory, manifest.runtime.entry));
    const archiveFiles = [
      ["manifest.json", manifestBytes],
      [manifest.runtime.entry, entryBytes],
    ];
    for (const stylePath of [...manifest.runtime.styles, ...manifest.runtime.sharedStyles]) {
      archiveFiles.push([stylePath, await readFile(join(directory, stylePath))]);
    }
    const archive = makeZip(archiveFiles);
    const uploaded = await uploadFile(client, archive, {
      name: `provider-${featureKey}-${runId}.zip`,
    });
    const job = await client.json("POST", "/api/admin/feature-imports", {
      source_file_id: uploaded.id,
      expected_sha256: uploaded.digest,
    }, { "Idempotency-Key": key(`provider-import-${featureKey}`) });
    const imported = await client.poll(
      `/api/admin/feature-imports/${encodeURIComponent(job.id)}`,
      (value) => ["ready", "succeeded", "failed", "cancelled"].includes(value.state),
      `provider import ${featureKey}`,
      240_000,
    );
    if (imported.state !== "succeeded" && imported.state !== "ready") {
      throw new Error(`provider import ${featureKey} failed: ${JSON.stringify(imported).slice(0, 500)}`);
    }
    featureImports.push({ featureKey, sourceFileID: uploaded.id, importJobID: job.id, state: imported.state });
  }

  const documentManifest = JSON.parse(await readFile(join(required("E2E_FEATURE_TREE_FIXTURE_ROOT"), "document", "manifest.json"), "utf8"));
  documentManifest.key = "qa-provider-document";
  documentManifest.composition.slots[0].accepts = ["qa-primary-button", "qa-secondary-button"];
  const documentZip = makeZip([
    ["manifest.json", JSON.stringify(documentManifest)],
    ["entry.mjs", await readFile(join(required("E2E_FEATURE_TREE_FIXTURE_ROOT"), "document", "entry.mjs"))],
    ["style.css", await readFile(join(required("E2E_FEATURE_TREE_FIXTURE_ROOT"), "document", "style.css"))],
  ]);
  const documentFile = await uploadFile(client, documentZip, { name: "qa-provider-document.zip" });
  const documentJob = await client.json("POST", "/api/admin/feature-imports",
    { source_file_id: documentFile.id, expected_sha256: documentFile.digest },
    { "Idempotency-Key": key("provider-document-import") });
  const documentImport = await client.poll(`/api/admin/feature-imports/${documentJob.id}`,
    (value) => ["ready", "succeeded", "failed", "cancelled"].includes(value.state), "provider document import");
  if (!["ready", "succeeded"].includes(documentImport.state)) throw new Error("provider document import failed");
  const pins = {};
  for (const featureKey of ["qa-provider-document", "qa-primary-button", "qa-secondary-button"]) {
    const feature = await client.json("GET", `/api/admin/features/${featureKey}/versions/1.0.0`);
    pins[featureKey] = { key: feature.feature_id, version: feature.version, digest: feature.digest };
  }
  const providerPages = [];
  for (const suffix of ["a", "b"]) {
    const pageName = `Provider QA ${runId} ${suffix.toUpperCase()}`;
    const place = (id, featureKey, parent_id, slot, args) => ({
      id, parent_id, slot, feature: pins[featureKey], mode: "prerender", arguments: args, bindings: {},
      policy: { insert_slots: [], argument_paths: [], binding_paths: [] },
    });
    const placements = [
      place("document", "qa-provider-document", "", "", {}),
      place("primary", "qa-primary-button", "document", "content", { label: `Primary ${suffix.toUpperCase()} ${runId}` }),
      place("secondary", "qa-secondary-button", "document", "content", { label: `Secondary ${suffix.toUpperCase()} ${runId}` }),
    ];
    const page = await client.json("POST", "/api/admin/pages", {
      name: pageName, template_enabled: false, feature_config: { format_version: 4, page: { id: "", name: pageName }, tree: { placements } },
    }, { "Idempotency-Key": key(`provider-page-${suffix}`) });
    const snapshot = await client.json("GET", `/api/admin/snapshots/${page.latest_snapshot_id}`);
    const config = snapshot.payload.config;
    const lock = config.dependency_lock;
    if (snapshot.state !== "ready" || lock?.length !== 1 || lock[0].key !== "qa-ui-kit" ||
        lock[0].version !== "1.0.0" || lock[0].api_version !== "v1") {
      throw new Error(`provider snapshot did not pin the shared library: ${JSON.stringify(lock)}`);
    }

    const placeholderManifestID = await uploadBootstrapArtifact(client, "en-US");
    const path = `/qa-feature-provider-${runId}-${suffix}`;
    const route = await client.json("POST", "/api/admin/router/routes", {
      path,
      match: "prefix",
      target: {
        kind: "static-site-artifact",
        default_locale: "en-US",
        locale_targets: [{ locale: "en-US", artifact_manifest_file_id: placeholderManifestID }],
      },
    }, { "Idempotency-Key": key(`provider-route-${suffix}`) });
    if (route.match !== "prefix") {
      throw new Error(`provider artifact route ${path} must use prefix matching so route-scoped assets can be delivered`);
    }
    providerPages.push({
      pageID: page.id,
      snapshotID: snapshot.id,
      routeID: route.id,
      path,
      placeholderManifestID,
      placements: config.tree.placements.slice(1).map((placement) => ({
        id: placement.id, featureKey: placement.feature.key, label: placement.arguments.label,
      })),
    });
  }
  await writeState({ ...state, featureImports, providerPages });
  process.stdout.write(`Provider fixtures imported; two snapshots lock qa-ui-kit 1.0.0 and each contain two consumer placements\n`);
}

if (mode === "provider-publish") {
  const state = await readState();
  if (state.runId !== runId || state.providerPages?.length !== 2) throw new Error("provider publication targets are incomplete");
  const contentModel = await client.json("GET", "/api/admin/model");
  if (contentModel.model_revision !== 1 || contentModel.data_model?.formatVersion !== 1 ||
      !Array.isArray(contentModel.data_model.entities) || contentModel.data_model.entities.length !== 0) {
    throw new Error(`provider publication cannot read its system-wide Content model after restart: ${JSON.stringify(contentModel)}`);
  }
  const localeConfig = await client.json("GET", "/api/admin/content/locales");
  if (!localeConfig.locales?.includes("en-US")) {
    throw new Error(`provider publication cannot read its configured Content locale after restart: ${JSON.stringify(localeConfig)}`);
  }
  const workflowPage = await client.json("GET", "/api/coordinator/workflows?limit=100");
  const priorPublicationWorkflowIDs = (workflowPage.items ?? [])
    .filter((workflow) => workflow.owner_engine_id === "engine.publication")
    .map((workflow) => workflow.id);
  const workspace = await client.json("GET", "/api/admin/content/workspace?locale=en-US");
  await client.json("POST", "/api/admin/content/workspace/publish?locale=en-US", {
    expected_revision: workspace.revision,
  }, { "Idempotency-Key": key("provider-publication") });
  await writeState({ ...state, priorPublicationWorkflowIDs });
  process.stdout.write("Provider pages submitted to configured durable publication fan-out\n");
}

if (mode === "provider-baseline") {
  const state = await readState();
  if (state.runId !== runId || state.providerPages?.length !== 2) throw new Error("provider publication state is incomplete");
  const priorWorkflowIDs = new Set(state.priorPublicationWorkflowIDs ?? []);
  const workflowPage = await client.poll(
    "/api/coordinator/workflows?limit=100",
    (page) => {
      const workflows = (page?.items ?? []).filter((workflow) =>
        workflow.owner_engine_id === "engine.publication" && !priorWorkflowIDs.has(workflow.id));
      return workflows.length >= 1 && workflows.every((workflow) => ["succeeded", "failed", "cancelled"].includes(workflow.state));
    },
    "new provider publication workflow",
    600_000,
  );
  const workflows = (workflowPage.items ?? []).filter((workflow) =>
    workflow.owner_engine_id === "engine.publication" && !priorWorkflowIDs.has(workflow.id));
  if (workflows.length !== 1 || workflows.some((workflow) => workflow.state !== "succeeded")) {
    const diagnostics = await workflowDiagnostics(client);
    throw new Error(`expected exactly one new successful locale publication workflow, got: ${JSON.stringify(workflows).slice(0, 1200)}; diagnostics=${JSON.stringify(diagnostics).slice(0, 5000)}`);
  }
  for (const page of state.providerPages) {
    const route = await client.json("GET", `/api/admin/router/routes/${encodeURIComponent(page.routeID)}`);
    const manifestID = localeManifestFileID(route, "en-US");
    if (!manifestID || manifestID === page.placeholderManifestID) {
      const diagnostics = await workflowDiagnostics(client);
      const builds = await Promise.all(state.providerPages.map((candidate) => providerBuildDiagnostic(client, candidate)));
      throw new Error(`provider publication did not activate a new artifact on ${page.path}; route=${JSON.stringify(route).slice(0, 2000)}; workflows=${JSON.stringify(workflows)}; diagnostics=${JSON.stringify(diagnostics).slice(0, 5000)}; route_builds=${JSON.stringify(builds)}`);
    }
    const response = await fetch(publicURL + page.path);
    const html = await response.text();
    if (response.status !== 200 || !html.includes(`Primary ${page.path.endsWith("-a") ? "A" : "B"} ${runId}`) ||
        !html.includes(`Secondary ${page.path.endsWith("-a") ? "A" : "B"} ${runId}`)) {
      throw new Error(`provider artifact route smoke failed at ${page.path}: HTTP ${response.status}`);
    }
    page.publishedManifestID = manifestID;
  }
  await writeState(state);
  process.stdout.write("PASS E2E-FEATURE-PROVIDER-001\n");
}
