import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../../../../../frontend/admin/src/components/ui/tooltip";

const mocks = vi.hoisted(() => ({ useAuth: vi.fn(), syntheticDataMode: false }));

vi.mock("@/app/auth", () => ({ useAuth: mocks.useAuth }));
vi.mock("@/api", () => ({
  getSyntheticDataMode: () => mocks.syntheticDataMode,
  subscribeSyntheticDataMode: () => () => undefined,
}));
vi.mock("@/components/common/theme-toggle", () => ({ ThemeToggle: () => null }));

import { AppShell } from "../../../../../../frontend/admin/src/app/layouts/AppShell";

function renderShell(principal: unknown, initialEntry = "/") {
  mocks.useAuth.mockReturnValue({ principal, logout: vi.fn() });
  const queryClient = new QueryClient();
  return renderToStaticMarkup(createElement(QueryClientProvider, { client: queryClient },
    createElement(TooltipProvider, { delayDuration: 250 },
      createElement(MemoryRouter, { initialEntries: [initialEntry] }, createElement(AppShell)))));
}

describe("admin navigation permissions", () => {
  beforeEach(() => {
    mocks.useAuth.mockReset();
    mocks.syntheticDataMode = false;
  });

  it("shows read-only runtime settings to a user with feature group read access", () => {
    const rendered = renderShell({ group_access: { features: 1 }, can_manage_administrators: false });

    expect(rendered).toContain("Настройки");
    expect(rendered).toContain('href="/site/templates"');
    expect(rendered).not.toContain("Доступы");
    expect(rendered).not.toContain("Дерево снапшотов");
  });

  it("places page templates beside the page editor in the management group", () => {
    const rendered = renderShell({ group_access: { features: 2 }, can_manage_administrators: false });

    expect(rendered).toContain('aria-label="Управление"');
    expect(rendered).toContain('href="/site/pages"');
    expect(rendered).toContain('href="/site/templates"');
    expect(rendered.indexOf('href="/site/pages"')).toBeLessThan(rendered.indexOf('href="/site/templates"'));
  });

  it("does not carry stale snapshot context from the standalone template library into the page editor", () => {
    const rendered = renderShell(
      { group_access: { features: 2 }, can_manage_administrators: false },
      "/site/templates?snapshot=stale&page_id=page-1",
    );

    expect(rendered).toContain('href="/site/templates"');
    expect(rendered).toContain('href="/site/pages"');
    expect(rendered).not.toContain('href="/site/pages?snapshot=stale');
    expect(rendered).not.toContain('href="/site/pages?page_id=page-1');
  });

  it("shows only the Forms area granted by each independent group", () => {
    const schemaReader = renderShell({ group_access: { forms_schemas: 1 }, can_manage_administrators: false });
    expect(schemaReader).toContain("Схемы");
    expect(schemaReader).not.toContain("Заявки");

    const submissionReader = renderShell({ group_access: { forms_submissions: 1 }, can_manage_administrators: false });
    expect(submissionReader).not.toContain("Схемы");
    expect(submissionReader).toContain("Заявки");
  });

  it("places the system-wide data model beside Content Editor for site managers", () => {
    const rendered = renderShell({ group_access: { content: 1, features: 2 }, can_manage_administrators: false });

    expect(rendered).toContain('aria-label="Контент"');
    expect(rendered).toContain('href="/content"');
    expect(rendered).toContain('href="/content/data-model"');
    expect(rendered).toContain("Модель данных");
  });

  it("keeps the data model entry behind site schema write access", () => {
    const rendered = renderShell({ group_access: { content: 1, features: 1 }, can_manage_administrators: false });

    expect(rendered).toContain('href="/content"');
    expect(rendered).not.toContain('href="/content/data-model"');
  });

  it("clearly marks synthetic engine fixtures and their non-persistent writes", () => {
    mocks.syntheticDataMode = true;
    const rendered = renderShell({ group_access: { features: 1 }, can_manage_administrators: false });

    expect(rendered).toContain('role="status"');
    expect(rendered).toContain("Данные сайта, контента и форм демонстрационные; изменения не сохраняются.");
    expect(rendered).toContain("pl-16");
  });

  it("keeps the mobile menu trigger labelled", () => {
    const rendered = renderShell({ group_access: { features: 1 }, can_manage_administrators: false });

    expect(rendered).toContain('aria-label="Открыть меню"');
  });
});
