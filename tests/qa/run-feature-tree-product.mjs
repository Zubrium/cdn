// End-to-end Website import, inheritance, build and Router delivery on the disposable stack.
import { createHash } from 'node:crypto';
import { readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const required = name => {
  const value = process.env[name];
  if (!value) throw new Error('Missing ' + name);
  return value;
};
if (required('E2E_DISPOSABLE') !== '1') throw new Error('Disposable environment required');
const admin = required('E2E_ADMIN_URL');
const publicURL = required('E2E_PUBLIC_URL');
if (admin !== 'http://127.0.0.1:18080' || publicURL !== 'http://127.0.0.1:18081') {
  throw new Error('Unexpected disposable endpoints');
}
const runID = required('E2E_RUN_ID');
const identity = required('E2E_EXPECTED_BUILD_IDENTITY');
const health = await fetch(admin + '/healthz');
assert.equal(health.status, 204);
assert.equal(health.headers.get('x-zubrium-build-identity'), identity);
const credential = required('E2E_BOOTSTRAP_CREDENTIAL');
const zipDir = required('TREE_QA_ZIPS');
const sha = bytes => createHash('sha256').update(bytes).digest('hex');
const key = value => ('tree-' + runID + '-' + value).slice(0, 128);
const canonical = value => Array.isArray(value) ? '[' + value.map(canonical).join(',') + ']'
  : value && typeof value === 'object'
    ? '{' + Object.keys(value).sort().map(k => JSON.stringify(k) + ':' + canonical(value[k])).join(',') + '}'
    : JSON.stringify(value);

async function request(method, path, body, headers = {}) {
  const response = await fetch(admin + path, { method, headers: {
    Authorization: 'Bearer ' + credential, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }), ...headers,
  }, body: body === undefined ? undefined : JSON.stringify(body) });
  if (!response.ok) throw new Error(method + ' ' + path + ' status=' + response.status + ' ' + (await response.text()).slice(0, 400));
  return response.status === 204 ? undefined : response.json();
}
const mutate = (method, path, body, id) => request(method, path, body, { 'Idempotency-Key': key(id) });
async function poll(path, label) {
  const deadline = Date.now() + 240_000;
  while (Date.now() < deadline) {
    const value = await request('GET', path);
    if (['ready', 'succeeded'].includes(value.state)) return value;
    if (['failed', 'cancelled'].includes(value.state)) throw new Error(label + ': ' + JSON.stringify(value).slice(0, 600));
    await new Promise(resolve => setTimeout(resolve, 1000));
  }
  throw new Error(label + ' timed out');
}
async function upload(bytes, name, contentType) {
  const digest = sha(bytes);
  const session = await mutate('POST', '/api/files/uploads',
    { name, contentType, size: bytes.length, sha256: digest, groups: ['features'] }, 'upload-' + name);
  if (session.state === 'committed') return { id: session.fileId, digest };
  for (let offset = 0, number = 1; offset < bytes.length; offset += session.partSize, number++) {
    const part = bytes.subarray(offset, offset + session.partSize);
    const response = await fetch(admin + '/api/files/uploads/' + session.id + '/parts/' + number, {
      method: 'PUT', headers: { Authorization: 'Bearer ' + credential, 'Content-Type': 'application/octet-stream',
        'X-Content-SHA256': sha(part) }, body: part,
    });
    if (!response.ok) throw new Error('Upload part failed: ' + response.status);
  }
  const file = await request('POST', '/api/files/uploads/' + session.id + '/commit', {});
  return { id: file.id, digest };
}
async function readFileID(id) {
  const response = await fetch(admin + '/api/files/objects/' + id + '/content', {
    headers: { Authorization: 'Bearer ' + credential },
  });
  if (!response.ok) throw new Error('Core file read failed: ' + response.status);
  return Buffer.from(await response.arrayBuffer());
}

await mutate('PUT', '/api/admin/content/locales',
  { expected_revision: 0, locales: ['en-US'], default_locale: 'en-US' }, 'locales');
await request('PUT', '/api/admin/model', { expected_revision: 0, data_model: { formatVersion: 1, entities: [] } });
const workspace = await request('GET', '/api/admin/content/workspace?locale=en-US');
await mutate('POST', '/api/admin/content/workspace/publish?locale=en-US', { expected_revision: workspace.revision }, 'publish');

const pins = {};
for (const name of ['button', 'document', 'layout', 'article', 'client-panel', 'incompatible-article', 'failing-article']) {
  const bytes = await readFile(join(zipDir, name + '.zip'));
  const file = await upload(bytes, name + '.zip', 'application/zip');
  const job = await mutate('POST', '/api/admin/feature-imports',
    { source_file_id: file.id, expected_sha256: file.digest }, 'import-' + name);
  const imported = await poll('/api/admin/feature-imports/' + job.id, 'import ' + name);
  const feature = await request('GET', '/api/admin/features/' + imported.feature_id + '/versions/' + imported.version);
  assert.equal(feature.state, 'ready');
  pins[name] = { key: feature.feature_id, version: feature.version, digest: feature.digest };
}
const placement = (id, name, parent, slot, mode, args = {}, insertSlots = []) => ({
  id, parent_id: parent, slot, feature: pins[name], mode, arguments: args, bindings: {},
  policy: { insert_slots: insertSlots, argument_paths: [], binding_paths: [] },
});
const baseConfig = { format_version: 4, page: { id: '', name: 'Tree base' }, tree: { placements: [
  placement('root', 'document', '', '', 'prerender'),
  placement('layout', 'layout', 'root', 'content', 'prerender', {}, ['items']),
  placement('article', 'article', 'layout', 'items', 'prerender', { title: 'Fixture article', body: 'Example' }),
] } };
const base = await mutate('POST', '/api/admin/pages',
  { name: 'Tree base', template_enabled: true, feature_config: baseConfig }, 'base');
const baseRoot = await request('GET', '/api/admin/snapshots/' + base.latest_snapshot_id);
const theme = { formatVersion: 2, groups: [{ id: '11111111-1111-4111-8111-111111111111', name: 'Layout' }],
  baseTokens: [{ id: '22222222-2222-4222-8222-222222222222', groupId: '11111111-1111-4111-8111-111111111111',
    name: 'Spacing', kind: 'number', value: { number: 12 } }], featureValues: {}, breakpoints: [], fonts: [] };
const baseMetadata = { formatVersion: 1, siteName: 'Tree base', pages: { [base.id]: {
  siteName: 'Base SEO', customFields: { schema: [{ key: 'enabled', label: 'Enabled', type: 'boolean' },
    { key: 'count', label: 'Count', type: 'number' }], values: { enabled: false, count: 0 } },
} } };
const baseSave = await mutate('POST', '/api/admin/snapshots', { page_id: base.id, parent_id: baseRoot.id,
  name: base.name, expected_revision: baseRoot.revision,
  payload: { ...baseRoot.payload, metadata: baseMetadata, designSystem: theme } }, 'base-settings');
const baseSnapshot = await poll('/api/admin/snapshots/' + baseSave.id, 'base settings');
const baseTree = baseSnapshot.payload.config;

const bootstrapHTML = Buffer.from('<!doctype html><html lang="en"><title>Pending</title><body>Pending</body></html>');
const bootstrapFile = await upload(bootstrapHTML, 'bootstrap.html', 'text/html');
const bootstrapPayload = { format: 'static-page-artifact/v1', assets: {},
  document: { file_id: bootstrapFile.id, content_type: 'text/html', sha256: bootstrapFile.digest, size: bootstrapHTML.length } };
const bootstrapManifest = { ...bootstrapPayload, digest: 'sha256:' + sha(canonical(bootstrapPayload)) };
const bootstrap = await upload(Buffer.from(JSON.stringify(bootstrapManifest)), 'bootstrap.json', 'application/json');
const pages = [];
for (const [name, feature, mode, path, args] of [
  ['First', 'button', 'prerender', '/page/one', { label: 'Continue', href: '/page/two' }],
  ['Second', 'client-panel', 'client', '/page/two', {}],
]) {
  const inherited = structuredClone(baseTree.tree.placements);
  const insert = placement('local-' + feature, feature, inherited[1].id, 'items', mode, args);
  const config = { format_version: 4, page: { id: '', name }, tree: { placements: [...inherited, insert] },
    inheritance: { parent: { page_id: base.id, snapshot_id: baseSnapshot.id, revision: baseSnapshot.revision },
      edits: { inserts: [{ placement: insert }], overrides: [] } } };
  if (baseTree.dependency_lock) config.dependency_lock = baseTree.dependency_lock;
  const page = await mutate('POST', '/api/admin/pages',
    { name, template_enabled: false, feature_config: config }, 'page-' + feature);
  const snapshot = await request('GET', '/api/admin/snapshots/' + page.latest_snapshot_id);
  assert.equal(snapshot.payload.config.inheritance.parent.page_id, base.id);
  assert.equal(snapshot.payload.config.dependency_lock[0].digest, pins.button.digest);
  assert.deepEqual(snapshot.payload.designSystem, theme);
  assert.deepEqual(snapshot.payload.metadata.pages[page.id].customFields, baseMetadata.pages[base.id].customFields);
  assert.equal(snapshot.payload.metadata.pages[page.id].siteName, undefined);
  const route = await mutate('POST', '/api/admin/router/routes', { path, match: 'prefix',
    target: { kind: 'static-site-artifact', default_locale: 'en-US',
      locale_targets: [{ locale: 'en-US', artifact_manifest_file_id: bootstrap.id }] } }, 'route-' + feature);
  const build = await mutate('POST', '/api/admin/builds', { snapshot_id: snapshot.id,
    expected_snapshot_revision: snapshot.revision, route_id: route.id, locale: 'en-US' }, 'build-' + feature);
  const ready = await poll('/api/admin/builds/' + build.id, 'build ' + name);
  const source = JSON.parse((await readFileID(ready.artifact_manifest_file_id)).toString());
  assert.equal(source.format, 'prerender-artifact/v1');
  assert.equal(source.input_digest, ready.input_digest);
  const packaged = { format: 'static-page-artifact/v1', assets: {} };
  for (const artifact of source.artifacts) {
    const entry = { file_id: artifact.file_id, content_type: artifact.media_type, sha256: artifact.sha256, size: artifact.size };
    if (artifact.path === 'index.html') packaged.document = entry;
    else packaged.assets[artifact.path] = entry;
  }
  assert.ok(packaged.document);
  packaged.digest = 'sha256:' + sha(canonical(packaged));
  const manifest = await upload(Buffer.from(JSON.stringify(packaged)), 'manifest-' + feature + '.json', 'application/json');
  const updated = await request('PUT', '/api/admin/router/routes/' + route.id + '/target',
    { target: { kind: 'static-site-artifact', default_locale: 'en-US',
      locale_targets: [{ locale: 'en-US', artifact_manifest_file_id: manifest.id }] } }, { 'If-Match': '"' + route.revision + '"' });
  assert.ok(updated.revision > route.revision);
  pages.push({ path, client: mode === 'client', id: page.id, snapshotID: snapshot.id, name,
    routeID: route.id, manifestID: manifest.id });
  console.log(JSON.stringify({ scenario: 'import-inherit-build-router', path, page: page.id, snapshot: snapshot.id,
    dependency: pins.button.digest, input: ready.input_digest, result: 'PASS' }));
}
function independentFixture(name, feature) {
  const config = structuredClone(baseTree);
  config.page = { id: '', name };
  delete config.dependency_lock;
  config.tree.placements[2].feature = pins[feature];
  return config;
}
const incompatible = await fetch(admin + '/api/admin/pages', { method: 'POST', headers: {
  Authorization: 'Bearer ' + credential, 'Content-Type': 'application/json', 'Idempotency-Key': key('incompatible'),
}, body: JSON.stringify({ name: 'Incompatible', template_enabled: false,
  feature_config: independentFixture('Incompatible', 'incompatible-article') }) });
assert.equal(incompatible.status, 409, 'an unavailable library API must reject the page');
const failing = await mutate('POST', '/api/admin/pages', { name: 'Failing render', template_enabled: false,
  feature_config: independentFixture('Failing render', 'failing-article') }, 'failing-page');
const failingSnapshot = await request('GET', '/api/admin/snapshots/' + failing.latest_snapshot_id);
const failingBuild = await mutate('POST', '/api/admin/builds', { snapshot_id: failingSnapshot.id,
  expected_snapshot_revision: failingSnapshot.revision, route_id: pages[0].routeID, locale: 'en-US' }, 'failing-build');
let failedBuild;
const failureDeadline = Date.now() + 300_000;
while (Date.now() < failureDeadline) {
  failedBuild = await request('GET', '/api/admin/builds/' + failingBuild.id);
  if (['failed', 'ready', 'cancelled'].includes(failedBuild.state)) break;
  await new Promise(resolve => setTimeout(resolve, 1000));
}
assert.equal(failedBuild?.state, 'failed', 'a throwing feature must fail its build');
const preserved = await request('GET', '/api/admin/router/routes/' + pages[0].routeID);
assert.equal(preserved.target.locale_targets[0].artifact_manifest_file_id, pages[0].manifestID);
assert.equal((await fetch(publicURL + pages[0].path)).status, 200);
console.log(JSON.stringify({ scenario: 'incompatible-library-and-render-failure', rejected: '1/1',
  failedBuild: '1/1', preservedRoute: '1/1', result: 'PASS' }));
const { chromium } = await import(pathToFileURL(join(required('TREE_QA_NODE_MODULES'), 'playwright/index.mjs')));
const browser = await chromium.launch({ executablePath: required('TREE_QA_CHROME'), headless: true, chromiumSandbox: false });
try {
  for (const { path, client } of pages) {
    const page = await browser.newPage();
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    page.on('response', response => { if (response.status() >= 400 && !response.url().endsWith('/favicon.ico')) errors.push(response.url()); });
    const response = await page.goto(publicURL + path, { waitUntil: 'networkidle' });
    if (response.status() !== 200) {
      const readiness = await fetch(admin + '/readyz');
      const body = await response.text();
      const probe = await fetch(publicURL + path);
      console.error(JSON.stringify({ scenario: 'router-delivery-diagnostic', path,
        status: response.status(), body: body.slice(0, 400), readiness: readiness.status,
        probeStatus: probe.status, probeBody: (await probe.text()).slice(0, 400),
        retryAfter: response.headers()['retry-after'] }));
    }
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('article h2').textContent(), 'Fixture article');
    assert.ok(await page.locator('article a').count());
    if (client) assert.equal(await page.locator('aside a').textContent(), 'На главную');
    assert.deepEqual(errors, []);
    await page.close();
    console.log(JSON.stringify({ scenario: 'router-browser-hydration', path, result: 'PASS' }));
  }
  const context = await browser.newContext();
  const editor = await context.newPage();
  const errors = [];
  editor.on('pageerror', error => errors.push(error.message));
  editor.on('dialog', dialog => dialog.accept());
  try {
    await editor.goto(admin + '/admin/login');
    await editor.getByLabel('Учётный ключ').fill(credential);
    await editor.getByRole('button', { name: 'Войти', exact: true }).click();
    await editor.getByRole('heading', { name: 'Войти в Zubrium' }).waitFor({ state: 'hidden' });
    await editor.goto(admin + '/admin/site/pages/' + base.id);
    await editor.getByRole('heading', { name: 'Дерево страницы' }).waitFor();
    await editor.locator('summary').filter({ hasText: 'Поля страницы' }).click();
    assert.equal(await editor.getByLabel('Значение поля «Count»').inputValue(), '0');
    assert.equal(await editor.getByLabel('Значение поля «Enabled»').isChecked(), false);
    await editor.getByRole('button', { name: 'Предпросмотр' }).click();
    for (const item of pages) {
      const checkbox = editor.getByRole('checkbox', { name: new RegExp(item.name + ' · preview') });
      await checkbox.waitFor();
      await checkbox.check();
    }
    await editor.getByRole('button', { name: 'Обновить выбранные' }).click();
    await editor.getByText('Создан снапшот', { exact: false }).nth(1).waitFor({ timeout: 180_000 });
    for (const item of pages) {
      const updated = await request('GET', '/api/admin/pages/' + item.id);
      assert.notEqual(updated.latest_snapshot_id, item.snapshotID);
    }
    // Change the first child after preview. Its stale CAS must fail while
    // the independent second child still receives a new snapshot.
    await editor.getByRole('button', { name: 'Предпросмотр' }).click();
    for (const item of pages) {
      const checkbox = editor.getByRole('checkbox', { name: new RegExp(item.name + ' · preview') });
      await checkbox.waitFor();
      await checkbox.check();
    }
    const first = await request('GET', '/api/admin/pages/' + pages[0].id);
    const competingParent = await request('GET', '/api/admin/snapshots/' + first.latest_snapshot_id);
    const competing = await mutate('POST', '/api/admin/snapshots', {
      page_id: first.id, parent_id: competingParent.id, name: competingParent.name,
      expected_revision: competingParent.revision, payload: competingParent.payload,
    }, 'competing-first');
    await poll('/api/admin/snapshots/' + competing.id, 'competing snapshot');
    const secondBefore = await request('GET', '/api/admin/pages/' + pages[1].id);
    await editor.getByRole('button', { name: 'Обновить выбранные' }).click();
    await editor.getByText('conflict', { exact: false }).first().waitFor({ timeout: 180_000 });
    await editor.getByText('Создан снапшот', { exact: false }).first().waitFor({ timeout: 180_000 });
    const firstAfter = await request('GET', '/api/admin/pages/' + pages[0].id);
    const secondAfter = await request('GET', '/api/admin/pages/' + pages[1].id);
    assert.equal(firstAfter.latest_snapshot_id, competing.id);
    assert.notEqual(secondAfter.latest_snapshot_id, secondBefore.latest_snapshot_id);
    await editor.getByLabel('Название', { exact: true }).fill('Unsaved name');
    await editor.getByRole('link', { name: 'Все страницы' }).click();
    await editor.getByRole('alertdialog').getByText('Есть несохранённые изменения').waitFor();
    await editor.getByRole('button', { name: 'Остаться' }).click();
    assert.deepEqual(errors, []);
    console.log(JSON.stringify({ scenario: 'admin-preview-update-conflict-unsaved-guard', result: 'PASS', denominator: '2/2 pages, 1/1 conflict' }));
  } finally { await context.close(); }
} finally { await browser.close(); }
await writeFile(required('TREE_QA_BINDINGS'), JSON.stringify(pages), { mode: 0o600 });
