import type { PageCustomFieldDefinition, PageCustomFields, PageCustomFieldKind } from "@/types";

const fieldTypes = new Set<PageCustomFieldKind>(["text", "textarea", "number", "boolean", "select", "url"]);
const fieldKeyPattern = /^[a-z][a-z0-9_]{0,62}$/;
const optionValuePattern = /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$/;
const maxFields = 128;
const maxOptions = 128;

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function hasOnlyKeys(value: Record<string, unknown>, allowed: readonly string[]): boolean {
  return Object.keys(value).every((key) => allowed.includes(key));
}

function validFieldValue(field: PageCustomFieldDefinition, value: unknown): boolean {
  if (typeof value === "string" && value === "" && !field.required) return true;
  switch (field.type) {
    case "text":
    case "textarea":
      return typeof value === "string";
    case "number":
      return typeof value === "number" && Number.isFinite(value);
    case "boolean":
      return typeof value === "boolean";
    case "select":
      return typeof value === "string" && (field.options ?? []).some((option) => option.value === value);
    case "url": {
      if (typeof value !== "string") return false;
      try {
        const parsed = new URL(value);
        return (parsed.protocol === "http:" || parsed.protocol === "https:") && Boolean(parsed.hostname) && !parsed.username && !parsed.password;
      } catch {
        return false;
      }
    }
  }
}

export function pageCustomFieldsError(value: unknown): string | undefined {
  if (!isRecord(value) || !hasOnlyKeys(value, ["schema", "values"]) || !Array.isArray(value.schema) || !isRecord(value.values)) {
    return "Проверьте схему и значения полей страницы.";
  }
  if (value.schema.length > maxFields || Object.keys(value.values).length > maxFields) {
    return `Можно добавить не более ${maxFields} полей страницы.`;
  }

  const keys = new Set<string>();
  const known = new Map<string, PageCustomFieldDefinition>();
  for (const rawField of value.schema) {
    if (!isRecord(rawField) || !hasOnlyKeys(rawField, ["key", "label", "type", "required", "options"]) ||
      typeof rawField.key !== "string" || !fieldKeyPattern.test(rawField.key) ||
      typeof rawField.label !== "string" || !rawField.label.trim() || Array.from(rawField.label).length > 120 ||
      typeof rawField.type !== "string" || !fieldTypes.has(rawField.type as PageCustomFieldKind) ||
      (rawField.required !== undefined && typeof rawField.required !== "boolean")) {
      return "Укажите ключ, название и поддерживаемый тип каждого поля.";
    }
    if (keys.has(rawField.key)) return `Ключ «${rawField.key}» указан больше одного раза.`;
    keys.add(rawField.key);

    const field = rawField as unknown as PageCustomFieldDefinition;
    if (field.type === "select") {
      if (!Array.isArray(rawField.options) || rawField.options.length < 1 || rawField.options.length > maxOptions) {
        return `Для поля «${field.label}» добавьте варианты выбора.`;
      }
      const optionValues = new Set<string>();
      for (const rawOption of rawField.options) {
        if (!isRecord(rawOption) || !hasOnlyKeys(rawOption, ["value", "label"]) ||
          typeof rawOption.value !== "string" || !optionValuePattern.test(rawOption.value) ||
          typeof rawOption.label !== "string" || !rawOption.label.trim() || Array.from(rawOption.label).length > 120) {
          return `Проверьте варианты выбора поля «${field.label}».`;
        }
        if (optionValues.has(rawOption.value)) return `В поле «${field.label}» повторяется вариант «${rawOption.value}».`;
        optionValues.add(rawOption.value);
      }
    } else if (rawField.options !== undefined) {
      return `Варианты выбора можно задавать только для поля типа «select».`;
    }
    known.set(field.key, field);
  }

  for (const key of Object.keys(value.values)) {
    const field = known.get(key);
    if (!field) return `Значение поля «${key}» не соответствует схеме.`;
    if (!validFieldValue(field, value.values[key])) return `Проверьте значение поля «${field.label}».`;
  }
  for (const field of known.values()) {
    const present = Object.prototype.hasOwnProperty.call(value.values, field.key);
    const fieldValue = value.values[field.key];
    if (field.required && (!present || (typeof fieldValue === "string" && !fieldValue.trim()))) {
      return `Заполните обязательное поле «${field.label}».`;
    }
  }
  return undefined;
}

export function isPageCustomFields(value: unknown): value is PageCustomFields {
  return pageCustomFieldsError(value) === undefined;
}

export function hasValidPageCustomFieldsMetadata(value: unknown): boolean {
  if (!isRecord(value) || value.pages === undefined) return true;
  if (!isRecord(value.pages)) return false;
  return Object.values(value.pages).every((page) => {
    if (!isRecord(page) || page.customFields === undefined) return true;
    return isPageCustomFields(page.customFields);
  });
}

export function emptyPageCustomFields(): PageCustomFields {
  return { schema: [], values: {} };
}
