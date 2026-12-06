import { describe, expect, it } from "vitest";
import { normalizeLocaleConfiguration } from "../../../../../../frontend/admin/src/pages/content/locale-config";

describe("content locale configuration", () => {
  it("canonicalizes locale tags and default locale", () => {
    expect(normalizeLocaleConfiguration("ru-ru, en-us", "RU-ru")).toEqual({
      ok: true,
      locales: ["ru-RU", "en-US"],
      defaultLocale: "ru-RU",
    });
  });

  it("rejects duplicates after canonicalization", () => {
    expect(normalizeLocaleConfiguration("ru-RU, ru-ru", "ru-RU")).toEqual({
      ok: false,
      error: "В списке есть повторяющиеся локали после нормализации.",
    });
  });

  it("requires the default locale to be in the supported set", () => {
    expect(normalizeLocaleConfiguration("ru-RU", "en-US")).toEqual({
      ok: false,
      error: "Локаль по умолчанию должна входить в список поддерживаемых локалей.",
    });
  });

  it("rejects empty and malformed locale input", () => {
    expect(normalizeLocaleConfiguration(" , ", "ru-RU").ok).toBe(false);
    expect(normalizeLocaleConfiguration("not_a_locale", "ru-RU").ok).toBe(false);
  });
});
