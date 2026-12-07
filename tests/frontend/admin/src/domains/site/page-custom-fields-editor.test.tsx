import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { PageCustomFieldsEditor } from "../../../../../../frontend/admin/src/pages/site/components/PageCustomFieldsEditor";

describe("page custom fields editor", () => {
  it("renders typed controls and keeps false/zero values visible", () => {
    const markup = renderToStaticMarkup(createElement(PageCustomFieldsEditor, {
      value: {
        schema: [
          { key: "title", label: "Заголовок", type: "text", required: true },
          { key: "rank", label: "Порядок", type: "number" },
          { key: "enabled", label: "Включено", type: "boolean" },
          { key: "theme", label: "Тема", type: "select", options: [{ value: "dark", label: "Тёмная" }] },
          { key: "link", label: "Ссылка", type: "url" },
        ],
        values: { title: "Акция", rank: 0, enabled: false, theme: "dark", link: "https://example.test/" },
      },
      onChange: () => undefined,
      idPrefix: "test-fields",
    }));

    expect(markup).toContain("Добавить поле");
    expect(markup).toContain("Короткий текст");
    expect(markup).toContain("Число");
    expect(markup).toContain("Да или нет");
    expect(markup).toContain('type="number"');
    expect(markup).toContain('type="url"');
    expect(markup).toContain("Варианты выбора");
    expect(markup).toContain('value="0"');
    expect(markup).toContain('checked=""');
    expect(markup).toContain("https://example.test/");
  });
});
