import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Plus, RotateCcw, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api, isApiError } from "@/api";
import { useConfirm } from "@/components/common/confirm";
import { ErrorState, LoadingPage, useDocumentTitle, useUnsavedChangesGuard } from "@/components/common/page";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import { BrandAssetEditor } from "@/domains/design-system/BrandAssetEditor";
import { compareWithParent } from "@/domains/design-system/parent-comparison";
import type { ParentTokenDifference } from "@/domains/design-system/parent-comparison";
import { TokenValueEditor } from "@/domains/design-system/TokenValueEditor";
import { effectiveFeatureValue, featureOwnedDesign } from "@/domains/design-system/types";
import type { SnapshotDesignWorkspace, StructuredDesignSystem, TokenBreakpoint, TokenValue } from "@/domains/design-system/types";
import { useSiteWorkspace } from "./SiteWorkspace";

const selectClass = "h-10 min-w-0 rounded-md border border-input bg-background px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

function ParentDifference({ difference }: { difference?: ParentTokenDifference }) {
  if (!difference) return null;
  if (difference.kind === "new") return <p className="mt-2 text-xs font-medium">Новый относительно родителя</p>;
  return <div className="mt-2 space-y-1 text-xs">
    <p className="font-medium">Изменено относительно родителя</p>
    <p className="[overflow-wrap:anywhere] text-muted-foreground">В родителе · {difference.previous}{difference.previousSource && ` · ${difference.previousSource}`}</p>
  </div>;
}

export default function DesignSystemPage() {
  useDocumentTitle("Дизайн-система");
  const { snapshot, structureDirty, selectDesignChild } = useSiteWorkspace();
  const snapshotId = snapshot?.id ?? "";
  const workspace = useQuery({
    queryKey: ["snapshot-design-system", snapshotId],
    queryFn: ({ signal }) => api.website.snapshotDesignSystem(snapshotId, signal),
    enabled: Boolean(snapshotId) && !structureDirty,
  });
  if (!snapshot) return <p className="p-4 text-sm">Создайте страницу и выберите снапшот.</p>;
  if (structureDirty) return <p className="p-4 text-sm">Сохраните изменения страницы и модели перед редактированием дизайна.</p>;
  if (workspace.error && !workspace.data) return <ErrorState error={workspace.error} onRetry={() => void workspace.refetch()} />;
  if (!workspace.data) return <LoadingPage label="Загружаем дизайн снапшота…" />;
  return <DesignEditor key={snapshot.id} workspace={workspace.data} onSaved={selectDesignChild} />;
}

export function DesignEditor({ workspace, onSaved }: { workspace: SnapshotDesignWorkspace; onSaved: (child: import("@/types").SiteSnapshot) => void }) {
  const confirm = useConfirm();
  const { snapshot, featureTokens } = workspace;
  const parentId = snapshot.parentSnapshotId ?? "";
  const [draft, setDraft] = useState<StructuredDesignSystem>(() => featureOwnedDesign(workspace.designSystem, featureTokens));
  const [name, setName] = useState(() => {
    const suffix = ` · дизайн #${snapshot.sequence}`;
    return Array.from(snapshot.name).slice(0, 120 - suffix.length).join("").trimEnd() + suffix;
  });
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<unknown>();
  const attempt = useRef<{ fingerprint: string; key: string }>();
  const editorActive = useRef(false);
  const theme = draft;
  const dirty = JSON.stringify(theme) !== JSON.stringify(workspace.designSystem);
  const hasLegacyDefinitions = JSON.stringify(featureOwnedDesign(workspace.designSystem, featureTokens)) !== JSON.stringify(workspace.designSystem);
  useEffect(() => {
    editorActive.current = true;
    return () => { editorActive.current = false; };
  }, []);
  const guard = useUnsavedChangesGuard((dirty || saving) && !saved);

  const save = async () => {
    if (saving || !dirty || !name.trim() || snapshot.revision === undefined) return;
    const input = { name: name.trim(), designSystem: theme };
    const fingerprint = JSON.stringify(input);
    if (attempt.current?.fingerprint !== fingerprint) {
      attempt.current = { fingerprint, key: `design-${crypto.randomUUID()}` };
    }
    setSaving(true);
    setError(undefined);
    try {
      const child = await api.website.saveSnapshotDesignSystem(snapshot.id, snapshot.revision, input, attempt.current.key);
      if (editorActive.current) { setSaved(true); onSaved(child); }
    } catch (error) {
      setError(error);
    } finally {
      setSaving(false);
    }
  };

  const [tab, setTab] = useState(() => featureTokens[0] ? `feature/${featureTokens[0].featureKey}` : "brand");
  const [breakpointId, setBreakpointId] = useState("");
  const [search, setSearch] = useState("");
  const [breakpointName, setBreakpointName] = useState("");
  const [breakpointWidth, setBreakpointWidth] = useState(768);
  const parent = useQuery({
    queryKey: ["snapshot-design-system", parentId],
    queryFn: ({ signal }) => api.website.snapshotDesignSystem(parentId, signal),
    enabled: Boolean(parentId),
    retry: false,
  });
  const breakpoint = theme.breakpoints.find((item) => item.id === breakpointId);
  const comparison = parent.data ? compareWithParent(theme, breakpoint, parent.data) : undefined;
  const featureGroups = useMemo(() => [...new Map(featureTokens.map((item) => [item.featureKey, item.featureName])).entries()], [featureTokens]);
  const fonts = theme.fonts;
  const update = (fn: (current: StructuredDesignSystem) => StructuredDesignSystem) => setDraft((current) => fn(current));
  const updateBreakpoint = (fn: (current: TokenBreakpoint) => TokenBreakpoint) => update((current) => ({ ...current, breakpoints: current.breakpoints.map((item) => item.id === breakpointId ? fn(item) : item) }));
  const changeFeature = (key: string, value?: TokenValue) => {
    const change = (values: Record<string, TokenValue>) => { const next = { ...values }; if (value) next[key] = value; else delete next[key]; return next; };
    if (breakpoint) updateBreakpoint((current) => ({ ...current, featureValues: change(current.featureValues) }));
    else update((current) => ({ ...current, featureValues: change(current.featureValues) }));
  };
  const addBreakpoint = () => {
    if (!breakpointName.trim() || !Number.isInteger(breakpointWidth) || breakpointWidth < 0) return;
    if (theme.breakpoints.some((item) => item.minWidthPx === breakpointWidth)) { toast.error("Такой порог ширины уже существует."); return; }
    const id = crypto.randomUUID(); update((current) => ({ ...current, breakpoints: [...current.breakpoints, { id, name: breakpointName.trim(), minWidthPx: breakpointWidth, baseValues: {}, featureValues: {} }].sort((a, b) => a.minWidthPx - b.minWidthPx) })); setBreakpointName(""); setBreakpointId(id);
  };
  const removeBreakpoint = async () => {
    if (!breakpoint) return;
    const count = Object.keys(breakpoint.featureValues).length;
    if (!(await confirm({ title: `Удалить размер «${breakpoint.name}»?`, description: `Будет удалено переопределений: ${count}. Остальные размеры сохранятся.`, confirmLabel: "Удалить размер", destructive: true }))) return;
    update((current) => ({ ...current, breakpoints: current.breakpoints.filter((item) => item.id !== breakpoint.id) })); setBreakpointId("");
  };

  return <div className="page-grid min-w-0">
    {guard.dialog}
    <header className="flex flex-col gap-4 border-b border-border pb-4 lg:flex-row lg:items-end lg:justify-between">
      <h1 className="text-xl font-semibold tracking-tight">Дизайн-система</h1>
      <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); void save(); }}>
        <div className="space-y-1">
          <Label htmlFor="design-snapshot-name">Название новой версии</Label>
          <Input id="design-snapshot-name" value={name} maxLength={120} onChange={(event) => setName(event.target.value)} disabled={saving} />
        </div>
        <Button type="submit" disabled={saving || !dirty || !name.trim()}>
          {saving ? "Сохраняем…" : "Сохранить дизайн"}
        </Button>
      </form>
    </header>
    <p className="text-sm text-muted-foreground">Фичи определяют доступные настройки дизайна. Если фиче нужны отдельные значения для светлого и тёмного оформления, она объявляет отдельные токены для каждого значения.</p>
    {hasLegacyDefinitions && <p role="status" className="rounded-lg border border-border bg-muted/40 p-3 text-sm">В этом снапшоте есть настройки старого формата. Сохранение создаст новую версию: используемые значения перенесутся в токены фич, а исходный снапшот и история останутся без изменений.</p>}
    {featureTokens.length === 0 && <p role="status" className="rounded-lg border border-border p-3 text-sm text-muted-foreground">Фичи этого снапшота не объявили токены дизайна.</p>}
    {featureTokens.length > 0 && theme.breakpoints.length > 0 && <div className="grid gap-3 sm:grid-cols-2"><div className="flex items-end gap-2"><div className="min-w-0 flex-1 space-y-1"><Label htmlFor="design-width">Размер экрана</Label><select id="design-width" value={breakpointId} onChange={(event) => setBreakpointId(event.target.value)} className={`${selectClass} w-full`}><option value="">По умолчанию</option>{theme.breakpoints.map((bp) => <option key={bp.id} value={bp.id}>{bp.name} · от {bp.minWidthPx} px</option>)}</select></div>{breakpoint && <Button variant="outline" size="icon" aria-label="Удалить размер экрана" onClick={() => void removeBreakpoint()}><Trash2 /></Button>}</div></div>}
    {error != null && <p role="alert" className="rounded-lg border border-destructive p-3 text-sm">
      {isApiError(error) && error.status === 409
        ? "Появился новый снапшот страницы. Проверьте дерево версий перед сохранением. Ваши правки сохранены в форме."
        : "Не удалось сохранить дизайн. Проверьте значения и повторите запрос."}
    </p>}
    {parentId && tab !== "brand" && <>
      {parent.isLoading && <p role="status" className="text-sm text-muted-foreground">Загружаем значения родителя…</p>}
      {parent.isError && !parent.data && <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border p-3 text-sm">
        <p role="status">Не удалось загрузить значения родителя.</p>
        <Button variant="outline" size="sm" onClick={() => void parent.refetch()} disabled={parent.isFetching}>Повторить сравнение</Button>
      </div>}
    </>}
    <fieldset disabled={saving} className="min-w-0 space-y-6"><legend className="sr-only">Настройки дизайна</legend>
      {featureTokens.length > 0 && <details className="rounded-lg border border-border px-4 py-3"><summary className="cursor-pointer text-sm font-medium">Размеры экрана</summary><div className="mt-3 flex flex-wrap items-end gap-3"><div className="space-y-1"><Label htmlFor="breakpoint-name">Название</Label><Input id="breakpoint-name" value={breakpointName} onChange={(event) => setBreakpointName(event.target.value)} placeholder="Планшет" /></div><div className="space-y-1"><Label htmlFor="breakpoint-width">От ширины, px</Label><Input id="breakpoint-width" type="number" min="0" step="1" value={breakpointWidth} onChange={(event) => setBreakpointWidth(Number(event.target.value))} /></div><Button variant="outline" onClick={addBreakpoint} disabled={!breakpointName.trim()}><Plus />Добавить размер</Button></div><p className="mt-3 text-xs text-muted-foreground">Наибольший подходящий порог переопределяет значения фич. Остальные настройки наследуются.</p></details>}
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between"><nav aria-label="Разделы дизайн-системы" className="flex flex-wrap gap-1">{featureGroups.map(([key, name]) => <Button key={key} variant={tab === `feature/${key}` ? "secondary" : "ghost"} onClick={() => setTab(`feature/${key}`)}>{name}</Button>)}<Button variant={tab === "brand" ? "secondary" : "ghost"} onClick={() => setTab("brand")}>Шрифты и бренд</Button></nav>{featureTokens.length > 0 && <Input aria-label="Поиск токена" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Найти настройку" className="sm:max-w-60" />}</div>
      {featureTokens.length === 0 && tab !== "brand" && <p className="py-8 text-center text-sm text-muted-foreground">Закреплённые фичи не объявили настройки дизайна.</p>}
      {tab !== "brand" && <section className="divide-y divide-border" aria-label="Токены фичи">{featureTokens.filter((item) => `feature/${item.featureKey}` === tab && `${item.definition.label} ${item.definition.group}`.toLocaleLowerCase().includes(search.toLocaleLowerCase())).map((item) => {
        const definition = item.definition; const key = `${item.featureKey}/${definition.key}`;
        const override = breakpoint ? breakpoint.featureValues[key] : theme.featureValues[key];
        const value = effectiveFeatureValue(theme, item, breakpointId);
        return <div key={key} className="grid gap-3 py-4 lg:grid-cols-[minmax(10rem,1fr)_minmax(0,2fr)_auto]"><div><p className="text-sm font-medium">{definition.label}</p><p className="text-xs text-muted-foreground">{definition.group} · {override ? "Своё значение" : breakpoint ? "Наследуется" : "Из фичи"}</p><ParentDifference difference={comparison?.feature(item)} /></div><TokenValueEditor id={`feature-${item.featureKey}-${definition.key}`} kind={definition.kind} value={value} onChange={(next) => changeFeature(key, next)} fonts={fonts} disabled={saving} /><Button variant="ghost" size="icon-sm" aria-label={`Сбросить ${definition.label}`} disabled={!override || saving} onClick={() => changeFeature(key)}><RotateCcw /></Button></div>;
      })}</section>}
      {tab === "brand" && <BrandAssetEditor theme={theme} update={update} />}
    </fieldset>
  </div>;
}
