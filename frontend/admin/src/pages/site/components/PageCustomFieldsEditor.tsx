import { useMemo } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input, Label, Textarea } from "@/components/ui/input";
import type { PageCustomFieldDefinition, PageCustomFieldKind, PageCustomFields } from "@/types";
import { emptyPageCustomFields, pageCustomFieldsError } from "@/domains/site/page-custom-fields";

const typeLabels: Record<PageCustomFieldKind, string> = {
  text: "Короткий текст",
  textarea: "Длинный текст",
  number: "Число",
  boolean: "Да или нет",
  select: "Выбор из списка",
  url: "Ссылка",
};

function uniqueFieldKey(schema: readonly PageCustomFieldDefinition[]): string {
  const keys = new Set(schema.map((field) => field.key));
  for (let index = 1; index <= schema.length + 1; index += 1) {
    const key = `field_${index}`;
    if (!keys.has(key)) return key;
  }
  return `field_${crypto.randomUUID().replaceAll("-", "").slice(0, 12)}`;
}

function updateValue(current: PageCustomFields, key: string, value: string | number | boolean | undefined): PageCustomFields {
  const values = { ...current.values };
  if (value === undefined) delete values[key];
  else values[key] = value;
  return { ...current, values };
}

export function PageCustomFieldsEditor({
  value,
  onChange,
  disabled = false,
  idPrefix = "page-custom-fields",
}: {
  value: PageCustomFields;
  onChange: (value: PageCustomFields) => void;
  disabled?: boolean;
  idPrefix?: string;
}) {
  const error = useMemo(() => pageCustomFieldsError(value), [value]);

  const addField = () => {
    const key = uniqueFieldKey(value.schema);
    const field: PageCustomFieldDefinition = { key, label: "Новое поле", type: "text" };
    onChange({ schema: [...value.schema, field], values: { ...value.values } });
  };

  const updateField = (key: string, patch: Partial<PageCustomFieldDefinition>) => {
    const schema = value.schema.map((field) => field.key === key ? { ...field, ...patch } : field);
    let values = value.values;
    if (patch.type && patch.type !== value.schema.find((field) => field.key === key)?.type) {
      values = { ...values };
      delete values[key];
    }
    onChange({ schema, values: { ...values } });
  };

  const updateType = (field: PageCustomFieldDefinition, type: PageCustomFieldKind) => {
    const schema = value.schema.map((candidate) => candidate.key === field.key ? {
      ...candidate,
      type,
      ...(type === "select" ? { options: candidate.options?.length ? candidate.options : [{ value: "option_1", label: "Вариант 1" }] } : { options: undefined }),
    } : candidate);
    const values = { ...value.values };
    delete values[field.key];
    if (type === "boolean") values[field.key] = false;
    onChange({ schema, values });
  };

  const removeField = (key: string) => {
    const next = emptyPageCustomFields();
    next.schema = value.schema.filter((field) => field.key !== key);
    next.values = { ...value.values };
    delete next.values[key];
    onChange(next);
  };

  const addOption = (field: PageCustomFieldDefinition) => {
    const options = [...(field.options ?? [])];
    const used = new Set(options.map((option) => option.value));
    let index = 1;
    while (used.has(`option_${index}`)) index += 1;
    options.push({ value: `option_${index}`, label: `Вариант ${index}` });
    updateField(field.key, { options });
  };

  const updateOption = (field: PageCustomFieldDefinition, optionIndex: number, patch: { value?: string; label?: string }) => {
    const options = (field.options ?? []).map((option, index) => index === optionIndex ? { ...option, ...patch } : option);
    const values = { ...value.values };
    if (field.type === "select" && typeof values[field.key] === "string" && !options.some((option) => option.value === values[field.key])) delete values[field.key];
    onChange({ schema: value.schema.map((candidate) => candidate.key === field.key ? { ...field, options } : candidate), values });
  };

  const removeOption = (field: PageCustomFieldDefinition, optionIndex: number) => {
    const options = (field.options ?? []).filter((_, index) => index !== optionIndex);
    const values = { ...value.values };
    if (typeof values[field.key] === "string" && !options.some((option) => option.value === values[field.key])) delete values[field.key];
    onChange({ schema: value.schema.map((candidate) => candidate.key === field.key ? { ...field, options } : candidate), values });
  };

  return <section className="space-y-4" aria-labelledby={`${idPrefix}-title`}>
    <header className="flex flex-wrap items-start justify-between gap-3">
      <div>
        <h3 id={`${idPrefix}-title`} className="text-sm font-semibold">Поля страницы</h3>
        <p className="mt-1 max-w-2xl text-xs leading-5 text-muted-foreground">Задайте поля и значения страницы. Они копируются из шаблона и не меняют SEO, фичи или данные Content.</p>
      </div>
      <Button type="button" size="sm" variant="outline" className="min-h-10" disabled={disabled} onClick={addField}><Plus />Добавить поле</Button>
    </header>

    {value.schema.length === 0 ? <p className="rounded-md border border-dashed border-border p-4 text-sm text-muted-foreground">Поля страницы не заданы.</p> : <ol className="space-y-3">
      {value.schema.map((field, index) => {
        const fieldID = `${idPrefix}-${field.key}`;
        const fieldValue = value.values[field.key];
        return <li key={field.key} className="space-y-4 rounded-lg border border-border p-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0 flex-1 space-y-3 sm:grid sm:grid-cols-2 sm:gap-3 sm:space-y-0">
              <div className="space-y-1.5"><Label htmlFor={`${fieldID}-label`}>Название поля</Label><Input id={`${fieldID}-label`} className="min-h-10" maxLength={120} value={field.label} disabled={disabled} onChange={(event) => updateField(field.key, { label: event.currentTarget.value })} /></div>
              <div className="space-y-1.5"><Label htmlFor={`${fieldID}-type`}>Тип поля</Label><select id={`${fieldID}-type`} className="h-10 w-full rounded-md border border-input bg-background px-3 text-sm" value={field.type} disabled={disabled} onChange={(event) => {
                const type = event.currentTarget.value as PageCustomFieldKind;
                updateType(field, type);
              }}>{Object.entries(typeLabels).map(([type, label]) => <option key={type} value={type}>{label}</option>)}</select></div>
            </div>
            <Button type="button" size="icon" variant="ghost" className="size-10 shrink-0" disabled={disabled} aria-label={`Удалить поле ${field.label || index + 1}`} onClick={() => removeField(field.key)}><Trash2 /></Button>
          </div>

          <label className="flex min-h-10 items-center gap-2 text-sm"><input type="checkbox" checked={field.required ?? false} disabled={disabled} onChange={(event) => updateField(field.key, { required: event.currentTarget.checked })} />Обязательное</label>

          {field.type === "select" && <fieldset className="space-y-2 rounded-md bg-muted/40 p-3"><legend className="px-1 text-xs font-medium">Варианты выбора</legend>
            {(field.options ?? []).map((option, optionIndex) => <div key={`${field.key}-${optionIndex}`} className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
              <div className="space-y-1"><Label htmlFor={`${fieldID}-option-${optionIndex}-label`}>Подпись</Label><Input id={`${fieldID}-option-${optionIndex}-label`} className="min-h-10" value={option.label} disabled={disabled} onChange={(event) => updateOption(field, optionIndex, { label: event.currentTarget.value })} /></div>
              <div className="space-y-1"><Label htmlFor={`${fieldID}-option-${optionIndex}-value`}>Значение</Label><Input id={`${fieldID}-option-${optionIndex}-value`} className="min-h-10" value={option.value} disabled={disabled} onChange={(event) => updateOption(field, optionIndex, { value: event.currentTarget.value })} /></div>
              <Button type="button" size="icon" variant="ghost" className="mt-5 size-10" aria-label={`Удалить вариант ${option.label}`} disabled={disabled} onClick={() => removeOption(field, optionIndex)}><Trash2 /></Button>
            </div>)}
            <Button type="button" size="sm" variant="outline" className="min-h-10" disabled={disabled} onClick={() => addOption(field)}><Plus />Добавить вариант</Button>
          </fieldset>}

          <div className="space-y-1.5">
            <Label htmlFor={`${fieldID}-value`}>Значение поля «{field.label || field.key}»</Label>
            {field.type === "textarea" ? <Textarea id={`${fieldID}-value`} rows={3} value={typeof fieldValue === "string" ? fieldValue : ""} disabled={disabled} onChange={(event) => onChange(updateValue(value, field.key, event.currentTarget.value))} /> : null}
            {field.type === "text" || field.type === "url" ? <Input id={`${fieldID}-value`} type={field.type === "url" ? "url" : "text"} className="min-h-10" value={typeof fieldValue === "string" ? fieldValue : ""} disabled={disabled} onChange={(event) => onChange(updateValue(value, field.key, event.currentTarget.value))} /> : null}
            {field.type === "number" ? <Input id={`${fieldID}-value`} type="number" step="any" className="min-h-10" value={typeof fieldValue === "number" ? String(fieldValue) : ""} disabled={disabled} onChange={(event) => {
              const raw = event.currentTarget.value;
              const parsed = raw === "" ? undefined : Number(raw);
              onChange(updateValue(value, field.key, parsed === undefined || !Number.isFinite(parsed) ? undefined : parsed));
            }} /> : null}
            {field.type === "boolean" ? <label className="flex min-h-10 items-center gap-2 text-sm"><input id={`${fieldID}-value`} type="checkbox" checked={fieldValue === true} disabled={disabled} onChange={(event) => onChange(updateValue(value, field.key, event.currentTarget.checked))} />Включено</label> : null}
            {field.type === "select" ? <select id={`${fieldID}-value`} className="h-10 w-full rounded-md border border-input bg-background px-3 text-sm" value={typeof fieldValue === "string" ? fieldValue : ""} disabled={disabled} onChange={(event) => onChange(updateValue(value, field.key, event.currentTarget.value || undefined))}>
              <option value="">Выберите значение</option>{(field.options ?? []).map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
            </select> : null}
          </div>
        </li>;
      })}
    </ol>}
    {error && value.schema.length > 0 && <p role="alert" className="text-xs text-destructive">{error}</p>}
  </section>;
}
