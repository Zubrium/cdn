import { expect, it } from "vitest";
import { effectiveBaseValue, effectiveFeatureValue, featureOwnedDesign } from "../../../../../../frontend/admin/src/domains/design-system/types";
import type { BaseToken, SnapshotFeatureToken, StructuredDesignSystem } from "../../../../../../frontend/admin/src/domains/design-system/types";

it("displays the same largest matching inherited breakpoint as runtime CSS", () => {
  const base: BaseToken = { id: "base", name: "Gap", groupId: "g", kind: "length", value: { number: 4, unit: "px" } };
  const feature: SnapshotFeatureToken = { featureKey: "hero", featureName: "Hero", definition: { key: "gap", label: "Gap", group: "Layout", kind: "length", default: { number: 2, unit: "px" } } };
  const theme: StructuredDesignSystem = { formatVersion: 2, groups: [], baseTokens: [base], fonts: [], featureValues: {}, breakpoints: [
    { id: "wide", name: "Wide", minWidthPx: 1200, baseValues: {}, featureValues: {} },
    { id: "medium", name: "Medium", minWidthPx: 700, baseValues: { base: { number: 12, unit: "px" } }, featureValues: { "hero/gap": { baseTokenId: "base" } } },
  ] };
  expect(effectiveBaseValue(theme, base, "wide")).toEqual({ number: 12, unit: "px" });
  expect(effectiveFeatureValue(theme, feature, "wide")).toEqual({ baseTokenId: "base" });
  expect(effectiveBaseValue(theme, base, "")).toEqual(base.value);
  expect(effectiveFeatureValue(theme, feature, "")).toEqual(feature.definition.default);
});

it("materializes legacy feature links and responsive values into feature-owned tokens", () => {
  const legacy: StructuredDesignSystem = {
    formatVersion: 2,
    groups: [{ id: "old-group", name: "Colors" }],
    baseTokens: [
      { id: "surface", name: "Surface", groupId: "old-group", kind: "color", value: { color: { hex: "#112233", opacity: 100 } } },
    ],
    fonts: [{ family: "Brand", mediaId: "font-id", weight: "400", style: "normal" }],
    brandLogoMediaId: "logo-id",
    featureValues: {
      "card/surface-light": { baseTokenId: "surface" },
      "card/surface-dark": { color: { hex: "#101010", opacity: 90 } },
      "removed/obsolete": { color: { hex: "#ffffff", opacity: 100 } },
    },
    breakpoints: [
      { id: "narrow", name: "Narrow", minWidthPx: 480, baseValues: { surface: { color: { hex: "#223344", opacity: 100 } } }, featureValues: {} },
      { id: "wide", name: "Wide", minWidthPx: 960, baseValues: {}, featureValues: { "card/surface-light": { baseTokenId: "surface" }, "card/surface-dark": { color: { hex: "#202020", opacity: 80 } } } },
    ],
  };
  const tokens: SnapshotFeatureToken[] = [
    { featureKey: "card", featureName: "Card", definition: { key: "surface-light", label: "Light surface", group: "Theme", kind: "color", default: { color: { hex: "#ffffff", opacity: 100 } } } },
    { featureKey: "card", featureName: "Card", definition: { key: "surface-dark", label: "Dark surface", group: "Theme", kind: "color", default: { color: { hex: "#000000", opacity: 100 } } } },
  ];
  const original = JSON.parse(JSON.stringify(legacy)) as StructuredDesignSystem;

  expect(featureOwnedDesign(legacy, tokens)).toEqual({
    formatVersion: 2,
    groups: [],
    baseTokens: [],
    fonts: legacy.fonts,
    brandLogoMediaId: "logo-id",
    featureValues: {
      "card/surface-light": { color: { hex: "#112233", opacity: 100 } },
      "card/surface-dark": { color: { hex: "#101010", opacity: 90 } },
    },
    breakpoints: [
      { id: "narrow", name: "Narrow", minWidthPx: 480, baseValues: {}, featureValues: { "card/surface-light": { color: { hex: "#223344", opacity: 100 } } } },
      { id: "wide", name: "Wide", minWidthPx: 960, baseValues: {}, featureValues: { "card/surface-light": { color: { hex: "#223344", opacity: 100 } }, "card/surface-dark": { color: { hex: "#202020", opacity: 80 } } } },
    ],
  });
  expect(legacy).toEqual(original);
});

it("does not alter already feature-owned design values", () => {
  const theme: StructuredDesignSystem = {
    formatVersion: 2,
    groups: [], baseTokens: [], fonts: [], featureValues: { "hero/space": { number: 8, unit: "px" } }, breakpoints: [],
  };
  const tokens: SnapshotFeatureToken[] = [{ featureKey: "hero", featureName: "Hero", definition: { key: "space", label: "Space", group: "Layout", kind: "length", default: { number: 2, unit: "px" } } }];
  expect(featureOwnedDesign(theme, tokens)).toEqual(theme);
});
