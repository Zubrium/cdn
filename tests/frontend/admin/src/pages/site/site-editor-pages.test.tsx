import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import FeatureTreePage from "../../../../../../frontend/admin/src/pages/site/FeatureTreePage";
import type { FeaturePageConfig, WebsitePage, WebsiteSnapshot } from "@/types";

vi.mock("@/app/auth", () => ({ useAuth: () => ({ principal: null }) }));

const page: WebsitePage = {
  id: "page-1", name: "Главная", template_enabled: true, revision: 1,
  lifecycle_state: "active", latest_snapshot_id: "snapshot-1", latest_snapshot_state: "ready",
  created_at: "2026-12-16T00:00:00Z",
};
const snapshot: WebsiteSnapshot = {
  id: "snapshot-1", page_id: page.id, name: "Главная", sequence: 1, revision: 1, feature_pins: {}, state: "ready",
};
const config: FeaturePageConfig = {
  format_version: 4, page: { id: page.id, name: page.name },
  tree: { placements: [{
    id: "root", parent_id: "", slot: "", feature: { key: "document", version: "1.0.0", digest: "a".repeat(64) },
    mode: "prerender", arguments: {}, bindings: {},
    policy: { insert_slots: [], argument_paths: [], binding_paths: [] },
  }] },
};
function renderPage(state: WebsitePage) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["site", "feature-tree-page", page.id], state);
  client.setQueryData(["site", "feature-tree-page", page.id, page.latest_snapshot_id], {
    snapshot, config, metadata: { formatVersion: 1, siteName: "Site" },
  });
  client.setQueryData(["site", "feature-builds"], { items: [] });
  const router = createMemoryRouter([{ path: "/site/pages/:pageId", element: <FeatureTreePage /> }],
    { initialEntries: ["/site/pages/page-1"] });
  return renderToStaticMarkup(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>);
}
describe("feature tree page", () => {
  it("renders template enablement, SEO and the pinned document", () => {
    const markup = renderPage(page);
    expect(markup).toContain("Дерево страницы");
    expect(markup).toContain("Разрешить наследование этой страницы");
    expect(markup).toContain("SEO страницы");
    expect(markup).toContain("document");
    expect(markup).toContain('href="/site/pages/page-1/design"');
  });
  it("shows a failure when the latest snapshot failed", () => {
    const markup = renderPage({ ...page, latest_snapshot_state: "failed" });
    expect(markup).toContain('role="alert"');
    expect(markup).not.toContain("Создать снапшот");
  });
});
