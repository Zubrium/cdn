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
  if (input && input.tree_version !== 1) throw new Error('unsupported_tree_version');
  const document = input ? await renderTree(browser, input) : '';
  const fragments = [];
  process.stdout.write(JSON.stringify({ state, fragments, document }));
} finally {
  await browser.close();
}
