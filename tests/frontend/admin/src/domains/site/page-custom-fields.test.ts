import { describe, expect, it } from "vitest";
import { emptyPageCustomFields, isPageCustomFields, pageCustomFieldsError } from "../../../../../../frontend/admin/src/domains/site/page-custom-fields";

describe("page custom fields", () => {
  it("accepts false, zero, empty optional values, and every supported type", () => {
    expect(isPageCustomFields({
      schema: [
        { key: "title", label: "Заголовок", type: "text", required: true },
        { key: "body", label: "Текст", type: "textarea" },
        { key: "rank", label: "Ранг", type: "number", required: true },
        { key: "enabled", label: "Включено", type: "boolean", required: true },
        { key: "theme", label: "Тема", type: "select", options: [{ value: "dark", label: "Тёмная" }] },
        { key: "link", label: "Ссылка", type: "url" },
      ],
      values: { title: "Акция", body: "", rank: 0, enabled: false, theme: "dark", link: "" },
    })).toBe(true);
  });

  it.each([
    [{ schema: [{ key: "duplicate", label: "Раз", type: "text" }, { key: "duplicate", label: "Два", type: "text" }], values: {} }, "duplicate"],
    [{ schema: [{ key: "status", label: "Статус", type: "select", options: [{ value: "a", label: "A" }] }], values: { status: "missing" } }, "status"],
    [{ schema: [{ key: "link", label: "Ссылка", type: "url", required: true }], values: { link: "javascript:alert(1)" } }, "link"],
    [{ schema: [{ key: "required", label: "Обязательное", type: "number", required: true }], values: {} }, "required"],
    [{ schema: [{ key: "flag", label: "Флаг", type: "boolean" }], values: { flag: "false" } }, "flag"],
  ])("rejects invalid schema/value pair %j", (value) => {
    expect(pageCustomFieldsError(value)).toBeTruthy();
  });

  it("starts with an explicit independent empty schema and values map", () => {
    expect(emptyPageCustomFields()).toEqual({ schema: [], values: {} });
  });
});
