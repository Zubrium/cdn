import { describe, expect, it } from "vitest";
import { hasCompetingSiteDraftChange, parseSiteDraft, siteDraftKey, siteWorkspaceSaveAction } from "../../../../../../frontend/admin/src/pages/site/workspace-draft";
import { stripDomainMetadata } from "../../../../../../frontend/admin/src/domains/site/metadata";

describe("local site drafts", () => {
  it("allows saving the global data model before the first snapshot exists", () => {
    expect(siteWorkspaceSaveAction({ hasSnapshot: false, modelDirty: true, draftDirty: false })).toBe("model");
    expect(siteWorkspaceSaveAction({ hasSnapshot: false, modelDirty: false, draftDirty: true })).toBeNull();
    expect(siteWorkspaceSaveAction({ hasSnapshot: false, modelDirty: true, draftDirty: true })).toBeNull();
    expect(siteWorkspaceSaveAction({ hasSnapshot: true, modelDirty: true, draftDirty: false })).toBe("snapshot");
    expect(siteWorkspaceSaveAction({ hasSnapshot: true, modelDirty: false, draftDirty: false })).toBeNull();
  });

  it("isolates drafts by user and snapshot", () => {
    expect(siteDraftKey("a", "one")).not.toBe(siteDraftKey("a", "two"));
    expect(siteDraftKey("a", "one")).not.toBe(siteDraftKey("b", "one"));
  });
  it("removes legacy canonical domains from loaded site metadata", () => {
    const clean = stripDomainMetadata({
      formatVersion: 1,
      siteName: "Website",
      canonicalDomain: "https://old.example.test",
      pages: { home: { canonicalDomain: "https://old.example.test/home", siteName: "Home" } },
    } as never);

    expect(clean).toEqual({ formatVersion: 1, siteName: "Website", pages: { home: { siteName: "Home" } } });
  });
  it("rejects malformed or incompatible storage while preserving valid drafts", () => {
    const config = { formatVersion: 3, pages: [], routeTree: { id: "root", type: "site" } };
    expect(parseSiteDraft("{" )).toBeNull();
    expect(parseSiteDraft(JSON.stringify({ version: 2, baseline: config, config }))).toBeNull();
    expect(parseSiteDraft(JSON.stringify({ version: 1, baseline: config, config }))?.config).toEqual(config);
  });

  it("detects another tab changing or clearing this snapshot draft only", () => {
    const key = siteDraftKey("editor", "snapshot-a");
    const expected = "saved locally";
    expect(hasCompetingSiteDraftChange(key, key, expected, "changed in another tab")).toBe(true);
    expect(hasCompetingSiteDraftChange(key, key, expected, null)).toBe(true);
    expect(hasCompetingSiteDraftChange(siteDraftKey("editor", "snapshot-b"), key, expected, "other snapshot")).toBe(false);
    expect(hasCompetingSiteDraftChange(null, key, null, null)).toBe(false);
    expect(hasCompetingSiteDraftChange(key, key, expected, expected)).toBe(false);
  });
});
