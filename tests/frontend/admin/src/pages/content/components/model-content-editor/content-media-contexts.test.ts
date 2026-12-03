import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ModelContentWorkspace, WebsitePage } from "@/types";

const mocks = vi.hoisted(() => ({
  pages: vi.fn(),
  pageSelections: vi.fn(),
}));

vi.mock("@/api", () => ({
  api: {
    website: { pages: mocks.pages },
    contentEngine: { pageSelections: mocks.pageSelections },
  },
}));

import { loadContentMediaPageContexts } from "../../../../../../../../frontend/admin/src/pages/content/components/model-content-editor/content-media-contexts";

function workspace(dataModel: ModelContentWorkspace["dataModel"] = { formatVersion: 1, entities: [], positions: {} }): ModelContentWorkspace {
  return {
    snapshot: { id: "", page_id: "" }, pageSnapshotId: "", pageId: "", locale: "en-US",
    localeCatalogRevision: 1, modelRevision: 1, modelDigest: "digest", pageRevision: 0, pageDigest: "",
    dataModel, revision: 1, selectionRevision: 0, publishedRevision: 0, records: [], selections: [], placements: [],
  };
}

describe("loadContentMediaPageContexts", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.pages.mockResolvedValue({ items: [
      { id: "page-active", name: "Active", lifecycle_state: "active", latest_snapshot_id: "snapshot-active", latest_snapshot_state: "ready" },
      { id: "page-building", name: "Building", lifecycle_state: "active", latest_snapshot_id: "snapshot-building", latest_snapshot_state: "provisioning" },
      { id: "page-retired", name: "Retired", lifecycle_state: "retired", latest_snapshot_id: "snapshot-retired", latest_snapshot_state: "ready" },
    ] satisfies Partial<WebsitePage>[], next_cursor: null });
    mocks.pageSelections.mockResolvedValue({ pageId: "page-active", pageSnapshotId: "snapshot-active", placements: [{ id: "placement-1" }] });
  });

  it("loads trusted media contexts only for active ready pages", async () => {
    const signal = new AbortController().signal;
    const result = await loadContentMediaPageContexts(workspace(), signal);

    expect(mocks.pages).toHaveBeenCalledWith(undefined, 100, signal);
    expect(mocks.pageSelections).toHaveBeenCalledTimes(1);
    expect(mocks.pageSelections).toHaveBeenCalledWith("page-active", "en-US", workspace(), signal);
    expect(result).toEqual([{ snapshotId: "snapshot-active", placements: [{ id: "placement-1" }] }]);
  });

  it("fails closed if a page changes between enumeration and profile resolution", async () => {
    mocks.pageSelections.mockResolvedValue({ pageId: "page-active", pageSnapshotId: "new-snapshot", placements: [] });

    await expect(loadContentMediaPageContexts(workspace(), new AbortController().signal))
      .rejects.toThrow("Изменилась структура страницы");
  });

  it("does not enumerate pages when no data model can contain media fields", async () => {
    await expect(loadContentMediaPageContexts(workspace(null), new AbortController().signal)).resolves.toEqual([]);
    expect(mocks.pages).not.toHaveBeenCalled();
  });
});
