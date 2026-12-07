import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { RotateCcw, Save } from "lucide-react";
import { toast } from "sonner";
import { api, isApiError } from "@/api";
import { useAuth } from "@/app/auth";
import { useConfirm } from "@/components/common/confirm";
import { ErrorState, LoadingPage, PageHeader, useDocumentTitle, useUnsavedChangesGuard } from "@/components/common/page";
import { Button } from "@/components/ui/button";
import { DocumentShellTreeEditor } from "./components/DocumentShellTreeEditor";
import { errorMessage } from "@/lib/errors";
import { hasGroupAccess } from "@/lib/permissions";
import { queryKeys } from "@/lib/query-keys";
import { documentShellSchema } from "@/domains/site/document-shell-schema";
import type { SiteDocumentShell, WebsiteDocumentShellPublicationRun } from "@/types";

function standardShell(): SiteDocumentShell {
  return {
    format_version: 1,
    head: [{ kind: "seo" }],
    body: [
      { kind: "element", tag: "main", children: [{ kind: "main_placements" }] },
      { kind: "outside_placements" },
    ],
  };
}

export default function SiteDocumentShellPage() {
  useDocumentTitle("Оболочка сайта");
  const auth = useAuth();
  const canEdit = hasGroupAccess(auth.principal, "features", 2);
  const queryClient = useQueryClient();
  const confirm = useConfirm();
  const query = useQuery({ queryKey: queryKeys.website.documentShell, queryFn: ({ signal }) => api.website.documentShell(signal) });
  const current = query.data;
  const publicationQuery = useQuery({
    queryKey: queryKeys.website.documentShellPublication(current?.published_revision ?? 0),
    queryFn: ({ signal }) => api.website.documentShellPublication(current!.published_revision, signal),
    enabled: Boolean(current && current.published_revision > 0),
  });
  const [configuration, setConfiguration] = useState<SiteDocumentShell>(standardShell);
  const [saving, setSaving] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [retryingRun, setRetryingRun] = useState<string | null>(null);
  const [conflict, setConflict] = useState(false);
  const loaded = useRef<{ digest: string; configJSON: string } | null>(null);
  const saveAttempt = useRef<{ fingerprint: string; key: string } | null>(null);
  const publishAttempt = useRef<{ fingerprint: string; key: string } | null>(null);
  const retryAttempts = useRef(new Map<string, string>());
  const dirty = Boolean(current && JSON.stringify(configuration) !== JSON.stringify(current.configuration));
  const guard = useUnsavedChangesGuard(dirty, undefined, { description: "Несохранённая структура оболочки будет потеряна." });
  const validation = documentShellSchema.safeParse(configuration);

  useEffect(() => {
    if (!current || loaded.current?.digest === current.draft_digest) return;
    const incomingJSON = JSON.stringify(current.configuration);
    if (!loaded.current || JSON.stringify(configuration) === loaded.current.configJSON) {
      setConfiguration(current.configuration);
      setConflict(false);
    } else {
      setConflict(true);
    }
    loaded.current = { digest: current.draft_digest, configJSON: incomingJSON };
    saveAttempt.current = null;
  }, [current, configuration]);

  const handleSave = async () => {
    if (!current || !validation.success || !dirty || saving) return;
    setSaving(true);
    setConflict(false);
    const fingerprint = `${current.draft_revision}:${JSON.stringify(configuration)}`;
    if (!saveAttempt.current || saveAttempt.current.fingerprint !== fingerprint) {
      saveAttempt.current = { fingerprint, key: `document-shell-save:${crypto.randomUUID()}` };
    }
    try {
      const saved = await api.website.saveDocumentShell(current.draft_revision, configuration, saveAttempt.current.key);
      loaded.current = { digest: saved.draft_digest, configJSON: JSON.stringify(saved.configuration) };
      setConfiguration(saved.configuration);
      setConflict(false);
      queryClient.setQueryData(queryKeys.website.documentShell, saved);
      toast.success(`Черновик оболочки сохранён · ревизия ${saved.draft_revision}`);
    } catch (error) {
      if (isApiError(error) && error.status === 409) {
        setConflict(true);
        toast.error("Черновик изменён в другом сеансе. Загрузите актуальную версию после проверки изменений.");
      } else {
        toast.error(errorMessage(error));
      }
    } finally {
      setSaving(false);
    }
  };

  const handlePublish = async () => {
    if (!current || !canEdit || dirty || saving || publishing || current.draft_revision < 1) return;
    const fingerprint = `${current.draft_revision}:${current.published_revision}`;
    if (!publishAttempt.current || publishAttempt.current.fingerprint !== fingerprint) {
      publishAttempt.current = { fingerprint, key: `document-shell-publish:${crypto.randomUUID()}` };
    }
    setPublishing(true);
    try {
      const accepted = await api.website.publishDocumentShell(current.draft_revision, current.published_revision, publishAttempt.current.key);
      publishAttempt.current = null;
      loaded.current = { digest: accepted.shell.draft_digest, configJSON: JSON.stringify(accepted.shell.configuration) };
      queryClient.setQueryData(queryKeys.website.documentShell, accepted.shell);
      setConfiguration(accepted.shell.configuration);
      queryClient.setQueryData(queryKeys.website.documentShellPublication(accepted.publication.revision), accepted.publication);
      const failed = accepted.publication.runs.filter((run) => run.state === "failed").length;
      if (failed) toast.error(`Публикация оболочки: ошибок по локалям — ${failed}. Проверьте цели и повторите неудачные запуски.`);
      else toast.success(`Публикация оболочки запущена для ${accepted.publication.runs.length} локалей.`);
    } catch (error) {
      if (isApiError(error) && error.status === 409) {
        setConflict(true);
        toast.error("Состояние оболочки изменилось. Обновите данные и проверьте опубликованную ревизию.");
      } else {
        toast.error(errorMessage(error));
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.website.documentShell });
      void queryClient.invalidateQueries({ queryKey: ["website", "document-shell", "publication"] });
    } finally {
      setPublishing(false);
    }
  };

  const handleRetryPublication = async (run: WebsiteDocumentShellPublicationRun) => {
    if (!current || !canEdit || run.state !== "failed" || !run.run_id || retryingRun) return;
    const attemptKey = `${run.revision}:${run.run_id}`;
    if (!retryAttempts.current.has(attemptKey)) retryAttempts.current.set(attemptKey, `document-shell-retry:${crypto.randomUUID()}`);
    setRetryingRun(run.run_id);
    try {
      const updated = await api.website.retryDocumentShellPublication(run.revision, current.draft_revision, run.run_id, retryAttempts.current.get(attemptKey)!);
      const queryKey = queryKeys.website.documentShellPublication(run.revision);
      queryClient.setQueryData(queryKey, (previous: { revision: number; digest: string; runs: WebsiteDocumentShellPublicationRun[] } | undefined) => previous
        ? { ...previous, runs: previous.runs.map((item) => item.run_id === updated.run_id ? updated : item) }
        : { revision: updated.revision, digest: updated.digest, runs: [updated] });
      toast.success(`Повторный запуск для ${updated.locale} отправлен.`);
    } catch (error) {
      toast.error(errorMessage(error));
      void publicationQuery.refetch();
    } finally {
      setRetryingRun(null);
    }
  };

  const reload = async () => {
    if (dirty && !(await confirm({ title: "Загрузить актуальный черновик?", description: "Несохранённые изменения оболочки будут заменены.", confirmLabel: "Загрузить", destructive: true }))) return;
    const result = await query.refetch();
    if (result.data) {
      setConfiguration(result.data.configuration);
      loaded.current = { digest: result.data.draft_digest, configJSON: JSON.stringify(result.data.configuration) };
      setConflict(false);
      saveAttempt.current = null;
    }
  };

  if (query.isLoading && !current) return <LoadingPage label="Загружаем оболочку сайта…" />;
  if (query.error && !current) return <ErrorState error={query.error} title="Не удалось загрузить оболочку сайта" onRetry={() => void query.refetch()} />;
  if (!current) return <ErrorState error={new Error("Сервер не вернул конфигурацию оболочки.")} title="Оболочка сайта недоступна" onRetry={() => void query.refetch()} />;

  const publicationRuns = publicationQuery.data?.runs ?? [];
  const hasUntrackedFailure = publicationRuns.some((run) => run.state === "failed" && !run.run_id);
  const canStartPublication = canEdit && !dirty && !saving && !publishing && current.draft_revision > 0 &&
    (current.draft_revision > current.published_revision || hasUntrackedFailure ||
      current.published_revision > 0 && !publicationQuery.isLoading && publicationRuns.length === 0);
  return <>
    {guard.dialog}
    <div className="page-grid px-4 py-6 sm:px-6 lg:px-8">
      <PageHeader title="Оболочка сайта" description="Общая структура HTML-документа для всех страниц. SEO каждой страницы заполняется в её настройках; CSP, runtime и обязательные блоки управляются системой." actions={<>
        <span className="rounded-md border border-border px-3 py-2 text-xs text-muted-foreground">Черновик #{current.draft_revision} · опубликовано #{current.published_revision}</span>
        <Button type="button" variant="outline" disabled={!dirty || saving} onClick={() => void reload()}>Обновить</Button>
        <Button type="button" disabled={!canEdit || !dirty || !validation.success || saving} onClick={() => void handleSave()}><Save aria-hidden="true" />{saving ? "Сохраняем…" : "Сохранить черновик"}</Button>
        {canStartPublication && <Button type="button" variant="outline" disabled={!canStartPublication} onClick={() => void handlePublish()}><RotateCcw aria-hidden="true" />{publishing ? "Запускаем…" : current.draft_revision > current.published_revision ? "Опубликовать" : "Повторить запуск"}</Button>}
      </>} />
      {conflict && <div role="alert" className="mb-4 rounded-lg border border-warning/40 bg-warning/5 p-3 text-sm">Черновик обновлён в другом сеансе. Ваши изменения сохранены локально; сравните их и нажмите «Обновить», чтобы загрузить серверную версию.</div>}
      {query.error && <div role="status" className="mb-4 rounded-lg border border-warning/40 p-3 text-sm text-warning">Не удалось обновить состояние с сервера. Показана последняя загруженная ревизия.</div>}
      {current.published_revision > 0 && <section className="mb-4 space-y-3 rounded-xl border border-border bg-card p-4 sm:p-5" aria-label="Состояние публикации оболочки">
        <div className="flex flex-wrap items-start justify-between gap-3"><div><h2 className="text-base font-semibold">Публикация ревизии #{current.published_revision}</h2><p className="mt-1 text-sm text-muted-foreground">Каждый настроенный route переключается отдельно после успешной сборки; действующий artifact сохраняется до Router CAS.</p></div>
          <Button type="button" variant="outline" size="sm" disabled={publicationQuery.isFetching} onClick={() => void publicationQuery.refetch()}><RotateCcw aria-hidden="true" />Обновить статус</Button>
        </div>
        {publicationQuery.isLoading && <p role="status" className="text-sm text-muted-foreground">Загружаем результаты по настроенным целям…</p>}
        {publicationQuery.error && <div role="alert" className="rounded-md border border-warning/40 bg-warning/5 p-3 text-sm">Не удалось загрузить результаты публикации. Предыдущие artifacts остаются активны; проверьте соединение и обновите статус.</div>}
        {!publicationQuery.isLoading && !publicationQuery.error && publicationRuns.length === 0 && <p className="text-sm text-muted-foreground">Для опубликованной ревизии пока нет durable запусков. Используйте «Повторить запуск».</p>}
        {publicationRuns.map((run) => <article key={run.run_id || `${run.locale}-${run.error_code}`} className="rounded-lg border border-border p-3">
          <div className="flex flex-wrap items-center justify-between gap-3"><div><h3 className="font-medium">{run.locale} · {run.state}</h3>{run.error_code && <p className="mt-1 text-sm text-destructive">Код ошибки: <code>{run.error_code}</code></p>}</div>
            {run.state === "failed" && run.run_id && <Button type="button" size="sm" variant="outline" disabled={!canEdit || retryingRun !== null} onClick={() => void handleRetryPublication(run)}><RotateCcw aria-hidden="true" />{retryingRun === run.run_id ? "Повторяем…" : "Повторить неудачные цели"}</Button>}
          </div>
          {run.targets.length > 0 && <ul className="mt-3 grid gap-2 sm:grid-cols-2" aria-label={`Цели ${run.locale}`}>
            {run.targets.map((target) => <li key={`${target.route_id}-${target.locale}`} className="min-w-0 rounded-md bg-muted/40 p-2 text-sm"><span className="font-medium">{target.state}</span><code className="mt-1 block break-all text-xs text-muted-foreground">{target.route_id}</code>{target.error_code && <span className="mt-1 block text-xs text-destructive">{target.error_code}</span>}</li>)}
          </ul>}
        </article>)}
      </section>}
      <DocumentShellTreeEditor configuration={configuration} onChange={setConfiguration} disabled={!canEdit || saving} />
    </div>
  </>;
}
