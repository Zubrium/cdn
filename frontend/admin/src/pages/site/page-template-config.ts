import type { SiteMetadata, WebsitePageTemplateConfiguration } from "@/types";

export function createBlankPageTemplateConfiguration(pageName: string): WebsitePageTemplateConfiguration {
  const cleanName = pageName.trim();
  const metadata: SiteMetadata = { formatVersion: 1, siteName: cleanName, pages: {} };
  return {
    schema_version: 1,
    payload: {
      config: { format_version: 3, pages: [{ id: "template-page", name: cleanName, placements: [] }] },
      metadata,
    },
    feature_pins: {},
  };
}
