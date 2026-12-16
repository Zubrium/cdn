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
  const fragments = [];
  let size = 0;
  for (const placement of input.placements) {
    const context = await browser.newContext({ serviceWorkers: 'block', acceptDownloads: false, locale: placement.context.locale });
    try {
      const documentURL = origin + placement.context.route.path;
      const policy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'none'; base-uri 'none'; frame-src 'none'; form-action 'none'";
      await context.route('**/*', async route => {
        const request = route.request();
        const url = request.url();
        if (request.method() !== 'GET') return route.abort();
        if (url === documentURL && request.isNavigationRequest()) {
          return route.fulfill({ contentType: 'text/html', headers: { 'Content-Security-Policy': policy },
            body: '<!doctype html><meta charset="utf-8"><div id="root"></div>' });
        }
        const file = assets.get(url);
        if (!file) return route.abort();
        return route.fulfill({ path: '/input/' + file.name, contentType: file.media_type });
      });
      const page = await context.newPage();
      await page.goto(documentURL);
      const html = await page.evaluate(async ({ host, placement, timeout, styles }) => {
        await Promise.all(styles.map(href => new Promise((resolve, reject) => {
          const link = document.createElement('link');
          link.rel = 'stylesheet';
          link.href = href;
          link.onload = resolve;
          link.onerror = () => reject(new Error('style_unavailable'));
          document.head.append(link);
        })));
        const { createFeatureHost } = await import(host);
        const root = document.getElementById('root');
        const renderer = createFeatureHost(entry => import(entry), { timeout });
        const result = await renderer.render(placement.context.placementId, placement.entry, root, placement.context);
        if (!result.ok || !root.isConnected) throw new Error('render_failed');
        return root.innerHTML;
      }, { host: input.host, placement, timeout: input.timeout_ms, styles: input.styles ?? [] });
      size += Buffer.byteLength(html);
      if (size > input.max_html_bytes) throw new Error('document_limit');
      fragments.push(html);
    } finally {
      await context.close();
    }
  }
  return fragments;
}

async function renderTree(browser, input) {
  const assets = new Map(input.files.map(file => [origin + file.url, file]));
  const context = await browser.newContext({ serviceWorkers: 'block', acceptDownloads: false,
    locale: input.placements[0].context.locale });
  try {
    const documentURL = origin + input.placements[0].context.route.path;
    await context.route('**/*', async route => {
      const request = route.request();
      if (request.method() !== 'GET') return route.abort();
      if (request.url() === documentURL && request.isNavigationRequest()) {
        return route.fulfill({ contentType: 'text/html', body: '<!doctype html><html><head></head><body></body></html>' });
      }
      const file = assets.get(request.url());
      return file ? route.fulfill({ path: '/input/' + file.name, contentType: file.media_type }) : route.abort();
    });
    const page = await context.newPage();
    await page.goto(documentURL);
    const document = await page.evaluate(async input => {
      const { createFeatureHost, composeFeatureTree } = await import(input.host);
      const host = createFeatureHost(entry => import(entry), { timeout: input.timeout_ms });
      await composeFeatureTree(window.document, host, input.placements, 'prerender');
      const html = window.document.documentElement;
      if (html.children.length !== 2 || html.children[0].tagName !== 'HEAD' || html.children[1].tagName !== 'BODY' ||
          html.querySelector('script, iframe, object, embed, base, meta[http-equiv]')) throw new Error('invalid_document');
      for (const element of [html, ...html.querySelectorAll('*')]) {
        for (const attr of element.attributes) {
          if (/^on/i.test(attr.name) || /^(?:javascript|vbscript):/i.test(attr.value.trim())) throw new Error('unsafe_document');
        }
      }
      // Build system-owned nodes in a detached clone so bootstrap never runs in the sandbox.
      const output = html.cloneNode(true);
      const head = output.querySelector('head');
      const body = output.querySelector('body');
      const policy = window.document.createElement('meta');
      policy.httpEquiv = 'Content-Security-Policy';
      policy.content = input.content_policy;
      head.prepend(policy);
      for (const href of input.styles) {
        const link = window.document.createElement('link');
        link.rel = 'stylesheet'; link.href = href; link.integrity = input.style_integrity[href];
        head.append(link);
      }
      const bootstrap = window.document.createElement('script');
      bootstrap.type = 'application/json'; bootstrap.id = 'website-bootstrap';
      bootstrap.textContent = JSON.stringify(input.bootstrap).replace(/</g, '\\u003c');
      body.append(bootstrap);
      const script = window.document.createElement('script');
      script.type = 'module'; script.src = input.bootstrap_script; script.integrity = input.bootstrap_integrity;
      body.append(script);
      return '<!doctype html>\n' + output.outerHTML;
    }, input);
    if (Buffer.byteLength(document) > input.max_html_bytes) throw new Error('document_limit');
    return document;
  } finally {
    await context.close();
  }
}

const browser = await chromium.launch({ chromiumSandbox: true, headless: true });
try {
  const state = await proof(browser);
  const input = process.argv[2] === 'probe' ? null : JSON.parse(await read('/input/render.json'));
  const document = input?.tree_version === 1 ? await renderTree(browser, input) : '';
  const fragments = !input || input.tree_version === 1 ? [] : await render(browser, input);
  process.stdout.write(JSON.stringify({ state, fragments, document }));
} finally {
  await browser.close();
}
