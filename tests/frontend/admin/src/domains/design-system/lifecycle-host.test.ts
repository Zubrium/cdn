import { describe, expect, it } from "vitest";
import { createFeatureHost } from "../../../../../../engines/website/features/runtime/runtime.mjs";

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
});
