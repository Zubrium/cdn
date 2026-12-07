import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  api: { website: { documentShell: vi.fn(), saveDocumentShell: vi.fn() } },
  useAuth: vi.fn(),
  useConfirm: vi.fn(),
  useQuery: vi.fn(),
  useQueryClient: vi.fn(),
}));

vi.mock("@/api", () => ({ api: mocks.api, isApiError: () => false }));
vi.mock("@/app/auth", () => ({ useAuth: mocks.useAuth }));
vi.mock("@/components/common/confirm", () => ({ useConfirm: mocks.useConfirm }));
vi.mock("@tanstack/react-query", () => ({ useQuery: mocks.useQuery, useQueryClient: mocks.useQueryClient }));
vi.mock("@/components/common/page", () => ({
  ErrorState: () => null,
  LoadingPage: () => null,
  PageHeader: ({ title, description, actions }: { title: string; description: string; actions: React.ReactNode }) => createElement("header", null, createElement("h1", null, title), createElement("p", null, description), actions),
  useDocumentTitle: () => undefined,
  useUnsavedChangesGuard: () => ({ dialog: null }),
}));
vi.mock("@/domains/media/MediaPickerDialog", () => ({ MediaPickerDialog: () => null }));

import SiteDocumentShellPage from "../../../../../../frontend/admin/src/pages/site/SiteDocumentShellPage";

const state = {
  draft_revision: 4,
  draft_digest: "a".repeat(64),
  published_revision: 3,
  published_digest: "b".repeat(64),
  configuration: {
    format_version: 1 as const,
    head: [{ kind: "seo" as const }],
    body: [
      { kind: "element" as const, tag: "main", children: [{ kind: "main_placements" as const }] },
      { kind: "outside_placements" as const },
    ],
  },
  updated_at: "2026-12-07T10:00:00Z",
};

describe("system document shell editor", () => {
  beforeEach(() => {
    mocks.useAuth.mockReturnValue({ principal: { group_access: { features: 2 } } });
    mocks.useConfirm.mockReturnValue(vi.fn(async () => true));
    mocks.useQuery.mockReturnValue({ data: state, isLoading: false, error: null, refetch: vi.fn() });
    mocks.useQueryClient.mockReturnValue({ setQueryData: vi.fn() });
  });

  it("shows the global draft and system-owned SEO/runtime controls without snapshot binding", () => {
    const markup = renderToStaticMarkup(createElement(MemoryRouter, { initialEntries: ["/site/document-shell?snapshot=ignored"] },
      createElement(Routes, null, createElement(Route, { path: "/site/document-shell", element: createElement(SiteDocumentShellPage) })),
    ));

    expect(markup).toContain("Оболочка сайта");
    expect(markup).toContain("Черновик #4 · опубликовано #3");
    expect(markup).toContain("SEO страницы — системный блок");
    expect(markup).toContain("CSP, runtime и обязательные блоки управляются системой");
    expect(markup).toContain("Предпросмотр структуры");
    expect(markup).not.toContain("snapshot=ignored");
  });

  it("does not offer script source or arbitrary HTML editing controls", () => {
    const markup = renderToStaticMarkup(createElement(MemoryRouter, { initialEntries: ["/site/document-shell"] },
      createElement(Routes, null, createElement(Route, { path: "/site/document-shell", element: createElement(SiteDocumentShellPage) })),
    ));

    expect(markup).toContain("Script");
    expect(markup).not.toContain("dangerouslySetInnerHTML");
    expect(markup).not.toContain("Вставьте HTML");
  });
});
