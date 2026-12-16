// Browser acceptance for the actual immutable artifacts exported by the sandbox test.
import { createServer } from 'node:http';
import { readFile, mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { spawn } from 'node:child_process';
import assert from 'node:assert/strict';

const modules = process.env.TREE_QA_NODE_MODULES;
const chrome = process.env.TREE_QA_CHROME;
const artifacts = process.env.TREE_QA_ARTIFACTS;
if (!modules || !chrome || !artifacts) throw new Error('Missing disposable artifact browser configuration');
const root = resolve(artifacts);
const { chromium } = await import(pathToFileURL(join(modules, 'playwright/index.mjs')));
const server = createServer(async (req, res) => {
  try {
    const path = new URL(req.url, 'http://localhost').pathname;
    if (path === '/favicon.ico') { res.writeHead(204); res.end(); return; }
    if (!/^\/page\/(one|two)(?:\/assets\/[a-zA-Z0-9._/-]+)?$/.test(path)) {
      res.writeHead(404); res.end(); return;
    }
    const file = resolve(root, '.' + path + (path.includes('/assets/') ? '' : '/index.html'));
    if (!file.startsWith(root + sep)) { res.writeHead(404); res.end(); return; }
    const type = file.endsWith('.html') ? 'text/html; charset=utf-8'
      : file.endsWith('.css') ? 'text/css' : file.endsWith('.mjs') ? 'text/javascript' : 'application/octet-stream';
    const body = await readFile(file);
    res.writeHead(200, { 'Content-Type': type });
    res.end(body);
  } catch { res.writeHead(404); res.end(); }
});
const run = (binary, args) => new Promise((resolve, reject) => {
  const child = spawn(binary, args, { stdio: 'inherit', env: { ...process.env, CHROME_PATH: chrome } });
  child.on('error', reject);
  child.on('exit', code => code === 0 ? resolve() : reject(new Error('Lighthouse exit ' + code)));
});
const temp = await mkdtemp(join(tmpdir(), 'website-tree-artifact-browser-'));
let browser;
try {
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const base = 'http://127.0.0.1:' + server.address().port;
  browser = await chromium.launch({ executablePath: resolve(chrome), headless: true, chromiumSandbox: false });
  for (const [path, client] of [['/page/one', false], ['/page/two', true]]) {
    const staticContext = await browser.newContext({ javaScriptEnabled: false });
    const staticPage = await staticContext.newPage();
    assert.equal((await staticPage.goto(base + path)).status(), 200);
    assert.equal(await staticPage.locator('article h2').textContent(), 'Fixture article');
    assert.ok(await staticPage.locator('article a').count());
    assert.equal(await staticPage.locator('aside').count(), 0);
    await staticContext.close();
    const page = await browser.newPage();
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    page.on('response', response => { if (response.status() >= 400) errors.push(response.url() + ': ' + response.status()); });
    await page.goto(base + path, { waitUntil: 'networkidle' });
    if (client) assert.equal(await page.locator('aside a').textContent(), 'На главную');
    const loaded = await page.evaluate(() => performance.getEntriesByType('resource').some(entry => entry.name.includes('/assets/hydrate.')));
    assert.equal(loaded, true, 'production hydration module loaded');
    assert.deepEqual(errors, []);
    await page.keyboard.press('Tab');
    assert.equal(await page.evaluate(() => document.activeElement.tagName), 'A');
    await page.close();
    const output = join(temp, (client ? 'two' : 'one') + '.json');
    await run(process.execPath, [join(modules, 'lighthouse/cli/index.js'), base + path,
      '--chrome-flags=--headless --no-sandbox --disable-dev-shm-usage',
      '--only-categories=performance,accessibility,best-practices,seo', '--output=json', '--output-path=' + output, '--quiet']);
    const report = JSON.parse(await readFile(output, 'utf8'));
    assert.equal(report.runtimeError, undefined);
    console.log(JSON.stringify({ path, source: 'production-sandbox-artifact', lighthouse:
      Object.fromEntries(Object.entries(report.categories).map(([key, value]) => [key, value.score])) }));
  }
} finally {
  if (browser) await browser.close();
  await new Promise(resolve => server.close(resolve));
  await rm(temp, { recursive: true, force: true });
}
