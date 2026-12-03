import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  useAuth: vi.fn(),
  api: { website: { pages: vi.fn() }, contentEngine: { pageSelections: vi.fn(), savePageSelections: vi.fn() } },
}));

vi.mock("@/api", () => ({ api: mocks.api }));
vi.mock("@/app/auth", () => ({ useAuth: mocks.useAuth }));
vi.mock("@/domains/media/MediaPickerDialog", () => ({ MediaPickerDialog: () => null }));

import { PageSelectionsWorkspace } from "../../../../../../frontend/admin/src/pages/content/components/model-content/PageSelectionsWorkspace";
import type { ModelContentWorkspace, WebsitePage } from "@/types";

const page: WebsitePage = {
  id: "22222222-2222-4222-8222-222222222222",
  name: "Главная",
  latest_snapshot_id: "33333333-3333-4333-8333-333333333333",
  latest_snapshot_state: "ready",
  lifecycle_state: "active",
  created_at: "2026-11-28T00:00:00Z",
  updated_at: "2026-11-28T00:00:00Z",
};
const workspace: ModelContentWorkspace = {
  snapshot: { id: "", page_id: "" },
  locale: "ru",
  modelRevision: 1,
  modelDigest: "a".repeat(64),
  dataModel: { formatVersion: 1, entities: [{ id: "entity", key: "products", name: "Товары", cardinality: "many", fields: [] }], positions: {} },
  revision: 7,
  publishedRevision: 4,
  records: [],
  selections: [],
  placements: [],
};
const pageSelection = {
  pageId: page.id,
  pageSnapshotId: page.latest_snapshot_id,
  locale: "ru",
  pageRevision: 2,
  pageDigest: "b".repeat(64),
  revision: 7,
  selectionRevision: 2,
  selections: [{ placementId: "retired-placement", inputKey: "products", mode: "all" as const, recordIds: [] }],
  orphanedSelections: [{ placementId: "retired-placement", inputKey: "products", mode: "all" as const, recordIds: [] }],
  placements: [],
};

function render(level: 1 | 2) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["website", "pages", "content-selections"], [page]);
  client.setQueryData(["content", "page-selections", page.id, "ru", 1], pageSelection);
  mocks.useAuth.mockReturnValue({ principal: { group_access: { content: level } } });
  return renderToStaticMarkup(createElement(QueryClientProvider, { client }, createElement(MemoryRouter, null, createElement(PageSelectionsWorkspace, { workspace }))));
}

describe("page selection workspace", () => {
  beforeEach(() => {
    mocks.api.website.pages.mockResolvedValue({ items: [page] });
    mocks.api.contentEngine.pageSelections.mockResolvedValue(pageSelection);
  });

  it("selects the page by stable page ID and warns about preserved orphan selections", () => {
    const html = render(2);
    expect(html).toContain('aria-label="Страница для выбора записей"');
    expect(html).toContain(page.id);
    expect(html).toContain("сохранённых выборов относятся к placements или входам");
    expect(html).toContain("Сохранить выборы страницы");
  });

  it("hides the mutation action for read-only Content access", () => {
    expect(render(1)).not.toContain("Сохранить выборы страницы");
  });
});
