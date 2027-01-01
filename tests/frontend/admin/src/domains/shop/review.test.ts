import { describe, expect, it } from "vitest";
import { reviewChanges } from "@/domains/shop/review";
import type { FeaturePageConfig } from "@/types";

const page = (): FeaturePageConfig => ({
  format_version: 4, page: { id: "page", name: "Page" },
  tree: { placements: [{ id: "root", parent_id: "", slot: "", mode: "prerender",
    feature: { key: "document", version: "1.0.0", digest: "a" },
    arguments: { title: "Old" }, bindings: {}, policy: { insert_slots: [], argument_paths: [], binding_paths: [] } }] },
  dependency_lock: [{ key: "button", version: "1.0.0", digest: "a", api_version: "v1" }],
});

describe("Shop review", () => {
  it("reports feature, slot, argument, binding and library changes", () => {
    const before = page();
    const after = structuredClone(before);
    const placement = after.tree.placements[0]!;
    placement.feature.version = "1.1.0";
    placement.slot = "content";
    placement.arguments.title = "New";
    placement.bindings.items = { entityId: "entity" };
    after.dependency_lock![0]!.version = "1.2.0";
    const diff = reviewChanges(before, after).join("\n");
    for (const field of ["feature", "slot", "arguments", "bindings", "Библиотека button"]) expect(diff).toContain(field);
  });
  it("reports removed locks and reordered placements", () => {
    const before = page();
    const after = structuredClone(before);
    after.dependency_lock = [];
    after.tree.placements.push({ ...after.tree.placements[0]!, id: "child" });
    expect(reviewChanges(before, after).join("\n")).toContain("Удалена библиотека button");
    expect(reviewChanges(before, after).join("\n")).toContain("Изменён порядок");
  });
});
