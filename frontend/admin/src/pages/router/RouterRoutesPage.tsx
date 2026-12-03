import { useEffect, useMemo, useState } from "react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDownToLine, FileUp, Plus, RefreshCw, Route, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/api";
import { ErrorState, EmptyState, PageHeader, useDocumentTitle } from "@/components/common/page";
import { useConfirm } from "@/components/common/confirm";
import { useAuth } from "@/app/auth";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { MediaPickerDialog } from "@/domains/media/MediaPickerDialog";
import { buildRouterTarget } from "@/domains/router/route-target";
import type { AccessGroup, ContentLocaleConfig, FormSchema, RouterPublicOperation, RouterRoute, RouterRouteMatch, RouterRouteTarget } from "@/types";
import { errorMessage } from "@/lib/errors";
import { hasGroupAccess } from "@/lib/permissions";

// Keep the infinite-query cache shape separate from the simple route list
// used by form publication and placement editors under the shared prefix.
const routesKey = ["router", "routes", "paged"] as const;
type RouteDraft = {
  path: string;
  match: RouterRouteMatch;
  targetKind: "core-file" | "static-site-artifact" | "public.form-upload" | "public.form-session" | "public.form-submit";
  file: { id: string; original_filename?: string } | null;
  defaultLocale: string;
  configuredLocales: string[];
  localeTargets: Array<{ locale: string; file: { id: string; original_filename?: string } | null }>;
  accessGroup: string;
  fileSetID: string;
  maxBytes: string;
  allowedContentTypes: string[];
  disposition?: "inline" | "attachment";
  bindForm: boolean;
  formID: string;
  schemaVersion: number;
};

const emptyDraft = (): RouteDraft => ({
  path: "/",
  match: "exact",
  targetKind: "core-file",
  file: null,
  defaultLocale: "",
  configuredLocales: [],
  localeTargets: [],
  accessGroup: "",
  fileSetID: "",
  maxBytes: "",
  allowedContentTypes: [],
  disposition: undefined,
  bindForm: false,
  formID: "",
  schemaVersion: 0,
});

const publicFormOperations = new Set(["public.form-session", "public.form-upload", "public.form-submit"]);

function canEditTarget(route: RouterRoute): boolean {
  return route.target.kind === "core-file" || route.target.kind === "static-site-artifact" || (route.target.kind === "registered-operation" && route.match === "exact" && publicFormOperations.has(route.target.operation_id));
}

function targetLabel(target: RouterRouteTarget): string {
  if (target.kind === "registered-operation") {
    if (target.operation_id === "public.form-upload") return "Загрузка файла формы через Loader · POST";
    if (target.operation_id === "public.form-session") return "Сессия формы · GET/POST/DELETE";
    if (target.operation_id === "public.form-submit") return "Отправка формы · POST";
    return `Операция · ${target.operation_id}`;
  }
  if (target.kind === "core-file") return `Файл Core · GET/HEAD · ${target.file_id}`;
  return `Артефакт статической страницы · ${target.locale_targets.length} локали · по умолчанию ${target.default_locale}`;
}

function targetDetails(target: RouterRouteTarget): string | null {
  if (target.kind === "static-site-artifact") {
    return `Локали: ${target.locale_targets.map((item) => item.locale).join(" · ")}`;
  }
  if (target.kind !== "registered-operation") return null;
  const config = target.operation_config;
  const form = typeof config.form === "object" && config.form !== null ? config.form as Record<string, unknown> : config;
  const binding = typeof form.form_id === "string"
    ? ` · форма ${form.form_id} · схема v${typeof form.schema_version === "number" ? form.schema_version : "?"}`
    : "";
  if (target.operation_id === "public.form-session" || target.operation_id === "public.form-submit") return binding || null;
  if (target.operation_id !== "public.form-upload") return null;
  const group = typeof config.access_group === "string" ? config.access_group : "—";
  const maxBytes = typeof config.max_bytes === "number" && Number.isSafeInteger(config.max_bytes)
    ? `${config.max_bytes.toLocaleString("ru-RU")} байт`
    : "—";
  const fileSet = typeof config.file_set_id === "string" ? ` · набор ${config.file_set_id}` : "";
  return `Группа ${group} · максимум ${maxBytes}${fileSet}${binding}`;
}

function targetIcon(target: RouterRouteTarget) {
  return target.kind === "registered-operation" ? <FileUp className="size-4" /> : <ArrowDownToLine className="size-4" />;
}

export function RouteDialog({
  open,
  route,
  groups,
  operations,
  operationsLoading,
  operationsError,
  onRetryOperations,
  onClose,
  onSave,
  saving,
}: {
  open: boolean;
  route: RouterRoute | null;
  groups: AccessGroup[];
  operations: RouterPublicOperation[];
  operationsLoading: boolean;
  operationsError: boolean;
  onRetryOperations: () => void;
  onClose: () => void;
  onSave: (draft: RouteDraft) => Promise<void>;
  saving: boolean;
}) {
  const [draft, setDraft] = useState<RouteDraft>(() => emptyDraft());
  const updateDraft = (patch: Partial<RouteDraft>) => setDraft((current) => ({ ...current, ...patch }));
  const [pickerOpen, setPickerOpen] = useState(false);
  const [pickerLocale, setPickerLocale] = useState<string | null>(null);
  const openFilePicker = (locale?: string) => {
    if (draft.targetKind !== "core-file" && draft.targetKind !== "static-site-artifact") return;
    setPickerLocale(locale ?? null);
    setPickerOpen(true);
  };
  const localeConfig = useQuery<ContentLocaleConfig>({
    queryKey: ["content", "locales"],
    queryFn: ({ signal }) => api.contentEngine.localeConfig(signal),
    enabled: open && draft.targetKind === "static-site-artifact",
  });
  const writableGroups = useMemo(() => groups.filter((group) => group.active && group.level >= 2), [groups]);
  const fileSets = useInfiniteQuery({
    queryKey: ["media", "file-sets", "router-upload"],
    queryFn: ({ pageParam, signal }) => api.media.fileSets({ limit: 50, cursor: pageParam ?? undefined }, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
    enabled: open && draft.targetKind === "public.form-upload",
  });
  const availableFileSets = useMemo(
    () => fileSets.data?.pages.flatMap((page) => page.items) ?? [],
    [fileSets.data],
  );
  const uploadOperation = operations.find((operation) => operation.id === "public.form-upload");
  const sessionOperation = operations.find((operation) => operation.id === "public.form-session");
  const submitOperation = operations.find((operation) => operation.id === "public.form-submit");
  const requiresFormBinding = draft.targetKind === "public.form-session" || draft.targetKind === "public.form-submit" ||
    (draft.targetKind === "public.form-upload" && draft.bindForm);
  const schemas = useInfiniteQuery({
    queryKey: ["router", "forms"],
    queryFn: ({ pageParam, signal }) => api.formsEngine.schemas(pageParam ?? undefined, 100, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
    enabled: open && requiresFormBinding,
  });
  const formSchemas: FormSchema[] = useMemo(() => schemas.data?.pages.flatMap((page) => page.items) ?? [], [schemas.data]);

  const formBindingEditor = <div className="space-y-3 rounded-md border border-border p-3">
    <p className="text-xs leading-5 text-muted-foreground">Операция фиксирует форму и версию схемы на сервере. Посетитель не может выбрать другую форму.</p>
    {schemas.isLoading && <p role="status" className="text-xs text-muted-foreground">Загружаем формы…</p>}
    {schemas.error && <p role="alert" className="text-xs text-destructive">Список схем недоступен; ID формы и версию можно ввести вручную. <button type="button" className="underline underline-offset-2" onClick={() => void schemas.refetch()}>Повторить</button></p>}
    <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_9rem]">
      <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">UUID формы</span><Input required maxLength={36} value={draft.formID} onChange={(event) => updateDraft({ formID: event.currentTarget.value.trim() })} placeholder="UUID формы" /></label>
      <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">Версия схемы</span><Input type="number" min={1} step={1} required value={draft.schemaVersion || ""} onChange={(event) => updateDraft({ schemaVersion: Number(event.currentTarget.value) })} /></label>
    </div>
    <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">Выбрать из схем</span><select className="h-11 w-full rounded-md border border-input bg-background px-3" value={draft.formID ? `${draft.formID}:${draft.schemaVersion}` : ""} disabled={schemas.isLoading} onChange={(event) => { const [formID, version] = event.currentTarget.value.split(":"); updateDraft({ formID, schemaVersion: Number(version) }); }}><option value="">Выберите доступную схему</option>{draft.formID && !formSchemas.some((schema) => schema.id === draft.formID && schema.version === draft.schemaVersion) && <option value={`${draft.formID}:${draft.schemaVersion}`}>{draft.formID} · v{draft.schemaVersion} · сохранённый маршрут</option>}{formSchemas.map((schema) => <option key={schema.id} value={`${schema.id}:${schema.version}`}>{schema.key} · v{schema.version}</option>)}</select></label>
    {schemas.hasNextPage && <Button type="button" size="sm" variant="outline" loading={schemas.isFetchingNextPage} onClick={() => void schemas.fetchNextPage()}>Загрузить ещё формы</Button>}
  </div>;

  useEffect(() => {
    if (!open) return;
    const base = emptyDraft();
    if (route) {
      base.path = route.path;
      base.match = route.match === "prefix" ? "prefix" : "exact";
      if (route.target.kind === "core-file") {
        base.targetKind = route.target.kind;
        base.file = { id: route.target.file_id };
        base.disposition = route.target.disposition;
      } else if (route.target.kind === "static-site-artifact") {
        base.targetKind = route.target.kind;
        base.defaultLocale = route.target.default_locale;
        base.configuredLocales = route.target.locale_targets.map((item) => item.locale);
        base.localeTargets = route.target.locale_targets.map((item) => ({ locale: item.locale, file: { id: item.artifact_manifest_file_id } }));
      } else if (route.target.kind === "registered-operation" && publicFormOperations.has(route.target.operation_id)) {
        const config = route.target.operation_config;
        base.targetKind = route.target.operation_id as RouteDraft["targetKind"];
        const form = typeof config.form === "object" && config.form !== null ? config.form as Record<string, unknown> : config;
        base.formID = typeof form.form_id === "string" ? form.form_id : "";
        base.schemaVersion = typeof form.schema_version === "number" ? form.schema_version : 0;
        if (route.target.operation_id === "public.form-upload") {
          base.accessGroup = typeof config.access_group === "string" ? config.access_group : "";
          base.fileSetID = typeof config.file_set_id === "string" ? config.file_set_id : "";
          base.maxBytes = typeof config.max_bytes === "number" ? String(config.max_bytes) : base.maxBytes;
          base.allowedContentTypes = Array.isArray(config.allowed_content_types) ? config.allowed_content_types.filter((item: unknown): item is string => typeof item === "string") : [];
          base.bindForm = config.form !== undefined;
        }
      }
    }
    setDraft(base);
  }, [open, route]);

  useEffect(() => {
    if (!open || draft.targetKind !== "static-site-artifact" || !localeConfig.data) return;
    setDraft((current) => {
      if (current.targetKind !== "static-site-artifact") return current;
      const existing = new Map(current.localeTargets.map((item) => [item.locale, item.file]));
      const localeTargets = localeConfig.data.locales.map((locale) => ({ locale, file: existing.get(locale) ?? null }));
      const defaultLocale = localeConfig.data.locales.includes(current.defaultLocale)
        ? current.defaultLocale
        : localeConfig.data.default_locale;
      if (current.configuredLocales.join("\u0000") === localeConfig.data.locales.join("\u0000") &&
        current.defaultLocale === defaultLocale && JSON.stringify(current.localeTargets) === JSON.stringify(localeTargets)) return current;
      return { ...current, configuredLocales: localeConfig.data.locales, defaultLocale, localeTargets };
    });
  }, [open, draft.targetKind, localeConfig.data]);

  const target = buildRouterTarget(draft, operations);
  const selectedLocaleManifest = pickerLocale
    ? draft.localeTargets.find((item) => item.locale === pickerLocale)?.file
    : null;
  const initialPickerSelection = selectedLocaleManifest?.id
    ? [selectedLocaleManifest.id]
    : !pickerLocale && draft.file?.id
      ? [draft.file.id]
      : [];
  const localeCatalogReady = draft.targetKind !== "static-site-artifact" || Boolean(localeConfig.data && !localeConfig.error && !localeConfig.isLoading);
  const canSave = Boolean(draft.path.startsWith("/") && target && localeCatalogReady && !saving);

  return <>
    <Dialog open={open} onOpenChange={(next) => !next && !saving && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{route ? "Изменить цель маршрута" : "Новый публичный маршрут"}</DialogTitle>
          <DialogDescription>
            {route ? "Путь маршрута останется прежним. Изменение цели применяется с проверкой текущей ревизии." : "Маршрут становится доступен на настроенном публичном listener после сохранения."}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">Путь</span><Input required maxLength={2048} value={draft.path} disabled={Boolean(route)} onChange={(event) => updateDraft({ path: event.currentTarget.value })} placeholder="/uploads/document.pdf" /></label>
          {!route && <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">Сопоставление пути</span><select className="h-11 w-full rounded-md border border-input bg-background px-3" value={draft.match} onChange={(event) => updateDraft({ match: event.currentTarget.value as RouteDraft["match"] })}><option value="exact">Точное совпадение</option><option value="prefix" disabled={draft.targetKind !== "static-site-artifact"}>Префикс пути</option></select></label>}
          <fieldset className="space-y-2"><legend className="text-sm font-medium">Цель</legend>
            <div className="grid gap-2 sm:grid-cols-2">
              <button type="button" disabled={Boolean(route && route.match === "prefix")} title={route?.match === "prefix" ? "Для публичного файла нужен exact-маршрут" : undefined} className={`min-h-11 rounded-md border px-3 text-left text-sm disabled:cursor-not-allowed disabled:opacity-50 ${draft.targetKind === "core-file" ? "border-primary bg-accent" : "border-border"}`} onClick={() => setDraft((current) => ({ ...current, targetKind: "core-file", match: "exact", file: current.targetKind === "core-file" ? current.file : null }))}>Файл Core</button>
              <button type="button" className={`min-h-11 rounded-md border px-3 text-left text-sm ${draft.targetKind === "static-site-artifact" ? "border-primary bg-accent" : "border-border"}`} onClick={() => setDraft((current) => ({ ...current, targetKind: "static-site-artifact", file: null, defaultLocale: current.defaultLocale || localeConfig.data?.default_locale || "", configuredLocales: current.configuredLocales.length ? current.configuredLocales : localeConfig.data?.locales ?? [], localeTargets: current.localeTargets.length ? current.localeTargets : (localeConfig.data?.locales ?? []).map((locale) => ({ locale, file: null })) }))}>Артефакт статической страницы</button>
              {!route && <>
                <button type="button" disabled={!uploadOperation?.methods.includes("POST")} title={!uploadOperation?.methods.includes("POST") ? "Операция загрузки недоступна в этой сборке" : undefined} className={`min-h-11 rounded-md border px-3 text-left text-sm disabled:cursor-not-allowed disabled:opacity-50 ${draft.targetKind === "public.form-upload" ? "border-primary bg-accent" : "border-border"}`} onClick={() => { if (!uploadOperation?.methods.includes("POST")) return; setDraft((current) => ({ ...current, targetKind: "public.form-upload", match: "exact", maxBytes: current.maxBytes || String(Math.min(uploadOperation.max_request_bytes, 10 * 1024 * 1024)) })); }}>Загрузка файла</button>
                <button type="button" disabled={!sessionOperation} title={!sessionOperation ? "Операция сессии недоступна в этой сборке" : undefined} className={`min-h-11 rounded-md border px-3 text-left text-sm disabled:cursor-not-allowed disabled:opacity-50 ${draft.targetKind === "public.form-session" ? "border-primary bg-accent" : "border-border"}`} onClick={() => sessionOperation && setDraft((current) => ({ ...current, targetKind: "public.form-session", match: "exact" }))}>Сессия формы</button>
                <button type="button" disabled={!submitOperation?.methods.includes("POST")} title={!submitOperation ? "Операция отправки недоступна в этой сборке" : undefined} className={`min-h-11 rounded-md border px-3 text-left text-sm disabled:cursor-not-allowed disabled:opacity-50 ${draft.targetKind === "public.form-submit" ? "border-primary bg-accent" : "border-border"}`} onClick={() => submitOperation && setDraft((current) => ({ ...current, targetKind: "public.form-submit", match: "exact" }))}>Отправка формы</button>
              </>}
            </div>
          </fieldset>
          {operationsLoading && <p role="status" className="text-xs text-muted-foreground">Загружаем возможности Router…</p>}
          {operationsError && <p role="alert" className="text-xs text-destructive">Не удалось загрузить возможности Router. <button type="button" className="underline underline-offset-2" onClick={onRetryOperations}>Повторить</button></p>}
          {!operationsLoading && !operationsError && !uploadOperation?.methods.includes("POST") && !sessionOperation && !submitOperation && <p role="status" className="text-xs text-muted-foreground">Публичные операции недоступны в этой сборке Router.</p>}
          {draft.targetKind === "static-site-artifact" ? <div className="space-y-3 rounded-md border border-border p-3">
            <p className="text-xs leading-5 text-muted-foreground">Укажите готовый manifest для каждой локали сайта. Router выдаёт только документ и assets, перечисленные в выбранном manifest.</p>
            {localeConfig.isLoading && <p role="status" className="text-xs text-muted-foreground">Загружаем каталог локалей…</p>}
            {localeConfig.error && <p role="alert" className="text-xs text-destructive">Каталог локалей недоступен. <button type="button" className="underline underline-offset-2" onClick={() => void localeConfig.refetch()}>Повторить</button></p>}
            {localeConfig.data && <>
              <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">Локаль по умолчанию</span><select required className="h-11 w-full rounded-md border border-input bg-background px-3" value={draft.defaultLocale} onChange={(event) => updateDraft({ defaultLocale: event.currentTarget.value })}>{localeConfig.data.locales.map((locale) => <option key={locale} value={locale}>{locale}</option>)}</select></label>
              <div className="space-y-2" aria-label="Manifest по локалям">{draft.localeTargets.map((item) => <div key={item.locale} className="flex flex-col gap-2 rounded-md border border-border p-3 sm:flex-row sm:items-center"><div className="min-w-0 flex-1"><p className="text-sm font-medium">{item.locale}</p><p className="truncate text-xs text-muted-foreground">{item.file ? item.file.original_filename || item.file.id : "Manifest не выбран"}</p></div><Button type="button" variant="outline" className="min-h-11" onClick={() => openFilePicker(item.locale)}>{item.file ? `Заменить manifest · ${item.locale}` : `Выбрать manifest · ${item.locale}`}</Button></div>)}</div>
            </>}
          </div> : draft.targetKind === "public.form-upload" ? <div className="space-y-3 rounded-md border border-border p-3">
            <p className="text-xs leading-5 text-muted-foreground">Файл создаётся приватным. Размер и тип содержимого ограничиваются настройками этого маршрута.</p>
            {draft.bindForm && formBindingEditor}
            <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">Группа доступа для нового файла</span><select className="h-11 w-full rounded-md border border-input bg-background px-3" value={draft.accessGroup} onChange={(event) => updateDraft({ accessGroup: event.currentTarget.value })}><option value="">Выберите группу</option>{writableGroups.map((group) => <option key={group.key} value={group.key}>{group.key}</option>)}</select></label>
            <div className="space-y-1.5"><label htmlFor="router-upload-file-set" className="text-sm"><span className="text-muted-foreground">Набор для поиска · необязательно</span></label><select id="router-upload-file-set" className="h-11 w-full rounded-md border border-input bg-background px-3" value={draft.fileSetID} onChange={(event) => updateDraft({ fileSetID: event.currentTarget.value })}><option value="">Не добавлять в набор</option>{availableFileSets.map((set) => <option key={set.id} value={set.id}>{set.name} · {set.namespace}</option>)}</select><p className="text-xs leading-5 text-muted-foreground">Набор служит только для поиска и не открывает файлы посетителям.</p>{fileSets.isLoading && <p role="status" className="text-xs text-muted-foreground">Загружаем наборы файлов…</p>}{!fileSets.isLoading && !fileSets.error && availableFileSets.length === 0 && <p className="text-xs text-muted-foreground">Нет доступных наборов файлов.</p>}{fileSets.error && <p role="alert" className="text-xs text-destructive">Не удалось загрузить наборы файлов. <button type="button" className="underline underline-offset-2" onClick={() => void fileSets.refetch()}>Повторить</button></p>}{fileSets.hasNextPage && <Button type="button" size="sm" variant="outline" disabled={fileSets.isFetchingNextPage} loading={fileSets.isFetchingNextPage} onClick={() => void fileSets.fetchNextPage()}>Загрузить ещё наборы</Button>}</div>
            <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">Максимальный размер, байт</span><Input type="number" min={1} max={uploadOperation?.max_request_bytes ?? 0} required disabled={!uploadOperation} value={draft.maxBytes} onChange={(event) => updateDraft({ maxBytes: event.currentTarget.value })} /><span className="block text-xs text-muted-foreground">Предел операции: {uploadOperation?.max_request_bytes.toLocaleString("ru-RU") ?? "недоступен"} байт</span></label>
            <fieldset className="space-y-2"><legend className="text-sm text-muted-foreground">Разрешённые типы</legend>{(uploadOperation?.allowed_content_types ?? []).map((contentType) => <label className="flex min-h-9 items-center gap-2 text-sm" key={contentType}><input type="checkbox" checked={draft.allowedContentTypes.includes(contentType)} onChange={(event) => {
              const checked = event.currentTarget.checked;
              setDraft((current) => ({
                ...current,
                allowedContentTypes: checked
                  ? [...current.allowedContentTypes, contentType]
                  : current.allowedContentTypes.filter((value) => value !== contentType),
              }));
            }} /><span>{contentType}</span></label>)}{uploadOperation && uploadOperation.allowed_content_types.length === 0 && <p className="text-xs text-muted-foreground">Нет разрешённых типов файлов.</p>}</fieldset>
            <label className="flex min-h-10 items-center gap-2 text-sm"><input type="checkbox" checked={draft.bindForm} onChange={(event) => updateDraft({ bindForm: event.currentTarget.checked })} /><span>Использовать как вложение формы</span></label>
            {draft.bindForm && !draft.fileSetID && <p role="status" className="text-xs text-muted-foreground">Для вложения формы выберите набор файлов.</p>}
            {(!uploadOperation || !uploadOperation.methods.includes("POST") || !draft.accessGroup || !Number.isSafeInteger(Number(draft.maxBytes)) || Number(draft.maxBytes) < 1 || Number(draft.maxBytes) > uploadOperation.max_request_bytes || draft.allowedContentTypes.length === 0 || draft.allowedContentTypes.some((type) => !uploadOperation.allowed_content_types.includes(type))) && <p role="alert" className="text-xs text-destructive">Выберите группу, допустимый лимит и хотя бы один тип из списка операции.</p>}
          </div> : requiresFormBinding ? formBindingEditor : <div className="space-y-2">
            <p className="text-xs leading-5 text-muted-foreground">Exact GET-маршрут открывает один выбранный файл посетителям. ID файла задаётся здесь и не выбирается посетителем; проверка права чтения Router выполняется сервером.</p>
            {draft.targetKind === "core-file" && <label className="block space-y-1.5 text-sm" htmlFor="router-file-disposition">
              <span className="text-muted-foreground">Режим отдачи файла</span>
              <select id="router-file-disposition" required className="h-11 w-full rounded-md border border-input bg-background px-3" value={draft.disposition ?? ""} onChange={(event) => {
                const value = event.currentTarget.value;
                updateDraft({ disposition: value === "inline" || value === "attachment" ? value : undefined });
              }}>
                <option value="" disabled>Выберите режим выдачи</option>
                <option value="inline">inline — показывать в браузере</option>
                <option value="attachment">attachment — скачивать файл</option>
              </select>
              <span className="block text-xs leading-5 text-muted-foreground">inline применяется только к изображениям, видео, аудио и PDF. HTML, SVG и неизвестные типы всегда скачиваются.</span>
            </label>}
            {draft.targetKind === "core-file" ? (draft.file ? <div className="flex items-center gap-3 rounded-md border border-border p-3"><span className="min-w-0 flex-1 truncate text-sm">{draft.file.original_filename || draft.file.id}</span><Button type="button" variant="outline" onClick={() => openFilePicker()}>Выбрать файл</Button></div> : <Button type="button" variant="outline" className="min-h-11" onClick={() => openFilePicker()}>Выбрать файл из Core</Button>) : null}
          </div>}
        </div>
        <DialogFooter><Button type="button" variant="outline" onClick={onClose} disabled={saving}>Отмена</Button><Button type="button" disabled={!canSave} loading={saving} onClick={() => void onSave(draft)}>{route ? "Сохранить цель" : "Создать маршрут"}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
    <MediaPickerDialog open={pickerOpen} onClose={() => setPickerOpen(false)} initialSelected={initialPickerSelection} onSelect={(items) => setDraft((current) => pickerLocale && current.targetKind === "static-site-artifact"
      ? { ...current, localeTargets: current.localeTargets.map((item) => item.locale === pickerLocale ? { ...item, file: items[0] ?? null } : item) }
      : { ...current, file: items[0] ?? null })} title={pickerLocale ? `Выбрать manifest · ${pickerLocale}` : "Выбрать файл для маршрута"} />
  </>;
}

export default function RouterRoutesPage() {
  useDocumentTitle("Публичные маршруты");
  const { principal } = useAuth();
  const canWrite = hasGroupAccess(principal, "router_routes", 2);
  const queryClient = useQueryClient();
  const confirm = useConfirm();
  const [dialogRoute, setDialogRoute] = useState<RouterRoute | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [cleanupOpen, setCleanupOpen] = useState(false);
  const [cleanupConfirmation, setCleanupConfirmation] = useState("");
  const [cleanupProgress, setCleanupProgress] = useState<{ removedRoutes: number; removedReceipts: number; remainingRoutes: number; remainingReceipts: number } | null>(null);
  const routes = useInfiniteQuery({
    queryKey: routesKey,
    queryFn: ({ pageParam, signal }) => api.router.routes.list({ limit: 100, cursor: pageParam ?? undefined }, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
  });
  const routeItems = useMemo(() => routes.data?.pages.flatMap((page) => page.items) ?? [], [routes.data]);
  const cleanupPreview = useQuery({
    queryKey: [...routesKey, "cleanup-preview"],
    queryFn: ({ signal }) => api.router.routes.cleanupPreview(signal),
    enabled: cleanupOpen,
    staleTime: 0,
  });
  const groups = useQuery({ queryKey: ["access", "groups"], queryFn: ({ signal }) => api.principals.groups(signal) });
  const operations = useQuery({ queryKey: ["router", "operations"], queryFn: ({ signal }) => api.router.operations.list(signal) });
  const publicOperations = operations.data?.items ?? [];
  const save = useMutation({
    mutationFn: async (draft: RouteDraft) => {
      const target = buildRouterTarget(draft, publicOperations);
      if (!target) throw new Error("Проверьте цель маршрута");
      if (target.kind === "registered-operation") {
        const message = target.operation_id === "public.form-upload"
          ? "Посетители смогут загружать файлы через Loader в выбранную приватную группу; для формы также фиксируются сессия, схема и FileSet."
          : "Посетители смогут создавать или отправлять ответы только для закреплённой формы и версии схемы.";
        if (!(await confirm({ title: "Включить публичную операцию?", description: message, confirmLabel: "Включить маршрут" }))) return null;
      } else {
        const artifact = target.kind === "static-site-artifact";
        if (!(await confirm({ title: artifact ? "Опубликовать артефакт статической страницы?" : "Опубликовать файл по маршруту?", description: artifact ? "Посетители смогут получить документ и только assets, объявленные в выбранном static-page-artifact/v1 manifest. Других файлов маршрут не открывает." : "Любой посетитель, который знает адрес, сможет получить выбранный файл через этот маршрут.", confirmLabel: "Сделать доступным" }))) return null;
      }
      if (dialogRoute) return api.router.routes.replaceTarget(dialogRoute.id, target, dialogRoute.revision);
      return api.router.routes.create({ path: draft.path.trim(), match: draft.match, target }, `router:${crypto.randomUUID()}`);
    },
    onSuccess: async (route) => {
      if (!route) return;
      await queryClient.invalidateQueries({ queryKey: routesKey });
      setDialogOpen(false);
      setDialogRoute(null);
      toast.success(dialogRoute ? "Цель маршрута обновлена" : "Маршрут создан");
    },
    onError: (error) => toast.error(errorMessage(error)),
  });
  const remove = useMutation({
    mutationFn: async (route: RouterRoute) => {
      if (!(await confirm({ title: "Удалить публичный маршрут?", description: `${route.path} перестанет обслуживаться Router.`, confirmLabel: "Удалить маршрут", destructive: true }))) return false;
      await api.router.routes.delete(route.id, route.revision);
      return true;
    },
    onSuccess: async (removed) => { if (removed) { await queryClient.invalidateQueries({ queryKey: routesKey }); toast.success("Маршрут удалён"); } },
    onError: (error) => toast.error(errorMessage(error)),
  });
  const clearAll = useMutation({
    mutationFn: async (inventory: string) => {
      let token = inventory;
      let removedRoutes = 0;
      let removedReceipts = 0;
      let result = await api.router.routes.clearBatch(token);
      for (;;) {
        removedRoutes += result.route_count;
        removedReceipts += result.idempotency_receipt_count;
        setCleanupProgress({
          removedRoutes, removedReceipts,
          remainingRoutes: result.remaining_route_count,
          remainingReceipts: result.remaining_idempotency_receipt_count,
        });
        if (result.complete) return { route_count: removedRoutes, idempotency_receipt_count: removedReceipts };
        if (result.route_count + result.idempotency_receipt_count === 0 || result.next_token === token) {
          throw new Error("Очистка не продвинулась; обновите оценку и повторите операцию");
        }
        token = result.next_token;
        result = await api.router.routes.clearBatch(token);
      }
    },
    onSuccess: async (result) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: routesKey }),
        queryClient.invalidateQueries({ queryKey: [...routesKey, "cleanup-preview"] }),
      ]);
      setCleanupOpen(false);
      setCleanupConfirmation("");
      setCleanupProgress(null);
      toast.success(`Удалено маршрутов: ${result.route_count}; квитанций: ${result.idempotency_receipt_count}`);
    },
    onError: (error) => {
      const progress = cleanupProgress;
      toast.error(progress && (progress.removedRoutes > 0 || progress.removedReceipts > 0)
        ? `Операция остановилась после удаления ${progress.removedRoutes} маршрутов и ${progress.removedReceipts} квитанций. Остаток: ${progress.remainingRoutes} маршрутов и ${progress.remainingReceipts} квитанций. ${errorMessage(error)}`
        : errorMessage(error));
      if (cleanupOpen) void cleanupPreview.refetch();
    },
  });
  const openCreate = () => { setDialogRoute(null); setDialogOpen(true); };

  return <div className="page-grid">
    <PageHeader title="Публичные маршруты" description="Настроенные маршруты обслуживаются публичным listener. Файловые цели становятся доступны посетителям только через явно сохранённый маршрут." actions={<Button type="button" variant="outline" onClick={() => void routes.refetch()} loading={routes.isFetching}><RefreshCw />Обновить</Button>} />
    {canWrite && <div className="flex flex-col-reverse justify-between gap-2 sm:flex-row sm:items-center"><Button type="button" variant="outline" className="min-h-11" onClick={() => { setCleanupConfirmation(""); setCleanupProgress(null); setCleanupOpen(true); }}><Trash2 />Очистить все маршруты</Button><Button type="button" className="min-h-11" onClick={openCreate}><Plus />Новый маршрут</Button></div>}
    {routes.isLoading ? <p role="status" className="py-8 text-center text-sm text-muted-foreground">Загружаем маршруты…</p> : routes.error ? <ErrorState error={routes.error} title="Не удалось загрузить маршруты" onRetry={() => void routes.refetch()} /> : routeItems.length === 0 ? <EmptyState icon={Route} title="Маршрутов пока нет" description={canWrite ? "Создайте точный маршрут для файла или явный маршрут загрузки через Loader." : "Маршруты появятся здесь после настройки администратором."} /> : <div className="overflow-hidden rounded-lg border border-border bg-card"><div className="divide-y divide-border">{routeItems.map((route) => <article key={route.id} className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center"><div className="min-w-0 flex-1"><div className="flex flex-wrap items-center gap-2"><h2 className="break-all font-mono text-sm font-medium">{route.path}</h2><Badge variant={route.state === "active" ? "secondary" : "outline"}>{route.state}</Badge><Badge variant="outline">{route.match}</Badge></div><p className="mt-1 flex items-center gap-2 break-all text-xs text-muted-foreground">{targetIcon(route.target)}<span>{targetLabel(route.target)}</span></p>{targetDetails(route.target) && <p className="mt-1 break-all text-2xs text-muted-foreground">{targetDetails(route.target)}</p>}<p className="mt-1 text-2xs text-muted-foreground">Ревизия {route.revision}</p></div>{canWrite && <div className="flex shrink-0 gap-2">{canEditTarget(route) && <Button type="button" variant="outline" size="sm" className="h-11 sm:h-9" onClick={() => { setDialogRoute(route); setDialogOpen(true); }}>Изменить цель</Button>}<Button type="button" variant="ghost" size="icon" aria-label={`Удалить маршрут ${route.path}`} disabled={remove.isPending} onClick={() => void remove.mutateAsync(route)}><Trash2 className="size-4" /></Button></div>}</article>)}</div></div>}
    {routes.hasNextPage && <div className="flex justify-center"><Button type="button" variant="outline" loading={routes.isFetchingNextPage} disabled={routes.isFetchingNextPage} onClick={() => void routes.fetchNextPage()}>Загрузить ещё маршруты</Button></div>}
    <RouteDialog open={dialogOpen} route={dialogRoute} groups={groups.data ?? []} operations={publicOperations} operationsLoading={operations.isLoading} operationsError={Boolean(operations.error)} onRetryOperations={() => void operations.refetch()} saving={save.isPending} onClose={() => { setDialogOpen(false); setDialogRoute(null); }} onSave={(draft) => save.mutateAsync(draft).then(() => undefined)} />
    <Dialog open={cleanupOpen} onOpenChange={(open) => { setCleanupOpen(open); if (!open) setCleanupConfirmation(""); }}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Очистить все маршруты Router?</DialogTitle>
          <DialogDescription>Операция удаляет маршруты и их квитанции идемпотентности атомарными порциями. После очистки маршруты нужно создать заново. Домены и CORS настраиваются на внешнем proxy.</DialogDescription>
        </DialogHeader>
        {cleanupProgress && <p role="status" className="rounded-md border border-border bg-muted/30 p-3 text-sm">Удалено: {cleanupProgress.removedRoutes} маршрутов и {cleanupProgress.removedReceipts} квитанций. Осталось: {cleanupProgress.remainingRoutes} маршрутов и {cleanupProgress.remainingReceipts} квитанций.</p>}
        {cleanupPreview.isLoading ? <p role="status" className="py-4 text-sm text-muted-foreground">Проверяем текущий набор маршрутов…</p> : cleanupPreview.error ? <ErrorState error={cleanupPreview.error} title="Не удалось получить оценку очистки" onRetry={() => void cleanupPreview.refetch()} /> : cleanupPreview.data && <div className="space-y-3 rounded-md border border-border bg-muted/30 p-4 text-sm">
          <p>Маршрутов: <strong>{cleanupPreview.data.route_count}</strong></p>
          <p>Квитанций идемпотентности: <strong>{cleanupPreview.data.idempotency_receipt_count}</strong></p>
          {!cleanupPreview.data.can_clear && cleanupPreview.data.route_count + cleanupPreview.data.idempotency_receipt_count > 0 && <p role="alert" className="text-destructive">Настроенный Core batch не допускает ни одной записи для удаления. Набор не изменён.</p>}
          {cleanupPreview.data.route_count + cleanupPreview.data.idempotency_receipt_count > cleanupPreview.data.max_atomic_records && <p>Набор будет очищен несколькими атомарными batch по {cleanupPreview.data.max_atomic_records} записей; прогресс будет показан здесь.</p>}
          {cleanupPreview.data.route_count + cleanupPreview.data.idempotency_receipt_count === 0 && <p>Набор уже пуст.</p>}
        </div>}
        <label htmlFor="router-clear-confirmation" className="space-y-1.5 text-sm font-medium">
          <span>Для подтверждения введите <code className="rounded bg-muted px-1 py-0.5">CLEAR ALL ROUTER ROUTES</code></span>
          <Input id="router-clear-confirmation" className="min-h-11" autoComplete="off" value={cleanupConfirmation} onChange={(event) => setCleanupConfirmation(event.currentTarget.value)} aria-describedby="router-clear-confirmation-help" />
        </label>
        <p id="router-clear-confirmation-help" className="text-xs text-muted-foreground">Очистка выполнится только для точно показанной оценки; если набор изменился, сервер отклонит запрос без удаления.</p>
        <DialogFooter>
          <Button type="button" variant="outline" disabled={clearAll.isPending} onClick={() => setCleanupOpen(false)}>Отмена</Button>
          <Button type="button" variant="destructive" loading={clearAll.isPending} disabled={!cleanupPreview.data?.can_clear || cleanupPreview.isFetching || cleanupConfirmation !== "CLEAR ALL ROUTER ROUTES" || cleanupPreview.data.route_count + cleanupPreview.data.idempotency_receipt_count === 0} onClick={() => cleanupPreview.data && clearAll.mutate(cleanupPreview.data.token)}>Очистить набор</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>;
}
