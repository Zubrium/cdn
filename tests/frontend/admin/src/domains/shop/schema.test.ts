import { describe, expect, it } from "vitest";
import { parseShopList } from "@/domains/shop/schema";

describe("Shop API catalog", () => {
  it("accepts an empty catalog and an invalid release with no features", () => {
    expect(parseShopList("sources", { items: [] }).items).toEqual([]);
    const page = parseShopList("releases", { items: [{ id: 1, tag: "v1", prerelease: false, features: null, error: "manifest_invalid" }] });
    expect(page.items).toHaveLength(1);
  });
  it("rejects malformed or mismatched records", () => {
    expect(() => parseShopList("sources", { items: [{ id: "source" }] })).toThrow();
    expect(() => parseShopList("policies", { items: [{ key: "button", enabled: "yes" }] })).toThrow();
    expect(() => parseShopList("proposals", { items: [{ state: "review", plan: {} }] })).toThrow();
  });
});
