import { readFile } from 'node:fs/promises';
import { networkInterfaces } from 'node:os';
import { chromium } from '/opt/prerender/node_modules/playwright/index.mjs';

const origin = 'https://website-prerender.invalid';
const read = (file) => readFile(file, 'utf8');

async function proof(browser) {
  const status = await read('/proc/self/status');
  const get = (name) => status.match(new RegExp('^' + name + ':\\s+(\\S+)', 'm'))?.[1];
  const mounts = (await read('/proc/self/mountinfo')).split('\n').map(line => line.split(' '));
  return {
    seccomp_mode: Number(get('Seccomp')),
    cap_eff: get('CapEff'),
    no_new_privs: get('NoNewPrivs') === '1',
    cpu_quota: (await read('/sys/fs/cgroup/cpu.max')).trim(),
    memory_limit_bytes: Number(await read('/sys/fs/cgroup/memory.max')),
    pids_limit: Number(await read('/sys/fs/cgroup/pids.max')),
    read_only_root_fs: mounts.find(fields => fields[4] === '/')?.[5].split(',').includes('ro') === true,
    network_denied: Object.values(networkInterfaces()).flat().every(address => address.internal),
    browser_version: browser.version(),
  };
}

async function render(browser, input) {
  const assets = new Map(input.files.map(file => [origin + file.url, file]));
  if (!Array.isArray(input.placements) || input.placements.length === 0) throw new Error('placements_required');
  const documentURL = origin + input.placements[0].context.route.path;
  const policy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'none'; base-uri 'none'; frame-src 'none'; form-action 'none'";
  const context = await browser.newContext({ serviceWorkers: 'block', acceptDownloads: false, locale: input.placements[0].context.locale });
  try {
    await context.route('**/*', async route => {
      const request = route.request();
      const url = request.url();
      if (request.method() !== 'GET') return route.abort();
      if (url === documentURL && request.isNavigationRequest()) {
        return route.fulfill({ contentType: 'text/html', headers: { 'Content-Security-Policy': policy },
          body: '<!doctype html><meta charset="utf-8"><main id="root"></main>' });
      }
      const file = assets.get(url);
      if (!file) return route.abort();
      return route.fulfill({ path: '/input/' + file.name, contentType: file.media_type });
    });
    const page = await context.newPage();
    await page.goto(documentURL);
    const fragments = await page.evaluate(async ({ host, placements, timeout, styles, packages }) => {
      await Promise.all(styles.map(href => new Promise((resolve, reject) => {
        const link = document.createElement('link');
        link.rel = 'stylesheet';
        link.href = href;
        link.onload = resolve;
        link.onerror = () => reject(new Error('style_unavailable'));
        document.head.append(link);
      })));
      const { createFeatureHost } = await import(host);
      const renderer = createFeatureHost(entry => import(entry), { timeout, packages });
      const documentRoot = document.getElementById('root');
      const result = [];
      for (let index = 0; index < placements.length; index += 1) {
        const placement = placements[index];
        const root = document.createElement('div');
        root.id = 'placement-root-' + index;
        documentRoot.append(root);
        const id = placement.context.placementId;
        const rendered = await renderer.render(id, placement.feature_key, root, placement.context);
        if (!rendered.ok || !root.isConnected) throw new Error('render_failed');
        result.push(root.innerHTML);
      }
      return result;
    }, { host: input.host, placements: input.placements, timeout: input.timeout_ms, styles: input.styles ?? [], packages: input.packages });
    let size = 0;
    for (const fragment of fragments) {
      size += Buffer.byteLength(fragment);
      if (size > input.max_html_bytes) throw new Error('document_limit');
    }
    return fragments;
  } finally {
    await context.close();
  }
}

const browser = await chromium.launch({ chromiumSandbox: true, headless: true });
try {
  const state = await proof(browser);
  const fragments = process.argv[2] === 'probe'
    ? []
    : await render(browser, JSON.parse(await read('/input/render.json')));
  process.stdout.write(JSON.stringify({ state, fragments }));
} finally {
  await browser.close();
}
