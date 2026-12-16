// static-lifecycle browser host.
// The host owns one lifecycle operation per placement, cooperative cancellation,
// bounded waiting and error isolation. Feature code only receives the public
// context and an AbortSignal; it never sees host services or credentials.

const LIFECYCLE = Object.freeze(['render', 'hydrate', 'update', 'dispose']);

function assertExports(module) {
  for (const name of LIFECYCLE) {
    if (typeof module[name] !== 'function') {
      throw new Error('missing lifecycle export: ' + name);
    }
  }
}

function serializableContext(context, importer) {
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
  const { libraryModules, ...publicContext } = context;
  if (libraryModules === undefined) return Object.freeze({ ...publicContext, media });
  if (!libraryModules || typeof libraryModules !== 'object' || Array.isArray(libraryModules)) {
    throw new Error('invalid library context');
  }
  const modules = new Map();
  const libraries = Object.freeze({
    async load(key) {
      if (typeof key !== 'string' || !Object.hasOwn(libraryModules, key)) throw new Error('undeclared library');
      const descriptor = libraryModules[key];
      if (!descriptor || typeof descriptor.entry !== 'string' || !Array.isArray(descriptor.exports)) {
        throw new Error('invalid library descriptor');
      }
      if (!modules.has(key)) {
        modules.set(key, Promise.resolve(importer(descriptor.entry)).then(module => {
          const result = Object.create(null);
          for (const name of descriptor.exports) {
            if (typeof name !== 'string' || !Object.hasOwn(module, name)) throw new Error('missing library export');
            result[name] = module[name];
          }
          return Object.freeze(result);
        }));
      }
      return modules.get(key);
    },
  });
  return Object.freeze({ ...publicContext, media, libraries });
}

function timeoutPromise(promise, timeout, signal) {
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

export function createFeatureHost(importer, options = {}) {
  if (typeof importer !== 'function') {
    throw new Error('feature module importer is required');
  }
  const timeout = Number(options.timeout) || 0;
  const placements = new Map();

  function placementFor(placementId, entry) {
    let placement = placements.get(placementId);
    if (!placement) {
      placement = { module: null, entry, root: null, active: null, pending: null, controller: null, disposed: false };
      placements.set(placementId, placement);
    }
    return placement;
  }

  async function load(placement) {
    if (!placement.module) {
      const module = await importer(placement.entry);
      assertExports(module);
      placement.module = module;
    }
    return placement.module;
  }

  async function invoke(placement, operation, context) {
    if (placement.disposed) {
      return { ok: false, code: 'disposed' };
    }
    if (placement.active) {
      if (operation !== 'update') {
        return { ok: false, code: 'busy' };
      }
      placement.pending = context;
      placement.controller.abort();
      return { ok: true, code: 'queued' };
    }
    const controller = new AbortController();
    placement.controller = controller;
    const prepared = { ...serializableContext(context, importer), signal: controller.signal };
    placement.active = operation;
    let finishActive;
    placement.activeDone = new Promise((resolve) => { finishActive = resolve; });
    try {
      const module = await load(placement);
      const call = module[operation](placement.root, prepared);
      await timeoutPromise(Promise.resolve(call), timeout, controller.signal);
      return { ok: true };
    } catch (error) {
      return { ok: false, code: error && error.message ? 'lifecycle_failed' : 'unknown' };
    } finally {
      placement.active = null;
      placement.controller = null;
      finishActive();
      const next = placement.pending;
      placement.pending = null;
      if (next && !placement.disposed) {
        await invoke(placement, 'update', next);
      }
    }
  }

  return Object.freeze({
    render: (placementId, entry, root, context) => {
      const placement = placementFor(placementId, entry);
      placement.root = root;
      return invoke(placement, 'render', context);
    },
    hydrate: (placementId, entry, root, context) => {
      const placement = placementFor(placementId, entry);
      placement.root = root;
      return invoke(placement, 'hydrate', context);
    },
    update: (placementId, entry, context) => invoke(placementFor(placementId, entry), 'update', context),
    dispose: async (placementId, entry) => {
      const placement = placements.get(placementId);
      if (!placement || placement.disposed) {
        return { ok: true };
      }
      if (placement.controller) {
        placement.controller.abort();
      }
      placement.disposed = true;
      try {
        if (placement.activeDone) {
          await timeoutPromise(placement.activeDone, timeout);
        }
        if (placement.module) {
          await timeoutPromise(Promise.resolve(placement.module.dispose(placement.root)), timeout);
        }
      } catch (error) {
        return { ok: false, code: 'dispose_failed' };
      } finally {
        placements.delete(placementId);
      }
      return { ok: true };
    },
  });
}

// Compose a pinned placement tree using template slot markers owned by each feature.
// The document feature renders into <html>; other placement roots are host-owned.
export async function composeFeatureTree(document, host, placements, phase) {
  if (!document || !host || !Array.isArray(placements) || !placements.length ||
      (phase !== 'prerender' && phase !== 'browser')) throw new Error('invalid feature tree');
  const roots = new Map();
  const failed = new Set();
  const seen = new Set();
  const owned = (root, selector) => Array.from(root.querySelectorAll(selector))
    .filter(element => element.closest('[data-feature-placement]') === root);
  for (let index = 0; index < placements.length; index++) {
    const placement = placements[index];
    const id = placement.context?.placementId;
    if (typeof id !== 'string' || seen.has(id) || !['prerender', 'client'].includes(placement.mode)) {
      throw new Error('invalid placement');
    }
    seen.add(id);
    if (failed.has(placement.parentId)) { failed.add(id); continue; }
    try {
      let root;
      if (index === 0) {
        if (placement.parentId || placement.mode !== 'prerender') throw new Error('invalid document root');
        root = document.documentElement;
        if (phase === 'prerender') root.replaceChildren();
        root.setAttribute('data-feature-placement', id);
      } else {
        const parent = roots.get(placement.parentId);
        if (!parent || !parent.slots.has(placement.slot)) throw new Error('invalid parent slot');
        if (parent.mode === 'client' && phase === 'prerender') {
          if (placement.mode !== 'client') throw new Error('prerender below client');
          roots.set(id, { root: null, slots: new Set(placement.slots ?? []), mode: placement.mode });
          continue;
        }
        const markers = owned(parent.root, 'template[data-feature-slot]')
          .filter(element => element.getAttribute('data-feature-slot') === placement.slot);
        if (markers.length !== 1) throw new Error('invalid slot marker');
        const existing = Array.from(parent.root.querySelectorAll('[data-feature-placement]'))
          .filter(element => element.parentElement?.closest('[data-feature-placement]') === parent.root &&
            element.getAttribute('data-feature-placement') === id);
        if (phase === 'prerender' || parent.mode === 'client' && phase === 'browser') {
          if (existing.length) throw new Error('duplicate placement root');
          root = document.createElement('div');
          root.setAttribute('data-feature-placement', id);
          markers[0].before(root);
        } else {
          if (existing.length !== 1) throw new Error('missing placement root');
          root = existing[0];
        }
      }
      roots.set(id, { root, slots: new Set(placement.slots ?? []), mode: placement.mode });
      if (phase === 'prerender' && placement.mode === 'client') continue;
      const operation = phase === 'prerender' || placement.mode === 'client' ? 'render' : 'hydrate';
      const result = await host[operation](id, placement.entry, root, placement.context);
      if (!result.ok || !root.isConnected) throw new Error('feature lifecycle failed');
      const markers = owned(root, 'template[data-feature-slot]');
      if (markers.length !== (placement.slots ?? []).length) throw new Error('unexpected slot marker');
      for (const slot of placement.slots ?? []) {
        if (markers.filter(
          element => element.getAttribute('data-feature-slot') === slot).length !== 1) {
          throw new Error('missing or duplicate slot marker');
        }
      }
    } catch (error) {
      if (phase === 'prerender') throw error;
      failed.add(id);
    }
  }
  return { failed: Array.from(failed) };
}
