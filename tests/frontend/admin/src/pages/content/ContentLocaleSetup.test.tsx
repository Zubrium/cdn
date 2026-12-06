import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  useAuth: vi.fn(),
  replaceLocaleConfig: vi.fn(),
}));

vi.mock("@/api", () => ({ api: { contentEngine: { replaceLocaleConfig: mocks.replaceLocaleConfig } } }));
vi.mock("@/app/auth", () => ({ useAuth: mocks.useAuth }));

import ContentLocaleSetup from "../../../../../../frontend/admin/src/pages/content/ContentLocaleSetup";

function renderSetup(contentLevel: 1 | 2) {
  mocks.useAuth.mockReturnValue({ principal: { group_access: { content: contentLevel } } });
  return renderToStaticMarkup(createElement(QueryClientProvider, { client: new QueryClient() }, createElement(ContentLocaleSetup, { onRetry: () => undefined })));
}

describe("Content locale setup", () => {
  beforeEach(() => {
    mocks.replaceLocaleConfig.mockReset();
  });

  it("asks a content manager to explicitly configure supported and default locales", () => {
    const html = renderSetup(2);

    expect(html).toContain("Настройка локалей контента");
    expect(html).toContain("Поддерживаемые локали");
    expect(html).toContain("Локаль по умолчанию");
    expect(html).toContain("Сохранить локали");
    expect(html).not.toContain('value="en-US"');
  });

  it("does not offer locale setup to a read-only content user", () => {
    const html = renderSetup(1);

    expect(html).toContain("требуется уровень записи");
    expect(html).not.toContain("Сохранить локали");
  });
});
