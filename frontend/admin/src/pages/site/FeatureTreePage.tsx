import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { toast } from "sonner";
import { api } from "@/api";
import { useAuth } from "@/app/auth";
import { ErrorState, useDocumentTitle, useUnsavedChangesGuard } from "@/components/common/page";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import type { FeatureBuild, FeaturePageConfig, FeatureTreePlacement, JsonObject, JsonValue, SiteMetadata, WebsitePage, WebsiteSnapshot } from "@/types";
import type { StructuredDesignSystem } from "@/domains/design-system/types";
import { errorMessage } from "@/lib/errors";
import { insertTreePlacement, moveTreePlacement, removeOwnedPlacement, resetTreeOverride, setTreeOverride, treePlacement, updateOwnedPlacement } from "./feature-tree";
import { FeatureTreeUpdates } from "./FeatureTreeUpdates";
import { TreeBindings } from "./TreeBindings";
import { ArgumentValueEditor } from "./components/page-editor/FeatureArgumentsEditor";
import { PageCustomFieldsEditor } from "./components/PageCustomFieldsEditor";
import { emptyPageCustomFields, pageCustomFieldsError } from "@/domains/site/page-custom-fields";
import { pointerSegment, properties, requiredProperties } from "./components/page-editor/schema";

function PolicyList({ label, values, onChange }: { label: string; values: string[]; onChange: (values: string[]) => void }) {
  const [text, setText] = useState(values.join(", "));
  return <label className="block text-sm">{label}<Input value={text} onChange={(event) => {
    setText(event.currentTarget.value);
    onChange(event.currentTarget.value.split(",").map((value) => value.trim()).filter(Boolean));
  }} /></label>;
}

function JsonField({ label, value, onChange, onValidity }: {
  label: string; value: JsonValue; onChange: (value: JsonValue) => void; onValidity: (valid: boolean) => void;
}) {
  const [text, setText] = useState(() => JSON.stringify(value, null, 2));
  const emitted = useRef(JSON.stringify(value));
  useEffect(() => {
    const current = JSON.stringify(value);
    if (current !== emitted.current) {
      emitted.current = current;
      setText(JSON.stringify(value, null, 2));
      onValidity(true);
    }
  }, [value, onValidity]);
  return <label className="block space-y-1 text-sm">
    <span>{label}</span>
    <textarea className="min-h-20 w-full rounded-md border border-input bg-background p-2 font-mono text-xs focus-visible:ring-2 focus-visible:ring-ring"
      value={text} onChange={(event) => {
        const raw = event.currentTarget.value;
        setText(raw);
        try {
          const parsed = JSON.parse(raw) as JsonValue;
          if ((label === "Аргументы" || label === "Bindings") && (!parsed || typeof parsed !== "object" || Array.isArray(parsed))) throw new Error();
          emitted.current = JSON.stringify(parsed);
          onChange(parsed);
          onValidity(true);
        } catch { onValidity(false); }
      }} />
  </label>;
}

function pointerValue(root: JsonObject, pointer: string): JsonValue | undefined {
  if (!pointer.startsWith("/") || /~(?![01])/u.test(pointer)) return undefined;
  let value: JsonValue | undefined = root;
  for (const raw of pointer.slice(1).split("/")) {
    const key = raw.replace(/~1/g, "/").replace(/~0/g, "~");
    if (value === null || typeof value !== "object" || !Object.hasOwn(value, key)) return undefined;
    value = Array.isArray(value) ? value[Number(key)] : value[key];
  }
  return value;
}

function PlacementControls({ placement, config, builds, parent, change, invalid }: {
  placement: FeatureTreePlacement; config: FeaturePageConfig; builds: FeatureBuild[];
  parent?: FeaturePageConfig; change: (config: FeaturePageConfig) => void; invalid: (key: string, valid: boolean) => void;
}) {
  const build = builds.find((item) => item.key === placement.feature.key && item.version === placement.feature.version && item.digest === placement.feature.digest);
  const local = !config.inheritance || config.inheritance.edits.inserts.some((edit) => edit.placement.id === placement.id);
  const fields = properties(build?.manifest.arguments);
  const required = requiredProperties(build?.manifest.arguments);
  const update = (patch: Partial<FeatureTreePlacement>) => change(updateOwnedPlacement(config, { ...placement, ...patch }));
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [before, setBefore] = useState<Record<string, string>>({});
  const [modes, setModes] = useState<Record<string, string>>({});
  const siblings = config.tree.placements.filter((item) => item.parent_id === placement.parent_id && item.slot === placement.slot);
  const position = siblings.findIndex((item) => item.id === placement.id);
  return <article className="space-y-3 rounded-lg border border-border p-3" style={{ marginInlineStart: 0 }}>
    <header className="flex flex-wrap items-center justify-between gap-2">
      <div><h3 className="font-medium">{build?.name ?? placement.feature.key} · {placement.feature.version}</h3>
        <p className="text-xs text-muted-foreground">{placement.id} {local ? "· локальное" : "· из шаблона"}</p></div>
      {local && placement.parent_id && <Button type="button" variant="destructive" onClick={() => {
        if (window.confirm("Удалить размещение и его потомков?")) change(removeOwnedPlacement(config, placement.id));
      }}>Удалить</Button>}
      {!config.inheritance && placement.parent_id && <div className="flex gap-2">
        <Button type="button" variant="outline" disabled={position <= 0} onClick={() => change(moveTreePlacement(config, placement.id, -1))}>Выше</Button>
        <Button type="button" variant="outline" disabled={position >= siblings.length - 1} onClick={() => change(moveTreePlacement(config, placement.id, 1))}>Ниже</Button>
      </div>}
    </header>
    {local ? <>
      <label className="flex items-center gap-2 text-sm">Режим
        <select className="h-10 rounded-md border border-input bg-background px-2" value={placement.mode}
          onChange={(event) => update({ mode: event.currentTarget.value as FeatureTreePlacement["mode"] })}>
          {(build?.manifest.composition.modes ?? []).filter((mode) => placement.parent_id || mode === "prerender").map((mode) => <option key={mode}>{mode}</option>)}
        </select>
      </label>
      {build && Object.keys(fields).length ? <fieldset className="space-y-2"><legend className="font-medium">Аргументы</legend>
        {Object.entries(fields).map(([key, schema]) => <ArgumentValueEditor key={key} schema={schema}
          value={placement.arguments[key]} label={schema.title ?? key} required={required.has(key)}
          argumentPath={"/" + pointerSegment(key)}
          preparation={{ featureKey: build.key, featureVersion: build.version, schemaKind: "arguments", fieldPath: "/" + pointerSegment(key) }}
          onChange={(value) => {
            const args = { ...placement.arguments };
            if (value === undefined) delete args[key]; else args[key] = value;
            update({ arguments: args });
          }} />)}
      </fieldset> : <JsonField label="Аргументы" value={placement.arguments} onChange={(value) => update({ arguments: value as JsonObject })} onValidity={(valid) => invalid(placement.id + ":arguments", valid)} />}
      {build && <TreeBindings build={build} value={placement.bindings} onChange={(bindings) => update({ bindings })} />}
      {(["insert_slots", "argument_paths", "binding_paths"] as const).map((field) => <PolicyList key={field}
        label={field === "insert_slots" ? "Слоты для потомков" : field === "argument_paths" ? "Разрешённые пути аргументов" : "Разрешённые пути bindings"}
        values={placement.policy[field]} onChange={(values) => update({ policy: { ...placement.policy, [field]: values } })} />)}
    </> : (["arguments", "bindings"] as const).flatMap((area) => {
      const paths = area === "arguments" ? placement.policy.argument_paths : placement.policy.binding_paths;
      return paths.map((path) => {
        const key = placement.id + ":" + area + ":" + path;
        const value = pointerValue(placement[area], path);
        if (value === undefined) return null;
        const overridden = config.inheritance?.edits.overrides.some((edit) => edit.placement_id === placement.id && edit.area === area && edit.path === path);
        return <div key={key} className="space-y-2">
          <JsonField label={area + " " + path} value={value}
            onChange={(next) => change(setTreeOverride(config, placement.id, area, path, next))}
            onValidity={(valid) => invalid(key, valid)} />
          {overridden && parent && <Button type="button" variant="outline" onClick={() => change(resetTreeOverride(config, parent, placement.id, area, path))}>Сбросить</Button>}
        </div>;
      });
    })}
    {(build?.manifest.composition.slots ?? []).map((slot) => {
      const allowed = local || placement.policy.insert_slots.includes(slot.id);
      if (!allowed) return null;
      const candidates = builds.filter((item) => item.manifest.composition.ui && !item.manifest.composition.document && slot.accepts.includes(item.key) &&
        (placement.mode !== "client" || item.manifest.composition.modes.includes("client")));
      const selected = candidates.find((item) => item.id === choices[slot.id]);
      const allowedModes = selected?.manifest.composition.modes.filter((mode) => placement.mode !== "client" || mode === "client") ?? [];
      return <div key={slot.id} className="flex flex-wrap items-center gap-2 border-t border-border pt-3">
        <Label>Слот {slot.id}</Label>
        <select aria-label={"Фича для слота " + slot.id} className="h-10 min-w-36 rounded-md border border-input bg-background px-2"
          value={choices[slot.id] ?? ""} onChange={(event) => {
            setChoices({ ...choices, [slot.id]: event.currentTarget.value });
            setModes({ ...modes, [slot.id]: "" });
          }}>
          <option value="">Выберите фичу</option>
          {candidates.map((item) => <option key={item.id} value={item.id}>{item.name} · {item.version}</option>)}
        </select>
        <select aria-label={"Режим для слота " + slot.id} className="h-10 rounded-md border border-input bg-background px-2"
          value={modes[slot.id] ?? ""} onChange={(event) => setModes({ ...modes, [slot.id]: event.currentTarget.value })}>
          <option value="">Режим</option>
          {allowedModes.map((mode) => <option key={mode}>{mode}</option>)}
        </select>
        <select aria-label={"Позиция в слоте " + slot.id} className="h-10 rounded-md border border-input bg-background px-2"
          value={before[slot.id] ?? ""} onChange={(event) => setBefore({ ...before, [slot.id]: event.currentTarget.value })}>
          <option value="">В конец</option>
          {config.tree.placements.filter((item) => item.parent_id === placement.id && item.slot === slot.id)
            .map((item) => <option key={item.id} value={item.id}>Перед {item.feature.key} · {item.id}</option>)}
        </select>
        <Button type="button" variant="outline" disabled={!selected || !allowedModes.includes(modes[slot.id] as FeatureTreePlacement["mode"])} onClick={() => {
          if (!selected) return;
          try {
            const node = { ...treePlacement(selected, placement.id, slot.id), mode: modes[slot.id] as FeatureTreePlacement["mode"] };
            change(insertTreePlacement(config, node, before[slot.id] ?? ""));
            setChoices({ ...choices, [slot.id]: "" });
          } catch (error) { toast.error(errorMessage(error)); }
        }}>Добавить</Button>
      </div>;
    })}
  </article>;
}

type LocalTreeDraft = {
  version: 1;
  baseline: string;
  config: FeaturePageConfig;
  metadata: SiteMetadata;
  templateEnabled: boolean;
  detached: boolean;
};

function readTreeDraft(key: string, baseline: string, pageID: string): { raw: string | null; draft?: LocalTreeDraft; conflict: boolean } {
  if (!key) return { raw: null, conflict: false };
  try {
    const raw = localStorage.getItem(key);
    if (!raw) return { raw, conflict: false };
    const draft = JSON.parse(raw) as LocalTreeDraft;
    if (draft.version !== 1 || draft.baseline !== baseline || draft.config?.format_version !== 4 ||
        draft.config.page?.id !== pageID || !Array.isArray(draft.config.tree?.placements) ||
        !draft.metadata || typeof draft.metadata !== "object" || typeof draft.templateEnabled !== "boolean" || typeof draft.detached !== "boolean") {
      return { raw, conflict: true };
    }
    return { raw, draft, conflict: false };
  } catch { return { raw: null, conflict: true }; }
}

function Editor({ page, snapshot, initial, metadata, designSystem, builds }: {
  page: WebsitePage; snapshot: WebsiteSnapshot; initial: FeaturePageConfig; metadata: SiteMetadata; designSystem?: StructuredDesignSystem; builds: FeatureBuild[];
}) {
  const client = useQueryClient();
  const principal = useAuth().principal;
  const draftKey = principal ? `website:feature-tree:draft:v1:${principal.id}:${snapshot.id}` : "";
  const baseline = JSON.stringify([initial, metadata, page.template_enabled]);
  const [restored] = useState(() => readTreeDraft(draftKey, baseline, page.id));
  const lastDraft = useRef(restored.raw);
  const draftConflict = useRef(restored.conflict);
  const saved = useRef(false);
  const [localError, setLocalError] = useState(restored.conflict);
  const [config, setConfig] = useState(restored.draft?.config ?? initial);
  const [pageMetadata, setPageMetadata] = useState(restored.draft?.metadata ?? metadata);
  const [templateEnabled, setTemplateEnabled] = useState(restored.draft?.templateEnabled ?? page.template_enabled);
  const seo = pageMetadata.pages?.[initial.page.id] ?? {};
  const customFields = seo.customFields ?? emptyPageCustomFields();
  const customFieldsError = pageCustomFieldsError(customFields);
  const updateSEO = (patch: Partial<typeof seo>) => setPageMetadata({
    ...pageMetadata, pages: { ...pageMetadata.pages, [initial.page.id]: { ...seo, ...patch } },
  });
  const [invalid, setInvalid] = useState<Record<string, boolean>>({});
  const [saving, setSaving] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [detached, setDetached] = useState(restored.draft?.detached ?? false);
  const [attempt, setAttempt] = useState<{ fingerprint: string; key: string } | null>(null);
  const parentID = initial.inheritance?.parent.snapshot_id;
  const parent = useQuery({ queryKey: ["site", "feature-tree-parent", parentID], queryFn: ({ signal }) => api.website.featureTreeSnapshot(parentID!, signal), enabled: Boolean(parentID) });
  const dirty = JSON.stringify(config) !== JSON.stringify(initial) ||
    JSON.stringify(pageMetadata) !== JSON.stringify(metadata) || templateEnabled !== page.template_enabled;
  useEffect(() => {
    if (!draftKey || saved.current) return;
    try {
      if (draftConflict.current || localStorage.getItem(draftKey) !== lastDraft.current) {
        draftConflict.current = true;
        setLocalError(true);
        return;
      }
      if (!dirty) {
        if (lastDraft.current !== null) localStorage.removeItem(draftKey);
        lastDraft.current = null;
      } else {
        const raw = JSON.stringify({ version: 1, baseline, config, metadata: pageMetadata, templateEnabled, detached } satisfies LocalTreeDraft);
        localStorage.setItem(draftKey, raw);
        lastDraft.current = raw;
      }
      setLocalError(false);
    } catch { setLocalError(true); }
  }, [draftKey, baseline, config, pageMetadata, templateEnabled, detached, dirty]);
  const guard = useUnsavedChangesGuard((dirty && !saving) || updating);
  const valid = !customFieldsError && Object.entries(invalid).every(([key, ok]) => ok || !config.tree.placements.some((p) => key.startsWith(p.id + ":")));
  const save = async () => {
    const fingerprint = JSON.stringify([config, pageMetadata, templateEnabled, detached]);
    const key = attempt?.fingerprint === fingerprint ? attempt.key : "feature-tree-" + crypto.randomUUID();
    setAttempt({ fingerprint, key });
    setSaving(true);
    try {
      await api.website.createFeatureTreeSnapshot({
        page_id: snapshot.page_id, parent_id: snapshot.id, name: config.page.name,
        expected_revision: snapshot.revision, ...(detached ? { detach_from_template: true } : {}),
        ...(templateEnabled !== page.template_enabled ? { template_enabled: templateEnabled } : {}),
        payload: { config, metadata: pageMetadata, designSystem },
      }, key);
      saved.current = true;
      if (draftKey) {
        try {
          if (!draftConflict.current && localStorage.getItem(draftKey) === lastDraft.current) localStorage.removeItem(draftKey);
          lastDraft.current = null;
        } catch { setLocalError(true); }
      }
      await client.invalidateQueries({ queryKey: ["site", "feature-tree-page", snapshot.page_id] });
      await client.invalidateQueries({ queryKey: ["site", "website-pages"] });
      toast.success("Снапшот создан");
    } catch (error) { toast.error(errorMessage(error)); }
    finally { setSaving(false); }
  };
  return <div className="mx-auto max-w-5xl space-y-5 px-4 py-6 sm:px-7">
    {guard.dialog}
    {localError && <p role="alert">Локальная копия недоступна или изменена в другой вкладке. Текущие изменения остаются в редакторе.</p>}
    <Link to="/site/pages" className="text-sm text-muted-foreground underline">Все страницы</Link>
    <h1 className="text-2xl font-semibold">Дерево страницы</h1>
    <Link className="inline-block text-sm text-primary underline" to={`/site/pages/${page.id}/design`}>Дизайн страницы</Link>
    <label className="block space-y-1"><span>Название</span><Input value={config.page.name} maxLength={120} onChange={(event) => setConfig({ ...config, page: { ...config.page, name: event.currentTarget.value } })} /></label>
    <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={templateEnabled}
      onChange={(event) => setTemplateEnabled(event.currentTarget.checked)} />Разрешить наследование этой страницы</label>
    <details className="space-y-2 rounded-lg border border-border p-3">
      <summary className="cursor-pointer font-medium">SEO страницы</summary>
      {(["siteName", "description", "ogTitle", "ogDescription"] as const).map((field) => <label key={field} className="block text-sm">
        {{ siteName: "Заголовок", description: "Описание", ogTitle: "Open Graph заголовок", ogDescription: "Open Graph описание" }[field]}
        <Input value={seo[field] ?? ""} onChange={(event) => updateSEO({ [field]: event.currentTarget.value })} />
      </label>)}
      <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={seo.noIndex ?? false}
        onChange={(event) => updateSEO({ noIndex: event.currentTarget.checked })} />Запретить индексацию</label>
    </details>
    <details className="space-y-2 rounded-lg border border-border p-3">
      <summary className="cursor-pointer font-medium">Поля страницы</summary>
      <PageCustomFieldsEditor value={customFields} onChange={(fields) => updateSEO({ customFields: fields })} />
    </details>
    {config.inheritance && <div className="flex flex-wrap items-center gap-3 text-sm">
      <span>Родитель: {config.inheritance.parent.page_id} · ревизия {config.inheritance.parent.revision}</span>
      <Button type="button" variant="outline" onClick={() => {
        if (!window.confirm("Отсоединить страницу при следующем сохранении?")) return;
        const next = structuredClone(config); delete next.inheritance; setConfig(next); setDetached(true);
      }}>Отсоединить</Button>
    </div>}
    {parent.error && <p role="alert">{errorMessage(parent.error)}</p>}
    <fieldset disabled={detached} className="space-y-3">
      {config.tree.placements.map((placement) => <PlacementControls key={placement.id} placement={placement} config={config} builds={builds}
        parent={parent.data?.config} change={setConfig} invalid={(key, ok) => setInvalid((current) => ({ ...current, [key]: ok }))} />)}
    </fieldset>
    <Button type="button" disabled={!dirty || !valid || saving || !config.page.name.trim()} loading={saving} onClick={() => void save()}>Создать снапшот</Button>
    {customFieldsError && <p role="alert">{customFieldsError}</p>}
    {!valid && !customFieldsError && <p role="alert">Исправьте ошибки JSON перед сохранением.</p>}
    {page.template_enabled && !dirty && <FeatureTreeUpdates
      root={{ snapshot, config: initial, metadata, designSystem }} builds={builds} onBusy={setUpdating} />}
  </div>;
}

import { useParams } from "react-router-dom";

export default function FeatureTreePage() {
  const { pageId = "" } = useParams();
  useDocumentTitle("Дерево страницы");
  const page = useQuery({ queryKey: ["site", "feature-tree-page", pageId], queryFn: ({ signal }) => api.website.page(pageId, signal),
    refetchInterval: (query) => query.state.data?.latest_snapshot_state === "provisioning" ? 1500 : false });
  const snapshot = useQuery({
    queryKey: ["site", "feature-tree-page", pageId, page.data?.latest_snapshot_id],
    queryFn: ({ signal }) => api.website.featureTreeSnapshot(page.data!.latest_snapshot_id, signal),
    enabled: page.data?.latest_snapshot_state === "ready",
  });
  const builds = useQuery({ queryKey: ["site", "feature-builds"], queryFn: ({ signal }) => api.website.featureBuilds(signal) });
  if (page.error || snapshot.error || builds.error) return <ErrorState title="Не удалось загрузить страницу" error={page.error ?? snapshot.error ?? builds.error} />;
  if (page.data?.latest_snapshot_state === "failed") return <p role="alert" className="p-6">Не удалось подготовить последний снапшот.</p>;
  if (!page.data || page.data.latest_snapshot_state !== "ready" || !snapshot.data || !builds.data) return <p role="status" className="p-6">Загружаем страницу…</p>;
  return <Editor key={snapshot.data.snapshot.id} page={page.data} snapshot={snapshot.data.snapshot} initial={snapshot.data.config}
    metadata={snapshot.data.metadata} designSystem={snapshot.data.designSystem} builds={builds.data.items} />;
}
