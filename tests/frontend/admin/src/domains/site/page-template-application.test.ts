import { describe, expect, it, vi } from "vitest";
import { runPageTemplateApplications } from "../../../../../../frontend/admin/src/domains/site/page-template-application";

describe("page template bulk application", () => {
  it("records a per-page CAS failure and continues with later pages", async () => {
    const apply = vi.fn(async (target: { pageID: string }) => {
      if (target.pageID === "page-b") throw new Error("snapshot revision conflict");
      return { snapshotID: `child-${target.pageID}` };
    });
    const updates: string[] = [];

    const results = await runPageTemplateApplications(
      [{ pageID: "page-a" }, { pageID: "page-b" }, { pageID: "page-c" }],
      apply,
      (result) => updates.push(`${result.pageID}:${result.state}`),
    );

    expect(apply).toHaveBeenCalledTimes(3);
    expect(results).toEqual([
      { pageID: "page-a", state: "succeeded", result: { snapshotID: "child-page-a" } },
      { pageID: "page-b", state: "failed", error: "snapshot revision conflict" },
      { pageID: "page-c", state: "succeeded", result: { snapshotID: "child-page-c" } },
    ]);
    expect(updates).toEqual(["page-a:succeeded", "page-b:failed", "page-c:succeeded"]);
  });
});
