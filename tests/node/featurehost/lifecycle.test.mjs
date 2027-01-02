import { test } from "node:test";
import assert from "node:assert/strict";
import { createFeatureHost } from "../../../pkg/featurehost/runtime.mjs";

test("disposal waits for an aborted render", async () => {
  let release;
  const calls = [];
  const pending = new Promise((resolve) => { release = resolve; });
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
  assert.ok(!calls.includes("dispose"));
  release();
  await rendering;
  await disposing;
  assert.deepEqual(calls, ["render", "rendered", "dispose"]);
});

test("media variants are scoped to the current placement", async () => {
  const observed = [];
  const feature = {
    render: (_root, context) => {
      observed.push([
        context.media.variant(context.arguments.cover, "card"),
        context.media.variant(context.arguments.cover, "missing"),
        context.media.variant("/other/cover.jpg", "card"),
      ]);
    },
    hydrate: async () => {}, update: async () => {}, dispose: async () => {},
  };
  const host = createFeatureHost(async () => feature);
  for (const id of ["one", "two"]) {
    await host.render(id, "entry", {}, {
      placementId: id, arguments: { cover: "/primary.webp" },
      media: { "/primary.webp": { card: "/" + id + ".webp" } },
    });
  }
  assert.deepEqual(observed, [["/one.webp", undefined, undefined], ["/two.webp", undefined, undefined]]);
});

test("only declared library exports are available", async () => {
  const button = () => "button";
  const feature = {
    render: async (_root, context) => {
      const library = await context.libraries.load("button");
      assert.deepEqual(Object.keys(library), ["makeButton"]);
      assert.equal(library.makeButton(), "button");
      await assert.rejects(context.libraries.load("other"), /undeclared library/);
      assert.equal(await context.libraries.load("button"), library);
    },
    hydrate: async () => {}, update: async () => {}, dispose: async () => {},
  };
  const host = createFeatureHost(async (entry) => entry === "feature" ? feature : { makeButton: button, privateHelper: () => {} });
  const result = await host.render("article", "feature", {}, {
    placementId: "article", libraryModules: { button: { entry: "button-module", exports: ["makeButton"] } },
  });
  assert.equal(result.ok, true);
});
