import { describe, expect, it } from "vitest";
import { createBlankPageTemplateConfiguration } from "../../../../../../frontend/admin/src/pages/site/page-template-config";

describe("page template configuration", () => {
  it("creates a blank page payload accepted by the strict Website snapshot contract", () => {
    expect(createBlankPageTemplateConfiguration("Starter page")).toEqual({
      schema_version: 2,
      payload: {
        config: {
          format_version: 3,
          pages: [{ id: "template-page", name: "Starter page", placements: [] }],
        },
        metadata: { formatVersion: 1, siteName: "Starter page", pages: {} },
      },
      feature_pins: {},
      custom_fields: { schema: [], values: {} },
    });
  });
});
