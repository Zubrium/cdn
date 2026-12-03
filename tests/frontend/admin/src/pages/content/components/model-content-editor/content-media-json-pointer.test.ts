import { describe, expect, it } from "vitest";
import { contentMediaRequirements } from "../../../../../../../../frontend/admin/src/pages/content/components/model-content-editor/useModelContentEditorModel";

describe("Content media JSON Pointer paths", () => {
  it("escapes a dataInput key before appending its already-encoded field path", () => {
    const result = contentMediaRequirements([{
      snapshotId: "snapshot-1",
      placements: [{
        id: "placement-1",
        inputs: [{
          inputKey: "hero/gallery~",
          kind: "record",
          fields: [{ inputPath: "/image~1source~0", fieldId: "field-1", type: "media", mediaAccept: "image" }],
        }],
      }],
    }] as unknown as Parameters<typeof contentMediaRequirements>[0]);

    expect(result.preparations["field-1"][0]?.fieldPath).toBe("/hero~1gallery~0/image~1source~0");
  });
});
