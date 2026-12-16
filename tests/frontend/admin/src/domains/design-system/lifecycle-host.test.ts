import { describe, expect, it } from "vitest";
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
    const host = createFeatureHost(async () => feature, { timeout: 100 });
    const rendering = host.render("p", "entry", {}, { placementId: "p" });
    await Promise.resolve();
    const disposing = host.dispose("p", "entry");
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
    const host = createFeatureHost(async () => feature);
    await host.render("one", "entry", {}, {
      placementId: "one", arguments: { cover: "/catalog/media/primary.webp" },
      media: { "/catalog/media/primary.webp": { card: "/catalog/media/card.webp" } },
    });
    await host.render("two", "entry", {}, {
      placementId: "two", arguments: { cover: "/catalog/media/primary.webp" },
      media: { "/catalog/media/primary.webp": { card: "/catalog/media/other.webp" } },
    });
    expect(observed).toEqual([
      ["/catalog/media/card.webp", undefined, undefined, "function"],
      ["/catalog/media/other.webp", undefined, undefined, "function"],
    ]);
  });

  it("loads only the pinned exports declared for the placement", async () => {
    const calls: string[] = [];
    const button = () => "button";
    const feature = {
      render: async (_root: unknown, context: Record<string, any>) => {
        const library = await context.libraries.load("button");
        expect(Object.keys(library)).toEqual(["makeButton"]);
        expect(library.makeButton()).toBe("button");
        await expect(context.libraries.load("other")).rejects.toThrow("undeclared library");
        expect(await context.libraries.load("button")).toBe(library);
      },
      hydrate: async () => {}, update: async () => {}, dispose: async () => {},
    };
    const host = createFeatureHost(async (entry: string) => {
      calls.push(entry);
      return entry === "feature" ? feature : { makeButton: button, privateHelper: () => {} };
    });
    const result = await host.render("article", "feature", {}, {
      placementId: "article", libraryModules: { button: { entry: "button-module", exports: ["makeButton"] } },
    });
    expect(result.ok).toBe(true);
    expect(calls).toEqual(["feature", "button-module"]);
  });
});
