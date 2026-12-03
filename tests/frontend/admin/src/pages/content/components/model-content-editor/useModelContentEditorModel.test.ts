import { describe, expect, it } from "vitest";
import type { ModelContentWorkspace } from "@/types";
import { contentMediaRequirements } from "../../../../../../../../frontend/admin/src/pages/content/components/model-content-editor/useModelContentEditorModel";

describe("contentMediaRequirements", () => {
  it("prepares every active placement on each page that uses a shared media field", () => {
    const pages = [
      {
        snapshotId: "snapshot-1",
        placements: [
          { id: "first", inputs: [{ inputKey: "products", kind: "record", fields: [{ inputPath: "/image", fieldId: "field-1", type: "media", mediaAccept: "raster-image" }] }] },
          { id: "second", inputs: [{ inputKey: "cover", kind: "scalar", fields: [{ inputPath: "value", fieldId: "field-1", type: "media", mediaAccept: "video" }] }] },
        ],
      },
      {
        snapshotId: "snapshot-2",
        placements: [
          { id: "third", inputs: [{ inputKey: "products", kind: "record", fields: [{ inputPath: "/image", fieldId: "field-1", type: "media", mediaAccept: "raster-image" }] }] },
        ],
      },
    ] as unknown as Parameters<typeof contentMediaRequirements>[0];
    expect(contentMediaRequirements(pages)).toEqual({
      preparations: { "field-1": [
        { snapshotId: "snapshot-1", placementId: "first", schemaKind: "dataInputs", fieldPath: "/products/image" },
        { snapshotId: "snapshot-1", placementId: "second", schemaKind: "dataInputs", fieldPath: "/cover" },
        { snapshotId: "snapshot-2", placementId: "third", schemaKind: "dataInputs", fieldPath: "/products/image" },
      ] },
      accepts: { "field-1": "none" },
    });
  });

  it("requires a file to satisfy every active consumer media type", () => {
    const pages = [{
      snapshotId: "snapshot-1",
      placements: [
        { id: "file-consumer", inputs: [{ inputKey: "asset", kind: "scalar", fields: [{ inputPath: "value", fieldId: "field-1", type: "media", mediaAccept: "file" }] }] },
        { id: "image-consumer", inputs: [{ inputKey: "hero", kind: "scalar", fields: [{ inputPath: "value", fieldId: "field-1", type: "media", mediaAccept: "image" }] }] },
      ],
    }] as unknown as Parameters<typeof contentMediaRequirements>[0];

    expect(contentMediaRequirements(pages).accepts["field-1"]).toBe("image");
  });
});
