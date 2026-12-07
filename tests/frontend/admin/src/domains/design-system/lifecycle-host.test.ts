import { describe, expect, it, vi } from "vitest";
import { createFeatureHost } from "../../../../../../pkg/featurehost/runtime.mjs";

describe("feature lifecycle host", () => {
  it("waits for an aborted operation before disposing its root", async () => {
    let release!: () => void;
    const calls: string[] = [];
    const pending = new Promise<void>((resolve) => { release = resolve; });
    const feature = {
      render: async () => { calls.push("render"); await pending; calls.push("rendered"); },
      hydrate: async () => {}, update: async () => {},
      dispose: async () => { calls.push("dispose"); },
    };
    const host = createFeatureHost(async () => feature, {
      timeout: 100, packages: { feature: { kind: "placement", entry: "entry", dependencies: [] } },
    });
    const rendering = host.render("p", "feature", {}, { placementId: "p" });
    await Promise.resolve();
    const disposing = host.dispose("p");
    await Promise.resolve();
    expect(calls).not.toContain("dispose");
    release();
    await rendering;
    await disposing;
    expect(calls).toEqual(["render", "rendered", "dispose"]);
  });

  it("resolves only the current placement media variants", async () => {
    const observed: unknown[][] = [];
    const feature = {
      render: (_root: unknown, context: Record<string, any>) => {
        observed.push([
          context.media.variant(context.arguments.cover, "card"),
          context.media.variant(context.arguments.cover, "missing"),
          context.media.variant("/other-placement/cover.jpg", "card"),
          typeof context.media.variant,
        ]);
      },
      hydrate: async () => {}, update: async () => {}, dispose: async () => {},
    };
    const host = createFeatureHost(async () => feature, {
      packages: { feature: { kind: "placement", entry: "entry", dependencies: [] } },
    });
    await host.render("one", "feature", {}, {
      placementId: "one", arguments: { cover: "/catalog/media/primary.webp" },
      media: { "/catalog/media/primary.webp": { card: "/catalog/media/card.webp" } },
    });
    await host.render("two", "feature", {}, {
      placementId: "two", arguments: { cover: "/catalog/media/primary.webp" },
      media: { "/catalog/media/primary.webp": { card: "/catalog/media/other.webp" } },
    });
    expect(observed).toEqual([
      ["/catalog/media/card.webp", undefined, undefined, "function"],
      ["/catalog/media/other.webp", undefined, undefined, "function"],
    ]);
  });

  it("shares a declared UI-kit provider with two consumers and rejects undeclared exports", async () => {
    const calls: string[] = [];
    let providerInitializations = 0;
    const uiKit = {
      createProvider: () => {
        providerInitializations += 1;
        return {
          mountButton: (_call: { signal: AbortSignal }, label: string) => calls.push(`button:${label}`),
          hydrateButton: () => {},
        };
      },
    };
    const consumer = {
      render: (_root: unknown, _context: unknown, providers: Record<string, any>) => {
        providers["ui-kit"].mountButton("Shared action");
        expect(providers["ui-kit"].hydrateButton).toBeUndefined();
        expect(providers["ui-kit"].apiVersion).toBeUndefined();
      },
      hydrate: async () => {}, update: async () => {}, dispose: async () => {},
    };
    const modules: Record<string, unknown> = { "ui-entry": uiKit, "first-entry": consumer, "second-entry": consumer };
    const packages = {
      "ui-kit": { kind: "provider", entry: "ui-entry", apiVersion: "1.0.0", exports: ["mountButton", "hydrateButton"], dependencies: [], origins: [] },
      first: { kind: "placement", entry: "first-entry", dependencies: [{ featureKey: "ui-kit", range: "^1.0.0", apiVersion: "1.0.0", exports: ["mountButton"] }] },
      second: { kind: "placement", entry: "second-entry", dependencies: [{ featureKey: "ui-kit", range: "^1.0.0", apiVersion: "1.0.0", exports: ["mountButton"] }] },
    };
    const host = createFeatureHost(async (entry: string) => modules[entry], { packages });
    const first = await host.render("one", "first", {}, { placementId: "one" });
    const second = await host.render("two", "second", {}, { placementId: "two" });
    expect(first.ok).toBe(true);
    expect(second.ok).toBe(true);
    expect(providerInitializations).toBe(1);
    expect(calls).toEqual(["button:Shared action", "button:Shared action"]);
  });

  it("renders and hydrates both fixture placements through the real shared UI-kit package", async () => {
    const buttons: Array<{ type: string; textContent: string; dataset: Record<string, string>; listeners: Array<() => void> }> = [];
    vi.stubGlobal("document", {
      createElement: () => {
        const button = {
          type: "", textContent: "", dataset: {} as Record<string, string>, listeners: [] as Array<() => void>,
          addEventListener: (_event: string, callback: () => void) => button.listeners.push(callback),
        };
        buttons.push(button);
        return button;
      },
    });
    const uiKit = await import("../../../../../../tests/fixtures/feature-providers/ui-kit/src/provider.mjs");
    const primary = await import("../../../../../../tests/fixtures/feature-providers/primary-button/src/feature.mjs");
    const secondary = await import("../../../../../../tests/fixtures/feature-providers/secondary-button/src/feature.mjs");
    const modules: Record<string, unknown> = { "ui-kit": uiKit, primary, secondary };
    const dependency = { featureKey: "qa-ui-kit", range: "^1.0.0", apiVersion: "1.0.0", exports: ["mountButton", "hydrateButton"] };
    const host = createFeatureHost(async (entry: string) => modules[entry], {
      packages: {
        "qa-ui-kit": { kind: "provider", entry: "ui-kit", apiVersion: "1.0.0", exports: ["mountButton", "hydrateButton"], dependencies: [], origins: [] },
        "qa-primary-button": { kind: "placement", entry: "primary", dependencies: [dependency] },
        "qa-secondary-button": { kind: "placement", entry: "secondary", dependencies: [dependency] },
      },
    });
    const rootFor = () => ({
      children: [] as typeof buttons,
      dataset: {} as Record<string, string>,
      append(button: (typeof buttons)[number]) { this.children.push(button); },
      querySelector() { return this.children[0]; },
    });
    const primaryRoot = rootFor();
    const secondaryRoot = rootFor();
    await host.render("primary-placement", "qa-primary-button", primaryRoot, {
      placementId: "primary-placement", arguments: { label: "Primary" },
    });
    await host.render("secondary-placement", "qa-secondary-button", secondaryRoot, {
      placementId: "secondary-placement", arguments: { label: "Secondary" },
    });
    await host.hydrate("primary-placement", "qa-primary-button", primaryRoot, { placementId: "primary-placement" });
    await host.hydrate("secondary-placement", "qa-secondary-button", secondaryRoot, { placementId: "secondary-placement" });

    expect(primaryRoot.children[0]?.textContent).toBe("Primary");
    expect(secondaryRoot.children[0]?.textContent).toBe("Secondary");
    primaryRoot.children[0]?.listeners[0]?.();
    secondaryRoot.children[0]?.listeners[0]?.();
    expect(primaryRoot.dataset.activatedBy).toBe("primary-placement");
    expect(secondaryRoot.dataset.activatedBy).toBe("secondary-placement");
    await host.dispose("primary-placement");
    await host.dispose("secondary-placement");
    vi.unstubAllGlobals();
  });

  it("scopes public API provider requests to anonymous HTTPS origins", async () => {
    const fetchMock = vi.fn(async (_url: string, init: RequestInit) => {
      expect(init.credentials).toBe("omit");
      expect(init.redirect).toBe("error");
      return { json: async () => ({ ok: true }) };
    });
    vi.stubGlobal("fetch", fetchMock);
    const apiProvider = {
      createProvider: ({ publicFetch }: { publicFetch: (url: string, options: { signal: AbortSignal }) => Promise<any> }) => ({
        getJson: (call: { signal: AbortSignal }, url: string) => publicFetch(url, { signal: call.signal }).then((response) => response.json()),
      }),
    };
    const consumer = {
      render: async () => {},
      hydrate: (_root: unknown, context: Record<string, any>, providers: Record<string, any>) =>
        providers["public-api"].getJson(context.arguments.url),
      update: async () => {}, dispose: async () => {},
    };
    const modules: Record<string, unknown> = { "api-entry": apiProvider, "consumer-entry": consumer };
    const packages = {
      "public-api": { kind: "provider", entry: "api-entry", apiVersion: "1.0.0", exports: ["getJson"], dependencies: [], origins: ["https://api.example.test"] },
      catalog: { kind: "placement", entry: "consumer-entry", dependencies: [{ featureKey: "public-api", range: "^1.0.0", apiVersion: "1.0.0", exports: ["getJson"] }] },
    };
    const host = createFeatureHost(async (entry: string) => modules[entry], { packages });
    const result = await host.hydrate("catalog-placement", "catalog", {}, {
      placementId: "catalog-placement", arguments: { url: "https://api.example.test/v1/items" },
    });
    expect(result.ok).toBe(true);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0][0]).toBe("https://api.example.test/v1/items");

    const blocked = await host.hydrate("catalog-placement-2", "catalog", {}, {
      placementId: "catalog-placement-2", arguments: { url: "https://unlisted.example.test/v1/items" },
    });
    expect(blocked.ok).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });

  it("uses the fixture public API package from placement hydration without credentials", async () => {
    const fetchMock = vi.fn(async (_url: string, init: RequestInit) => {
      expect(init.credentials).toBe("omit");
      expect(init.redirect).toBe("error");
      return new Response(JSON.stringify([{ id: "one" }, { id: "two" }]), { headers: { "Content-Type": "application/json" } });
    });
    vi.stubGlobal("fetch", fetchMock);
    const provider = await import("../../../../../../tests/fixtures/feature-providers/public-api/src/provider.mjs");
    const consumer = await import("../../../../../../tests/fixtures/feature-providers/api-catalog/src/feature.mjs");
    const featuredConsumer = await import("../../../../../../tests/fixtures/feature-providers/api-featured-items/src/feature.mjs");
    let providerInitializations = 0;
    const host = createFeatureHost(async (entry: string) => {
      if (entry === "api") {
        return {
          createProvider: (context: Parameters<typeof provider.createProvider>[0]) => {
            providerInitializations += 1;
            return provider.createProvider(context);
          },
        };
      }
      return entry === "catalog" ? consumer : featuredConsumer;
    }, {
      packages: {
        "qa-public-api": { kind: "provider", entry: "api", apiVersion: "1.0.0", exports: ["getJSON"], dependencies: [], origins: ["https://api.example.test"] },
        "qa-api-catalog": { kind: "placement", entry: "catalog", dependencies: [{ featureKey: "qa-public-api", range: "^1.0.0", apiVersion: "1.0.0", exports: ["getJSON"] }] },
        "qa-api-featured-items": { kind: "placement", entry: "featured", dependencies: [{ featureKey: "qa-public-api", range: "^1.0.0", apiVersion: "1.0.0", exports: ["getJSON"] }] },
      },
    });
    const catalogRoot = { textContent: "" };
    const featuredRoot = { textContent: "" };
    await host.render("catalog-placement", "qa-api-catalog", catalogRoot, { placementId: "catalog-placement" });
    await host.render("featured-placement", "qa-api-featured-items", featuredRoot, { placementId: "featured-placement" });
    const [catalogHydration, featuredHydration] = await Promise.all([
      host.hydrate("catalog-placement", "qa-api-catalog", catalogRoot, {
      placementId: "catalog-placement", arguments: { endpoint: "https://api.example.test/v1/items" },
      }),
      host.hydrate("featured-placement", "qa-api-featured-items", featuredRoot, {
        placementId: "featured-placement", arguments: { endpoint: "https://api.example.test/v1/featured" },
      }),
    ]);
    expect(catalogHydration.ok).toBe(true);
    expect(featuredHydration.ok).toBe(true);
    expect(catalogRoot.textContent).toBe("2 items");
    expect(featuredRoot.textContent).toBe("2 featured items");
    expect(providerInitializations).toBe(1);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(fetchMock.mock.calls[0]?.[0]).toBe("https://api.example.test/v1/items");
    expect(fetchMock.mock.calls[1]?.[0]).toBe("https://api.example.test/v1/featured");
    vi.unstubAllGlobals();
  });

  it("forwards a placement AbortSignal to public API calls and aborts on disposal", async () => {
    let observedSignal!: AbortSignal;
    let requestStarted!: () => void;
    const started = new Promise<void>((resolve) => { requestStarted = resolve; });
    const fetchMock = vi.fn((_url: string, init: RequestInit) => new Promise((_resolve, reject) => {
      observedSignal = init.signal as AbortSignal;
      requestStarted();
      observedSignal.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")), { once: true });
    }));
    vi.stubGlobal("fetch", fetchMock);
    const apiProvider = {
      createProvider: ({ publicFetch }: { publicFetch: (url: string, options: { signal: AbortSignal }) => Promise<any> }) => ({
        getJson: (call: { signal: AbortSignal }, url: string) => publicFetch(url, { signal: call.signal }),
      }),
    };
    const consumer = {
      render: async () => {},
      hydrate: (_root: unknown, context: Record<string, any>, providers: Record<string, any>) =>
        providers["public-api"].getJson(context.arguments.url),
      update: async () => {}, dispose: async () => {},
    };
    const modules: Record<string, unknown> = { "api-entry": apiProvider, "consumer-entry": consumer };
    const packages = {
      "public-api": { kind: "provider", entry: "api-entry", apiVersion: "1.0.0", exports: ["getJson"], dependencies: [], origins: ["https://api.example.test"] },
      catalog: { kind: "placement", entry: "consumer-entry", dependencies: [{ featureKey: "public-api", range: "^1.0.0", apiVersion: "1.0.0", exports: ["getJson"] }] },
    };
    const host = createFeatureHost(async (entry: string) => modules[entry], { packages });
    const hydration = host.hydrate("catalog-placement", "catalog", {}, {
      placementId: "catalog-placement", arguments: { url: "https://api.example.test/v1/items" },
    });
    await started;
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const disposing = host.dispose("catalog-placement");
    await expect(hydration).resolves.toMatchObject({ ok: false });
    await disposing;
    expect(observedSignal.aborted).toBe(true);
    vi.unstubAllGlobals();
  });

  it("does not return a late provider result after its placement was disposed", async () => {
    let release!: (value: string) => void;
    let providerStarted!: () => void;
    const started = new Promise<void>((resolve) => { providerStarted = resolve; });
    const pending = new Promise<string>((resolve) => { release = resolve; });
    const provider = {
      createProvider: () => ({
        delayed: (_call: { signal: AbortSignal }) => {
          providerStarted();
          return pending;
        },
      }),
    };
    const consumer = {
      render: async () => {},
      hydrate: (_root: unknown, _context: unknown, providers: Record<string, any>) => providers.provider.delayed(),
      update: async () => {}, dispose: async () => {},
    };
    const host = createFeatureHost(async (entry: string) => entry === "provider" ? provider : consumer, {
      packages: {
        provider: { kind: "provider", entry: "provider", apiVersion: "1.0.0", exports: ["delayed"], dependencies: [], origins: [] },
        consumer: { kind: "placement", entry: "consumer", dependencies: [{ featureKey: "provider", range: "^1.0.0", apiVersion: "1.0.0", exports: ["delayed"] }] },
      },
    });
    const hydration = host.hydrate("placement", "consumer", {}, { placementId: "placement" });
    await started;
    await host.dispose("placement");
    await expect(hydration).resolves.toMatchObject({ ok: false });
    release("late result");
    await Promise.resolve();
  });
});
