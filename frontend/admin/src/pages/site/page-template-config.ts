import type { SiteDocumentShell, SiteMetadata, WebsitePageTemplateConfiguration } from "@/types";
import { emptyPageCustomFields } from "@/domains/site/page-custom-fields";

export function createBlankPageTemplateConfiguration(pageName: string, documentShell: SiteDocumentShell): WebsitePageTemplateConfiguration {
  const cleanName = pageName.trim();
  const metadata: SiteMetadata = { formatVersion: 1, siteName: cleanName, pages: {} };
  return {
    schema_version: 3,
    payload: {
      config: { format_version: 3, pages: [{ id: "template-page", name: cleanName, placements: [] }] },
      metadata,
    },
    feature_pins: {},
    custom_fields: emptyPageCustomFields(),
    document_shell: JSON.parse(JSON.stringify(documentShell)) as SiteDocumentShell,
  };
}
