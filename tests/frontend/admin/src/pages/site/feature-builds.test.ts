import { describe, expect, it } from "vitest";
import type { FeatureBuild } from "@/types";
import { availablePlacementBuilds, compareSemVer, groupFeatureBuilds } from "../../../../../../frontend/admin/src/pages/site/feature-builds";

function build(key: string, version: string, createdAt = "2026-01-01T00:00:00.000Z"): FeatureBuild {
  return {
    id: `${key}@${version}`,
    featureId: key,
    key,
    name: key,
    version,
    schemaVersionId: `schema-${version}`,
    digest: `digest-${version}`,
    artifactSize: 100,
    manifest: {
      formatVersion: 2,
      kind: "placement",
      dependencies: [],
      key,
      name: key,
      version,
      engineApi: "1",
      slots: ["main"],
      arguments: { type: "object" },
      dataInputs: [],
    },
    createdAt,
  };
}

describe("feature build groups", () => {
  it("keeps provider libraries out of the page placement selector", () => {
    const placement = build("button", "1.0.0");
    const provider: FeatureBuild = {
      ...build("ui-kit", "1.0.0"),
      manifest: {
        formatVersion: 3,
        kind: "provider",
        apiVersion: "1.0.0",
        exports: ["mountButton"],
        dependencies: [],
        key: "ui-kit",
        name: "ui-kit",
        version: "1.0.0",
        engineApi: "website-runtime-api/v2",
        slots: [],
        arguments: {},
        dataInputs: [],
      },
    };

    expect(availablePlacementBuilds([provider, placement], new Map()).map((item) => item.key)).toEqual(["button"]);
  });

  it("sorts SemVer numerically and puts a stable release above prereleases", () => {
    expect(compareSemVer("1.10.0", "1.9.0")).toBeGreaterThan(0);
    expect(compareSemVer("2.0.0", "2.0.0-rc.1")).toBeGreaterThan(0);
    expect(compareSemVer("2.0.0-beta.10", "2.0.0-beta.2")).toBeGreaterThan(0);
  });

  it("shows one logical feature group with latest SemVer first", () => {
    const groups = groupFeatureBuilds([
      build("catalog", "1.9.0"),
      build("header", "1.0.0"),
      build("catalog", "1.10.0"),
      build("catalog", "2.0.0-rc.1"),
      build("catalog", "2.0.0"),
    ]);

    expect(groups.map((group) => group.key)).toEqual(["catalog", "header"]);
    expect(groups[0]?.versions.map((item) => item.version)).toEqual([
      "2.0.0",
      "2.0.0-rc.1",
      "1.10.0",
      "1.9.0",
    ]);
    expect(groups[0]?.latest.version).toBe("2.0.0");
  });

  it("uses the most recently registered build when SemVer precedence ties", () => {
    const groups = groupFeatureBuilds([
      build("catalog", "1.0.0+older", "2026-01-01T00:00:00.000Z"),
      build("catalog", "1.0.0+newer", "2026-01-02T00:00:00.000Z"),
    ]);

    expect(groups[0]?.latest.version).toBe("1.0.0+newer");
  });
});
