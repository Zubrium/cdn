// Verify durable fan-out and preservation of the failed route on the disposable stack.
import { readFile } from 'node:fs/promises';
import assert from 'node:assert/strict';

const admin = process.env.E2E_ADMIN_URL;
const publicURL = process.env.E2E_PUBLIC_URL;
if (process.env.E2E_DISPOSABLE !== '1' || admin !== 'http://127.0.0.1:18080' ||
    publicURL !== 'http://127.0.0.1:18081' || !process.env.TREE_QA_BINDINGS ||
    !process.env.E2E_BOOTSTRAP_CREDENTIAL) throw new Error('Disposable configuration required');
const pages = JSON.parse(await readFile(process.env.TREE_QA_BINDINGS, 'utf8'));
async function get(path) {
  const response = await fetch(admin + path, { headers: { Authorization: 'Bearer ' + process.env.E2E_BOOTSTRAP_CREDENTIAL } });
  if (!response.ok) throw new Error(path + ' returned ' + response.status);
  return response.json();
}
const health = await fetch(admin + '/healthz');
assert.equal(health.status, 204);
assert.equal(health.headers.get('x-zubrium-build-identity'), process.env.E2E_EXPECTED_BUILD_IDENTITY);
// Create a new publication after the trusted bindings are enabled.
const workspace = await get('/api/admin/content/workspace?locale=en-US');
const publish = await fetch(admin + '/api/admin/content/workspace/publish?locale=en-US', {
  method: 'POST', headers: { Authorization: 'Bearer ' + process.env.E2E_BOOTSTRAP_CREDENTIAL,
    'Content-Type': 'application/json', 'Idempotency-Key': 'tree-publication-' + process.env.E2E_RUN_ID },
  body: JSON.stringify({ expected_revision: workspace.revision }),
});
assert.equal(publish.status, 200, 'a new content publication must trigger durable fan-out');
const deadline = Date.now() + 720_000;
let workflow;
while (Date.now() < deadline) {
  let cursor = '';
  do {
    const query = cursor ? '?before=' + encodeURIComponent(cursor) : '';
    const result = await get('/api/coordinator/workflows' + query);
    workflow = result.items.find(item => item.owner_engine_id === 'engine.publication');
    cursor = result.next_cursor || '';
  } while (!workflow && cursor);
  if (workflow && ['succeeded', 'failed', 'cancelled'].includes(workflow.state)) break;
  await new Promise(resolve => setTimeout(resolve, 2000));
}
assert.ok(workflow && ['succeeded', 'failed'].includes(workflow.state), 'publication workflow must settle');
const detail = await get('/api/coordinator/workflows/' + workflow.id);
console.log(JSON.stringify({ scenario: 'publication-workflow-diagnostics', workflow: workflow.id,
  state: workflow.state, routes: pages.map(({ routeID, snapshotID }) => ({ routeID, snapshotID })),
  tasks: detail.tasks.items.map(({ emission_key, state, error_code, worker }) => ({ emission_key, state, error_code, operation: worker?.operation_id })) }));

const manifest = route => route.target.locale_targets.find(slot => slot.locale === 'en-US').artifact_manifest_file_id;
let first;
while (Date.now() < deadline) {
  first = await get('/api/admin/router/routes/' + pages[0].routeID);
  if (manifest(first) !== pages[0].manifestID) break;
  await new Promise(resolve => setTimeout(resolve, 2000));
}
assert.ok(first, 'first route must be readable');
const second = await get('/api/admin/router/routes/' + pages[1].routeID);
assert.notEqual(manifest(first), pages[0].manifestID, 'valid route must activate a new artifact');
assert.equal(manifest(second), pages[1].manifestID, 'failed route must retain its previous artifact');
for (const page of pages) {
  const response = await fetch(publicURL + page.path);
  assert.equal(response.status, 200, 'previous or new artifact remains available');
  assert.match(await response.text(), /Fixture article/);
}
console.log(JSON.stringify({ scenario: 'publication-partial-router-cas', workflow: workflow.id,
  workflowState: workflow.state, successfulRoutes: '1/1', preservedFailedRoutes: '1/1', result: 'PASS' }));
