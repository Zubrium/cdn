export type NormalizedLocaleConfiguration =
  | { ok: true; locales: string[]; defaultLocale: string }
  | { ok: false; error: string };

export function normalizeLocaleConfiguration(localeInput: string, defaultLocaleInput: string): NormalizedLocaleConfiguration {
  const enteredLocales = localeInput.split(/[\s,]+/u).filter(Boolean);
  const enteredDefault = defaultLocaleInput.trim();
  if (enteredLocales.length === 0 || !enteredDefault) {
    return { ok: false, error: "Укажите список локалей и локаль по умолчанию." };
  }

  let locales: string[];
  let defaultLocale: string;
  try {
    locales = enteredLocales.map((locale) => Intl.getCanonicalLocales(locale)[0] ?? "");
    defaultLocale = Intl.getCanonicalLocales(enteredDefault)[0] ?? "";
  } catch {
    return { ok: false, error: "Проверьте коды локалей: используйте теги BCP 47, например ru-RU или en-US." };
  }
  if (locales.some((locale) => !locale)) {
    return { ok: false, error: "Проверьте коды локалей: используйте теги BCP 47, например ru-RU или en-US." };
  }
  if (new Set(locales).size !== locales.length) {
    return { ok: false, error: "В списке есть повторяющиеся локали после нормализации." };
  }
  if (!locales.includes(defaultLocale)) {
    return { ok: false, error: "Локаль по умолчанию должна входить в список поддерживаемых локалей." };
  }
  return { ok: true, locales, defaultLocale };
}
