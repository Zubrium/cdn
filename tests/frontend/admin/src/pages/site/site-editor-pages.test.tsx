import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { FeatureBuild, SiteEditorDraft } from "@/types";

const mocks = vi.hoisted(() => ({
  api: {
    website: {
      featureBuilds: vi.fn(),
    },
  },
  useConfirm: vi.fn(),
  useSiteWorkspace: vi.fn(),
}));

vi.mock("@/api", () => ({ api: mocks.api }));
vi.mock("@/components/common/confirm", () => ({ useConfirm: mocks.useConfirm }));
vi.mock("@/domains/media/MediaPickerDialog", () => ({
  MediaPickerDialog: () => null,
}));
vi.mock("../../../../../../frontend/admin/src/pages/site/SiteWorkspace", () => ({ useSiteWorkspace: mocks.useSiteWorkspace }));

import PageDetailPage from "../../../../../../frontend/admin/src/pages/site/PageDetailPage";
import FeatureEditorPage from "../../../../../../frontend/admin/src/pages/site/FeatureEditorPage";

const snapshotQuery = "snapshot=snapshot-42";

const config: SiteEditorDraft = {
  formatVersion: 3,
  routeTree: { id: "site-home", type: "site", children: [] },
  pages: [
    {
      id: "home",
      name: "Главная",
      kind: "page",
      placements: [{
        id: "home-hero",
        build: { featureKey: "hero", version: "3.2.1" },
        slot: "main",
      }],
    },
  ],
};

const build: FeatureBuild = {
  id: "build-hero",
  featureId: "feature-hero",
  key: "hero",
  name: "Первый экран",
  version: "3.2.1",
  schemaVersionId: "schema-hero",
  digest: "sha256:hero",
  artifactSize: 1024,
  createdAt: "2026-11-15T09:00:00Z",
  manifest: {
    formatVersion: 3,
    key: "hero",
    name: "Первый экран",
    version: "3.2.1",
    engineApi: "2",
    slots: ["main", "hero"],
    composition: { ui: true, document: false, modes: ["prerender", "client"], slots: [], exports: [] },
    arguments: {},
    dataInputs: [],
  },
};

function renderWithProviders(element: React.ReactNode, path: string, queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false } },
})) {
  return renderToStaticMarkup(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>{element}</Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("deep-link pages workflow", () => {
  beforeEach(() => {
    mocks.api.website.featureBuilds.mockReset().mockResolvedValue({ items: [build] });
    mocks.useConfirm.mockReturnValue(vi.fn(async () => false));
    mocks.useSiteWorkspace.mockReturnValue({
      config,
      metadata: {},
      update: vi.fn(),
      updateMetadata: vi.fn(),
    });
  });

  it("renders a full page editor with snapshot-preserving feature and back links", () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    queryClient.setQueryData(["site", "feature-builds"], { items: [build] });
    mocks.useSiteWorkspace.mockReturnValue({
      config: {
        ...config,
        pages: config.pages.map((page) => ({
          ...page,
          placements: page.placements.map((placement) => ({ ...placement, slot: "hero" })),
        })),
      },
      metadata: {},
      update: vi.fn(),
      updateMetadata: vi.fn(),
    });

    const markup = renderWithProviders(
      <Route path="/site/pages/:pageId" element={<PageDetailPage />} />,
      `/site/pages/home?${snapshotQuery}`,
      queryClient,
    );

    expect(markup).toContain("Главная");
    expect(markup).toContain('maxLength="120"');
    expect(markup).toContain('href="/site/pages?snapshot=snapshot-42"');
    expect(markup).toContain('href="/site/pages/home/features/home-hero?snapshot=snapshot-42"');
    expect(markup).toMatch(/aria-current="page"[^>]*>Фичи</);
  });

  it("explains a missing page without leaking the requested internal ID", () => {
    const markup = renderWithProviders(
      <Route path="/site/pages/:pageId" element={<PageDetailPage />} />,
      "/site/pages/11111111-1111-4111-8111-111111111111?snapshot=snapshot-42",
    );

    expect(markup).toContain("Страница не найдена");
    expect(markup).toContain('href="/site/pages?snapshot=snapshot-42"');
    expect(markup).not.toContain("11111111-1111-4111-8111-111111111111");
  });

  it("opens a feature as a dedicated screen with a query-preserving back link", () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    queryClient.setQueryData(["site", "feature-builds"], { items: [build] });

    const markup = renderWithProviders(
      <Route path="/site/pages/:pageId/features/:placementId" element={<FeatureEditorPage />} />,
      `/site/pages/home/features/home-hero?${snapshotQuery}`,
      queryClient,
    );

    expect(markup).toContain("Первый экран");
    expect(markup).toContain("max-w-5xl");
    expect(markup).toContain("Версия 3.2.1");
    expect(markup).toContain("слот main");
    expect(markup).toContain('href="/site/pages/home?snapshot=snapshot-42"');
    expect(markup).not.toContain("home-hero");
  });
});
