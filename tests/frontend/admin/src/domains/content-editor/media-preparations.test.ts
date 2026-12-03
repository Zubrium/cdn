import { describe, expect, it } from "vitest";
import { currentMediaPreparations } from "../../../../../../frontend/admin/src/domains/content-editor/entry-form/media-preparations";

describe("media picker preparation contexts", () => {
  it("uses the latest contexts after they load while a picker is already open", () => {
    const oldContext = { snapshotId: "old-snapshot", placementId: "old-placement", schemaKind: "dataInputs" as const, fieldPath: "/old" };
    const currentContext = { snapshotId: "new-snapshot", placementId: "new-placement", schemaKind: "dataInputs" as const, fieldPath: "/articles/cover" };

    expect(currentMediaPreparations({ preparationFieldId: "cover-id", preparations: [oldContext] }, {
      "cover-id": [currentContext],
    })).toEqual([currentContext]);
  });

  it("does not fall back to stale contexts when a dynamic field has no current consumer", () => {
    const staleContext = { snapshotId: "old-snapshot", placementId: "old-placement", schemaKind: "dataInputs" as const, fieldPath: "/old" };

    expect(currentMediaPreparations({ preparationFieldId: "cover-id", preparations: [staleContext] }, {})).toEqual([]);
  });

  it("keeps explicit contexts for fields without a dynamic model-field binding", () => {
    const context = { featureKey: "feature", featureVersion: "1.0.0", schemaKind: "arguments" as const, fieldPath: "/cover" };

    expect(currentMediaPreparations({ preparations: [context] }, {})).toEqual([context]);
  });
});
