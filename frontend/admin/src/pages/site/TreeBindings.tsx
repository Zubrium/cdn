import { useQuery } from "@tanstack/react-query";
import { api } from "@/api";
import { errorMessage } from "@/lib/errors";
import type { DataInputBinding, FeatureBuild, JsonObject, JsonValue } from "@/types";

export function TreeBindings({ build, value, onChange }: { build: FeatureBuild; value: JsonObject; onChange: (value: JsonObject) => void }) {
  const model = useQuery({ queryKey: ["site", "content-model"], queryFn: ({ signal }) => api.website.contentModel(signal),
    enabled: build.manifest.dataInputs.length > 0 });
  if (!build.manifest.dataInputs.length) return null;
  if (model.error) return <p role="alert">Не удалось загрузить модель данных: {errorMessage(model.error)}</p>;
  if (!model.data) return <p role="status">Загружаем модель данных…</p>;
  const entities = model.data.dataModel.entities;
  const update = (key: string, binding?: DataInputBinding) => {
    const next = { ...value };
    if (binding) next[key] = JSON.parse(JSON.stringify(binding)) as JsonValue;
    else delete next[key];
    onChange(next);
  };
  return <fieldset className="space-y-3"><legend className="font-medium">Входы Content</legend>
    {build.manifest.dataInputs.map((port) => {
      const binding = value[port.key] as unknown as DataInputBinding | undefined;
      const entity = entities.find((item) => item.id === binding?.entityId);
      return <div key={port.key} className="space-y-2 rounded-md border border-border p-3 text-sm">
        <label className="block">{port.key} · {port.kind}
          <select className="mt-1 h-11 w-full rounded-md border border-input bg-background px-2" value={binding?.entityId ?? ""}
            onChange={(event) => {
              const entityId = event.currentTarget.value;
              update(port.key, entityId ? { inputKey: port.key, entityId, ...(port.kind === "scalar" ? {} : { fields: [] }) } : undefined);
            }}>
            <option value="">Не связано</option>
            {entities.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select>
        </label>
        {entity && binding && (port.kind === "scalar" ? <label className="block">Поле
          <select className="mt-1 h-11 w-full rounded-md border border-input bg-background px-2" value={binding.fieldId ?? ""}
            onChange={(event) => update(port.key, { ...binding, fieldId: event.currentTarget.value })}>
            <option value="">Выберите поле</option>
            {entity.fields.filter((field) => field.type === port.type).map((field) => <option key={field.id} value={field.id}>{field.name}</option>)}
          </select>
        </label> : port.fields?.map((field) => <label key={field.path} className="block">{field.path}
          <select className="mt-1 h-11 w-full rounded-md border border-input bg-background px-2"
            value={binding.fields?.find((item) => item.inputPath === field.path)?.fieldId ?? ""}
            onChange={(event) => {
              const fields = (binding.fields ?? []).filter((item) => item.inputPath !== field.path);
              if (event.currentTarget.value) fields.push({ inputPath: field.path, fieldId: event.currentTarget.value });
              update(port.key, { ...binding, fields });
            }}>
            <option value="">Выберите поле</option>
            {entity.fields.filter((item) => item.type === field.type).map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select>
        </label>))}
      </div>;
    })}
  </fieldset>;
}
