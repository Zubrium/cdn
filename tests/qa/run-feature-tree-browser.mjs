// Disposable browser fixture. Uses the same feature host and fixture modules as production.
// TREE_QA_NODE_MODULES must point to a dedicated installation of playwright and lighthouse.
import { createServer } from 'node:http';
import { readFile, mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { spawn } from 'node:child_process';
import assert from 'node:assert/strict';

const root = fileURLToPath(new URL('../..', import.meta.url));
const modules = process.env.TREE_QA_NODE_MODULES;
const chrome = process.env.TREE_QA_CHROME;
if (!modules || !chrome) throw new Error('Set TREE_QA_NODE_MODULES and TREE_QA_CHROME');
const { chromium } = await import(pathToFileURL(join(modules, 'playwright/index.mjs')));
const files = new Map([['/runtime.mjs', join(root, 'pkg/featurehost/runtime.mjs')]]);
for (const name of ['document', 'layout', 'article', 'button', 'client-panel']) {
  files.set('/features/' + name + '.mjs', join(root, 'tests/fixtures/feature-trees', name, 'entry.mjs'));
  files.set('/features/' + name + '.css', join(root, 'tests/fixtures/feature-trees', name, 'style.css'));
}
const pages = new Map();
const server = createServer(async (req, res) => {
  try {
    const path = new URL(req.url, 'http://localhost').pathname;
    if (files.has(path)) {
      res.writeHead(200, { 'Content-Type': path.endsWith('.css') ? 'text/css' : 'text/javascript' });
      res.end(await readFile(files.get(path)));
    } else if (pages.has(path) || path === '/render') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(pages.get(path) ?? '<!doctype html><html><head></head><body></body></html>');
    } else { res.writeHead(404); res.end(); }
  } catch { res.writeHead(500); res.end(); }
});
const listen = () => new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
const run = (binary, args) => new Promise((resolve, reject) => {
  const child = spawn(binary, args, { stdio: 'inherit', env: { ...process.env, CHROME_PATH: chrome } });
  child.on('error', reject);
  child.on('exit', code => code === 0 ? resolve() : reject(new Error('Lighthouse exit ' + code)));
});
const placement = (id, name, parentId, slot, mode, slots, context) => ({
  entry: '/features/' + name + '.mjs', parentId, slot, mode, slots,
  context: { placementId: id, featureKey: 'sample-' + name, version: '1.0.0',
    arguments: {}, content: {}, locale: 'en-US', sdk: [], ...context },
});
function tree(path, title, second) {
  const route = { path, params: {}, search: '' };
  const libraryModules = { 'sample-button': { entry: '/features/button.mjs', exports: ['makeButton'] } };
  return [
    placement('root', 'document', '', '', 'prerender', ['content'], {
      route, document: { title, description: 'Feature tree browser acceptance', robots: '', og_metadata: {} },
    }),
    placement('layout', 'layout', 'root', 'content', 'prerender', ['items'], { route }),
    placement('article', 'article', 'layout', 'items', 'prerender', [], {
      route, arguments: { title, body: 'Feature tree browser acceptance.' }, libraryModules,
    }),
    second
      ? placement('panel', 'client-panel', 'layout', 'items', 'client', [], { route, libraryModules })
      : placement('button', 'button', 'layout', 'items', 'prerender', [], { route, arguments: { label: 'Continue', href: '/page/two' } }),
  ];
}

const temp = await mkdtemp(join(tmpdir(), 'website-tree-browser-'));
let browser;
try {
  await listen();
  const base = 'http://127.0.0.1:' + server.address().port;
  browser = await chromium.launch({ executablePath: resolve(chrome), headless: true, chromiumSandbox: false });
  for (const [path, title, second] of [['/page/one', 'First page', false], ['/page/two', 'Second page', true]]) {
    const placements = tree(path, title, second);
    const page = await browser.newPage();
    await page.goto(base + '/render');
    const html = await page.evaluate(async placements => {
      const { createFeatureHost, composeFeatureTree } = await import('/runtime.mjs');
      const host = createFeatureHost(entry => import(entry), { timeout: 5000 });
      await composeFeatureTree(document, host, placements, 'prerender');
      return '<!doctype html>' + document.documentElement.outerHTML;
    }, placements);
    const json = JSON.stringify(placements).replace(/</g, '\\u003c');
    const bootstrap = `<script type="module">
      import { createFeatureHost, composeFeatureTree } from '/runtime.mjs';
      const placements = ${json};
      const host = createFeatureHost(entry => import(entry), { timeout: 5000 });
      window.treeResult = await composeFeatureTree(document, host, placements, 'browser');
    </script>`;
    pages.set(path, html.replace('</head>', '<link rel="stylesheet" href="/features/layout.css"><link rel="stylesheet" href="/features/article.css"><link rel="stylesheet" href="/features/button.css"></head>')
      .replace('</body>', bootstrap + '</body>'));
    await page.close();
    const noJS = await browser.newContext({ javaScriptEnabled: false });
    const staticPage = await noJS.newPage();
    await staticPage.goto(base + path);
    assert.equal(await staticPage.title(), title);
    assert.equal(await staticPage.locator('article h2').textContent(), title);
    assert.equal(await staticPage.locator('aside').count(), 0);
    assert.ok(await staticPage.locator('article a').count());
    await noJS.close();
    const live = await browser.newPage();
    await live.goto(base + path);
    await live.waitForFunction(() => window.treeResult !== undefined);
    assert.deepEqual(await live.evaluate(() => window.treeResult.failed), []);
    if (second) assert.equal(await live.locator('aside a').textContent(), 'На главную');
    await live.keyboard.press('Tab');
    assert.equal(await live.evaluate(() => document.activeElement.tagName), 'A');
    await live.close();
    const output = join(temp, (second ? 'two' : 'one') + '.json');
    await run(process.execPath, [join(modules, 'lighthouse/cli/index.js'), base + path,
      '--chrome-flags=--headless --no-sandbox --disable-dev-shm-usage',
      '--only-categories=performance,accessibility,best-practices,seo', '--output=json', '--output-path=' + output, '--quiet']);
    const report = JSON.parse(await readFile(output, 'utf8'));
    assert.equal(report.runtimeError, undefined);
    console.log(JSON.stringify({ path, lighthouse: Object.fromEntries(Object.entries(report.categories).map(([key, value]) => [key, value.score])) }));
  }
} finally {
  if (browser) await browser.close();
  await new Promise(resolve => server.close(resolve));
  await rm(temp, { recursive: true, force: true });
}
