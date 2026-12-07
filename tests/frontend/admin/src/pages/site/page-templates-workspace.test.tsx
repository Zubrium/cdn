import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { WebsitePageTemplate } from "@/types";

const mocks = vi.hoisted(() => ({
  useAuth: vi.fn(),
  useConfirm: vi.fn(),
  api: { website: { pageTemplates: vi.fn(), pages: vi.fn() } },
}));

vi.mock("@/api", () => ({ api: mocks.api }));
vi.mock("@/app/auth", () => ({ useAuth: mocks.useAuth }));
vi.mock("@/components/common/confirm", () => ({ useConfirm: mocks.useConfirm }));

import PageTemplatesPage from "../../../../../../frontend/admin/src/pages/site/PageTemplatesPage";

const template: WebsitePageTemplate = {
  id: "template-1",
  name: "Информационная страница",
  description: "",
  revision: 1,
  digest: "sha256:test",
  configuration: {
    schema_version: 1,
    payload: {
      config: {
        format_version: 3,
        pages: [{ id: "template-page", name: "Страница", placements: [] }],
      },
      metadata: { formatVersion: 1, siteName: "Страница" },
    },
    feature_pins: {},
  },
  updated_at: "2026-12-07T00:00:00Z",
};

describe("page template workspace", () => {
  beforeEach(() => {
    mocks.useAuth.mockReturnValue({ principal: { group_access: { features: 2 } } });
    mocks.useConfirm.mockReturnValue(vi.fn(async () => true));
    mocks.api.website.pageTemplates.mockReset();
    mocks.api.website.pages.mockReset();
  });

  it("renders outside the snapshot workspace and creates a page without snapshot context", () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    queryClient.setQueryData(["site", "website-page-templates"], {
      pages: [{ items: [template], next_cursor: null }],
      pageParams: [null],
    });
    queryClient.setQueryData(["site", "website-pages"], {
      pages: [{ items: [], next_cursor: null }],
      pageParams: [null],
    });

    const markup = renderToStaticMarkup(createElement(QueryClientProvider, { client: queryClient },
      createElement(MemoryRouter, { initialEntries: ["/site/templates?snapshot=old&page_id=page-1"] },
        createElement(Routes, null,
          createElement(Route, { path: "/site/templates", element: createElement(PageTemplatesPage) }),
        ),
      ),
    ));

    expect(markup).toContain("Шаблоны страниц");
    expect(markup).toContain('href="/site/pages?create=1&amp;template_id=template-1"');
    expect(markup).not.toContain("snapshot=old");
    expect(markup).not.toContain("page_id=page-1");
  });
});
