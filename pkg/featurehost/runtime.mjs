// static-lifecycle browser host.
// Package metadata is compiled into the immutable artifact. Placement features
// receive only the provider APIs named in their own manifest dependency list.

const LIFECYCLE = Object.freeze(['render', 'hydrate', 'update', 'dispose']);
const EXPORT_NAME = /^[A-Za-z_$][A-Za-z0-9_$]*$/;
const SEMVER = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;
const STABLE_RANGE = /^(?:\^|~|>=|<)?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;

function assertExports(module) {
  for (const name of LIFECYCLE) {
    if (typeof module[name] !== 'function') {
      throw new Error('missing lifecycle export: ' + name);
    }
  }
}

function serializableContext(context) {
  if (!context || typeof context !== 'object' || typeof context.placementId !== 'string') {
    throw new Error('invalid feature context');
  }
  const forbidden = ['credential', 'password', 'secret', 'token', 'apikey', 'authorization', 'cookie'];
  for (const key of Object.keys(context)) {
    if (forbidden.some((part) => key.toLowerCase().includes(part)) && key !== 'signal') {
      throw new Error('secret-like key in feature context');
    }
  }
  const declaredVariants = context.media === undefined ? Object.create(null) : context.media;
  if (!declaredVariants || typeof declaredVariants !== 'object' || Array.isArray(declaredVariants)) {
    throw new Error('invalid media context');
  }
  const scopedVariants = Object.create(null);
  for (const primaryUrl of Object.keys(declaredVariants)) {
    const variants = declaredVariants[primaryUrl];
    if (typeof primaryUrl !== 'string' || !variants || typeof variants !== 'object' || Array.isArray(variants)) {
      throw new Error('invalid media context');
    }
    const scoped = Object.create(null);
    for (const name of Object.keys(variants)) {
      const url = variants[name];
      if (typeof name !== 'string' || typeof url !== 'string' || url.length === 0) {
        throw new Error('invalid media context');
      }
      scoped[name] = url;
    }
    scopedVariants[primaryUrl] = Object.freeze(scoped);
  }
  const media = Object.freeze({
    variant(primaryUrl, name) {
      if (typeof primaryUrl !== 'string' || typeof name !== 'string' ||
          !Object.hasOwn(scopedVariants, primaryUrl)) return undefined;
      const variants = scopedVariants[primaryUrl];
      return Object.hasOwn(variants, name) ? variants[name] : undefined;
    },
  });
  return Object.freeze({ ...context, media });
}

function timeoutPromise(promise, timeout) {
  if (!Number.isFinite(timeout) || timeout <= 0) {
    return promise;
  }
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('lifecycle timeout')), timeout);
    promise.then(
      (value) => { clearTimeout(timer); resolve(value); },
      (error) => { clearTimeout(timer); reject(error); },
    );
  });
}

function objectRecord(value) {
  return !!value && typeof value === 'object' && !Array.isArray(value) &&
    (Object.getPrototypeOf(value) === Object.prototype || Object.getPrototypeOf(value) === null);
}

function validSignal(value) {
  return value && typeof value.aborted === 'boolean' && typeof value.addEventListener === 'function' &&
    typeof value.removeEventListener === 'function';
}

function assertUniqueNames(names, label) {
  if (!Array.isArray(names) || names.length === 0) throw new Error('invalid ' + label);
  const seen = new Set();
  for (const name of names) {
    if (typeof name !== 'string' || !EXPORT_NAME.test(name) || seen.has(name)) {
      throw new Error('invalid ' + label);
    }
    seen.add(name);
  }
}

function assertDependencies(dependencies) {
  if (!Array.isArray(dependencies) || dependencies.length > 128) throw new Error('invalid provider dependencies');
  const seen = new Set();
  for (const dependency of dependencies) {
    if (!objectRecord(dependency) || typeof dependency.featureKey !== 'string' ||
        !/^[a-z][a-z0-9._-]{0,127}$/.test(dependency.featureKey) ||
        typeof dependency.apiVersion !== 'string' || !SEMVER.test(dependency.apiVersion) ||
        typeof dependency.range !== 'string' || !STABLE_RANGE.test(dependency.range) || seen.has(dependency.featureKey)) {
      throw new Error('invalid provider dependency');
    }
    assertUniqueNames(dependency.exports, 'provider dependency exports');
    seen.add(dependency.featureKey);
  }
}

function providerCallContext(signal) {
  return Object.freeze({ signal });
}

function abortError(signal) {
  return signal.reason || new DOMException('Aborted', 'AbortError');
}

function awaitProviderCall(value, signal) {
  if (!value || typeof value.then !== 'function') {
    if (signal.aborted) throw abortError(signal);
    return value;
  }
  return new Promise((resolve, reject) => {
    let settled = false;
    const cleanup = () => signal.removeEventListener('abort', onAbort);
    const onAbort = () => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(abortError(signal));
    };
    signal.addEventListener('abort', onAbort, { once: true });
    Promise.resolve(value).then(
      (result) => {
        if (settled) return;
        settled = true;
        cleanup();
        if (signal.aborted) reject(abortError(signal));
        else resolve(result);
      },
      (error) => {
        if (settled) return;
        settled = true;
        cleanup();
        reject(error);
      },
    );
    if (signal.aborted) onAbort();
  });
}

function exposeProvider(provider, declaredExports, signal) {
  const facade = Object.create(null);
  for (const name of declaredExports) {
    const method = provider.api[name];
    facade[name] = (...args) => {
      let context;
      let callSignal;
      let parameters;
      if (signal !== undefined) {
        callSignal = signal;
        context = providerCallContext(signal);
        parameters = args;
      } else {
        context = args[0];
        if (!objectRecord(context) || !validSignal(context.signal)) {
          throw new Error('provider dependency call context is required');
        }
        callSignal = context.signal;
        parameters = args.slice(1);
      }
      if (callSignal.aborted) throw abortError(callSignal);
      return awaitProviderCall(method(context, ...parameters), callSignal);
    };
  }
  return Object.freeze(facade);
}

function validateOrigin(value) {
  if (typeof value !== 'string' || value.length === 0) throw new Error('invalid provider origin');
  let parsed;
  try { parsed = new URL(value); } catch { throw new Error('invalid provider origin'); }
  if (parsed.protocol !== 'https:' || parsed.origin !== value || parsed.username || parsed.password ||
      parsed.pathname !== '/' || parsed.search || parsed.hash) {
    throw new Error('invalid provider origin');
  }
  return value;
}

function makePublicFetch(origins) {
  if (!Array.isArray(origins)) throw new Error('invalid public API origins');
  const allowed = new Set(origins.map(validateOrigin));
  return async (input, options) => {
    if (typeof input !== 'string' || !objectRecord(options) || !validSignal(options.signal)) {
      throw new Error('invalid anonymous request');
    }
    let url;
    try { url = new URL(input); } catch { throw new Error('invalid anonymous request URL'); }
    if (url.protocol !== 'https:' || !allowed.has(url.origin) || url.username || url.password || url.hash) {
      throw new Error('anonymous request origin is not declared');
    }
    const allowedOptions = new Set(['method', 'headers', 'body', 'signal']);
    for (const key of Object.keys(options)) {
      if (!allowedOptions.has(key)) throw new Error('unsupported anonymous request option');
    }
    const method = options.method === undefined ? 'GET' : options.method;
    if (method !== 'GET' && method !== 'POST') throw new Error('unsupported anonymous request method');
    if (method === 'GET' && options.body !== undefined) throw new Error('GET request cannot have a body');
    if (options.body !== undefined && typeof options.body !== 'string') throw new Error('invalid anonymous request body');
    const headers = new Headers();
    if (options.headers !== undefined) {
      if (!objectRecord(options.headers)) throw new Error('invalid anonymous request headers');
      for (const [name, value] of Object.entries(options.headers)) {
        const key = name.toLowerCase();
        if ((key !== 'accept' && key !== 'content-type') || typeof value !== 'string') {
          throw new Error('anonymous request headers are restricted');
        }
        headers.set(key, value);
      }
    }
    if (options.signal.aborted) throw options.signal.reason || new DOMException('Aborted', 'AbortError');
    const response = await globalThis.fetch(url.href, {
      method,
      headers,
      body: options.body,
      signal: options.signal,
      credentials: 'omit',
      redirect: 'error',
      referrerPolicy: 'no-referrer',
      mode: 'cors',
      cache: 'no-store',
    });
    if (options.signal.aborted) throw options.signal.reason || new DOMException('Aborted', 'AbortError');
    return response;
  };
}

export function createFeatureHost(importer, options = {}) {
  if (typeof importer !== 'function') {
    throw new Error('feature module importer is required');
  }
  if (!objectRecord(options.packages)) {
    throw new Error('immutable feature package registry is required');
  }
  const timeout = Number(options.timeout) || 0;
  const packages = options.packages;
  const placements = new Map();
  const modules = new Map();
  const providers = new Map();

  function packageFor(featureKey, kind) {
    const descriptor = packages[featureKey];
    if (!objectRecord(descriptor) || typeof descriptor.entry !== 'string' || descriptor.entry.length === 0 ||
        (kind && descriptor.kind !== kind)) {
      throw new Error('feature package is not available');
    }
    if (descriptor.kind !== 'placement' && descriptor.kind !== 'provider') {
      throw new Error('invalid feature package kind');
    }
    assertDependencies(descriptor.dependencies);
    if (descriptor.kind === 'provider') {
      if (typeof descriptor.apiVersion !== 'string' || !SEMVER.test(descriptor.apiVersion)) throw new Error('invalid provider API version');
      assertUniqueNames(descriptor.exports, 'provider exports');
      if (!Array.isArray(descriptor.origins) || descriptor.origins.length > 32 || new Set(descriptor.origins).size !== descriptor.origins.length) {
        throw new Error('invalid provider origins');
      }
      descriptor.origins.forEach(validateOrigin);
    }
    return descriptor;
  }

  async function loadModule(featureKey, descriptor) {
    let pending = modules.get(featureKey);
    if (!pending) {
      pending = Promise.resolve(importer(descriptor.entry));
      modules.set(featureKey, pending);
    }
    return pending;
  }

  async function loadProvider(featureKey, ancestors = new Set()) {
    if (ancestors.has(featureKey)) throw new Error('provider dependency cycle');
    const existing = providers.get(featureKey);
    if (existing) return existing;
    const descriptor = packageFor(featureKey, 'provider');
    const pending = (async () => {
      const module = await loadModule(featureKey, descriptor);
      if (!objectRecord(module) || Object.keys(module).length !== 1 || typeof module.createProvider !== 'function') {
        throw new Error('provider entry must export only createProvider');
      }
      const nextAncestors = new Set(ancestors);
      nextAncestors.add(featureKey);
      const dependencyAPIs = Object.create(null);
      for (const dependency of descriptor.dependencies) {
        const child = packageFor(dependency.featureKey, 'provider');
        if (child.apiVersion !== dependency.apiVersion || dependency.exports.some((name) => !child.exports.includes(name))) {
          throw new Error('provider dependency API mismatch');
        }
        const loaded = await loadProvider(dependency.featureKey, nextAncestors);
        dependencyAPIs[dependency.featureKey] = exposeProvider(loaded, dependency.exports, undefined);
      }
      const providerContext = Object.freeze({
        dependencies: Object.freeze(dependencyAPIs),
        publicFetch: makePublicFetch(descriptor.origins),
      });
      const api = await module.createProvider(providerContext);
      if (!objectRecord(api)) throw new Error('provider factory must return an API object');
      const actual = Object.keys(api).sort();
      const expected = [...descriptor.exports].sort();
      if (actual.length !== expected.length || actual.some((name, index) => name !== expected[index])) {
        throw new Error('provider factory export surface mismatch');
      }
      for (const name of expected) {
        if (typeof api[name] !== 'function') throw new Error('provider export must be a function');
      }
      return Object.freeze({ descriptor, api: Object.freeze(api) });
    })();
    providers.set(featureKey, pending);
    try {
      return await pending;
    } catch (error) {
      providers.delete(featureKey);
      throw error;
    }
  }

  async function providerAPIsFor(featureKey, signal) {
    const descriptor = packageFor(featureKey, 'placement');
    const scoped = Object.create(null);
    for (const dependency of descriptor.dependencies) {
      const providerDescriptor = packageFor(dependency.featureKey, 'provider');
      if (providerDescriptor.apiVersion !== dependency.apiVersion ||
          dependency.exports.some((name) => !providerDescriptor.exports.includes(name))) {
        throw new Error('placement provider API mismatch');
      }
      const provider = await loadProvider(dependency.featureKey);
      scoped[dependency.featureKey] = exposeProvider(provider, dependency.exports, signal);
    }
    return Object.freeze(scoped);
  }

  function placementFor(placementId, featureKey) {
    let placement = placements.get(placementId);
    if (!placement) {
      placement = { featureKey, module: null, root: null, active: null, pending: null, controller: null, disposed: false };
      placements.set(placementId, placement);
    } else if (placement.featureKey !== featureKey) {
      throw new Error('placement feature cannot change without disposal');
    }
    return placement;
  }

  async function loadPlacement(placement) {
    if (!placement.module) {
      const descriptor = packageFor(placement.featureKey, 'placement');
      const module = await loadModule(placement.featureKey, descriptor);
      assertExports(module);
      placement.module = module;
    }
    return placement.module;
  }

  async function invoke(placement, operation, context) {
    if (placement.disposed) return { ok: false, code: 'disposed' };
    if (placement.active) {
      if (operation !== 'update') return { ok: false, code: 'busy' };
      placement.pending = context;
      placement.controller.abort();
      return { ok: true, code: 'queued' };
    }
    const controller = new AbortController();
    placement.controller = controller;
    const prepared = { ...serializableContext(context), signal: controller.signal };
    placement.active = operation;
    let finishActive;
    placement.activeDone = new Promise((resolve) => { finishActive = resolve; });
    try {
      const [module, scopedProviders] = await Promise.all([
        loadPlacement(placement), providerAPIsFor(placement.featureKey, controller.signal),
      ]);
      await timeoutPromise(Promise.resolve(module[operation](placement.root, Object.freeze(prepared), scopedProviders)), timeout);
      return { ok: true };
    } catch (error) {
      return { ok: false, code: error && error.message ? 'lifecycle_failed' : 'unknown' };
    } finally {
      placement.active = null;
      placement.controller = null;
      finishActive();
      const next = placement.pending;
      placement.pending = null;
      if (next && !placement.disposed) await invoke(placement, 'update', next);
    }
  }

  return Object.freeze({
    render: (placementId, featureKey, root, context) => {
      const placement = placementFor(placementId, featureKey);
      placement.root = root;
      return invoke(placement, 'render', context);
    },
    hydrate: (placementId, featureKey, root, context) => {
      const placement = placementFor(placementId, featureKey);
      placement.root = root;
      return invoke(placement, 'hydrate', context);
    },
    update: (placementId, featureKey, context) => invoke(placementFor(placementId, featureKey), 'update', context),
    dispose: async (placementId) => {
      const placement = placements.get(placementId);
      if (!placement || placement.disposed) return { ok: true };
      if (placement.controller) placement.controller.abort();
      placement.disposed = true;
      try {
        if (placement.activeDone) await timeoutPromise(placement.activeDone, timeout);
        if (placement.module) await timeoutPromise(Promise.resolve(placement.module.dispose(placement.root)), timeout);
      } catch {
        return { ok: false, code: 'dispose_failed' };
      } finally {
        placements.delete(placementId);
      }
      return { ok: true };
    },
  });
}
