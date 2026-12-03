import type { SiteMetadata, SiteMetadataOverride } from "@/types";

const domainBoundKeys = new Set([
  "canonicaldomain", "canonicalorigin", "canonicalurl", "domain", "domains", "hostname",
  "host", "publicdomain", "publicorigin", "publicurl",
]);

function withoutDomainKeys<T extends Record<string, unknown>>(value: T): T {
  const clean = { ...value };
  for (const key of Object.keys(clean)) {
    const normalized = key.toLowerCase().replaceAll("_", "").replaceAll("-", "");
    if (domainBoundKeys.has(normalized)) delete clean[key];
  }
  return clean;
}

export function stripDomainMetadata(metadata: SiteMetadata): SiteMetadata {
  const clean = withoutDomainKeys(metadata as SiteMetadata & Record<string, unknown>) as SiteMetadata;
  if (metadata.pages) {
    clean.pages = Object.fromEntries(Object.entries(metadata.pages).map(([pageID, page]) => [
      pageID,
      withoutDomainKeys(page as SiteMetadataOverride & Record<string, unknown>) as SiteMetadataOverride,
    ]));
  }
  return clean;
}
