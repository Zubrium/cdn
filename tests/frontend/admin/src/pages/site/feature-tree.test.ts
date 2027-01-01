import { describe, expect, it } from "vitest";
import type { FeatureBuild, FeaturePageConfig } from "../../../../../../frontend/admin/src/types";
import { inheritedFeaturePage, insertTreePlacement, moveTreePlacement, rebaseFeaturePage, resetTreeOverride, setTreeOverride, treePlacement } from "../../../../../../frontend/admin/src/pages/site/feature-tree";

const build = (key: string, document: boolean, slots: Array<{ id: string; accepts: string[]; min: number; max: number }>): FeatureBuild => ({
  key, version: "1.0.0", digest: "a".repeat(64),
  manifest: { composition: { ui: true, document, modes: ["prerender"], slots, exports: [] } },
} as unknown as FeatureBuild);
const doc = build("document", true, [{ id: "body", accepts: ["card"], min: 0, max: 5 }]);
const card = build("card", false, []);
function parent(): FeaturePageConfig {
  const root = treePlacement(doc, "", "", "root");
  root.policy.insert_slots = ["body"];
  const first = treePlacement(card, "root", "body", "first");
  first.arguments = { title: "Original" };
  first.policy.argument_paths = ["/title"];
  return { format_version: 4, page: { id: "parent", name: "Parent" }, tree: { placements: [root, first] } };
}

describe("feature tree edits", () => {
  it("pins and overrides only allowed paths, then resets from the parent", () => {
    const base = parent();
    const child = inheritedFeaturePage("Child", base, "snapshot", 1);
    const changed = setTreeOverride(child, "first", "arguments", "/title", "New");
    expect(changed.tree.placements[1]?.arguments.title).toBe("New");
    expect(base.tree.placements[1]?.arguments.title).toBe("Original");
    expect(() => setTreeOverride(child, "first", "arguments", "/other", "x")).toThrow();
    expect(resetTreeOverride(changed, base, "first", "arguments", "/title").tree).toEqual(base.tree);
  });

  it("rebases allowed inserts and rejects changed protected slots", () => {
    const base = parent();
    const child = inheritedFeaturePage("Child", base, "snapshot", 1);
    child.page.id = "child";
    const inserted = insertTreePlacement(child, treePlacement(card, "root", "body", "local"), "first");
    const rebased = rebaseFeaturePage(inserted, base, "new-snapshot", 2, [doc, card]);
    expect(rebased.tree.placements.map((item) => item.id)).toEqual(["root", "local", "first"]);
    expect(rebased.inheritance?.parent.revision).toBe(2);
    base.tree.placements[0]!.policy.insert_slots = [];
    expect(() => rebaseFeaturePage(inserted, base, "new-snapshot", 2, [doc, card])).toThrow();
  });

  it("reorders independent siblings without changing their identities", () => {
    const base = parent();
    base.tree.placements.push(treePlacement(card, "root", "body", "second"));
    expect(moveTreePlacement(base, "second", -1).tree.placements.map((item) => item.id)).toEqual(["root", "second", "first"]);
    expect(base.tree.placements.map((item) => item.id)).toEqual(["root", "first", "second"]);
  });
});
