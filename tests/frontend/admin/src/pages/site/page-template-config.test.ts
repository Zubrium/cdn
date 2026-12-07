import { describe, expect, it } from "vitest";
import { createBlankPageTemplateConfiguration } from "../../../../../../frontend/admin/src/pages/site/page-template-config";

describe("page template configuration", () => {
  it("creates a blank page payload with an independent shell snapshot", () => {
    const shell = {
      format_version: 1 as const,
      head: [{ kind: "seo" as const }],
      body: [{ kind: "element" as const, tag: "main", children: [{ kind: "main_placements" as const }] }, { kind: "outside_placements" as const }],
    };
    const template = createBlankPageTemplateConfiguration("Starter page", shell);
    expect(template).toEqual({
      schema_version: 3,
      payload: {
        config: {
          format_version: 3,
          pages: [{ id: "template-page", name: "Starter page", placements: [] }],
        },
        metadata: { formatVersion: 1, siteName: "Starter page", pages: {} },
      },
      feature_pins: {},
      custom_fields: { schema: [], values: {} },
      document_shell: shell,
    });
    expect(template.document_shell).not.toBe(shell);
  });
});
