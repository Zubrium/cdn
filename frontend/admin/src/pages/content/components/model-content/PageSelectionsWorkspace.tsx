import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/api";
import { useAuth } from "@/app/auth";
import { ErrorState, LoadingPage } from "@/components/common/page";
import { Button } from "@/components/ui/button";
import type { ModelContentDraft } from "./types";
import type { ModelContentWorkspace, WebsitePage } from "@/types";
import { ContentPlacementsPage } from "./ContentPlacementsPage";
import { modelWorkspaceQueryKey } from "../model-content-editor/useModelContentEditorController";

async function allPages(signal: AbortSignal): Promise<WebsitePage[]> {
  const pages: WebsitePage[] = [];
  const seen = new Set<string>();
  let cursor: string | undefined;
  for (let count = 0; count < 100; count += 1) {
    const result = await api.website.pages(cursor, 100, signal);
    pages.push(...result.items);
    if (!result.next_cursor) return pages;
    if (seen.has(result.next_cursor)) throw new Error("Website вернул повторяющийся курсор страниц");
    seen.add(result.next_cursor);
    cursor = result.next_cursor;
  }
  throw new Error("Список страниц превышает допустимый размер");
}

export function PageSelectionsWorkspace({ workspace }: { workspace: ModelContentWorkspace }) {
  const { principal } = useAuth();
  const canWrite = (principal?.group_access.content ?? 0) >= 2;
  const [pageID, setPageID] = useState("");
  const [draft, setDraft] = useState<ModelContentDraft>({ records: workspace.records, selections: [] });
  const queryClient = useQueryClient();
  const pages = useQuery({ queryKey: ["website", "pages", "content-selections"], queryFn: ({ signal }) => allPages(signal) });
  const availablePages = (pages.data ?? []).filter((page) => page.lifecycle_state === "active");
  const selectedPage = availablePages.find((page) => page.id === pageID) ?? availablePages[0];
  const pageSelections = useQuery({
    queryKey: ["content", "page-selections", selectedPage?.id, workspace.locale, workspace.modelRevision],
    queryFn: ({ signal }) => api.contentEngine.pageSelections(selectedPage!.id, workspace.locale, workspace, signal),
    enabled: Boolean(selectedPage?.latest_snapshot_id && selectedPage.latest_snapshot_state === "ready" && workspace.dataModel),
  });
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [savedDraft, setSavedDraft] = useState<ModelContentDraft>({ records: workspace.records, selections: [] });

  useEffect(() => {
    if (!pageSelections.data) return;
    const next = { records: workspace.records, selections: pageSelections.data.selections };
    setDraft(next);
    setSavedDraft(next);
  }, [pageSelections.data, workspace.records]);

  const dirty = JSON.stringify(draft.selections) !== JSON.stringify(savedDraft.selections);
  const pageWorkspace = useMemo((): ModelContentWorkspace | null => {
    if (!selectedPage || !pageSelections.data) return null;
    return {
      ...workspace,
      snapshot: { id: pageSelections.data.pageSnapshotId, page_id: selectedPage.id },
      pageSnapshotId: pageSelections.data.pageSnapshotId,
      pageId: selectedPage.id,
      pageRevision: pageSelections.data.pageRevision,
      pageDigest: pageSelections.data.pageDigest,
      revision: pageSelections.data.revision,
      selectionRevision: pageSelections.data.selectionRevision,
      selections: pageSelections.data.selections,
      placements: pageSelections.data.placements,
    };
  }, [pageSelections.data, selectedPage, workspace]);

  const save = async () => {
    if (!selectedPage || !pageSelections.data || !dirty || saving) return;
    setSaving(true);
    setSaveError("");
    try {
      const updated = await api.contentEngine.savePageSelections(
        selectedPage.id,
        workspace.locale,
        pageSelections.data.revision,
        pageSelections.data.selectionRevision,
        draft.selections,
        `content-page-selection-${crypto.randomUUID()}`,
        workspace,
      );
      queryClient.setQueryData(["content", "page-selections", selectedPage.id, workspace.locale, workspace.modelRevision], updated);
      void queryClient.invalidateQueries({ queryKey: modelWorkspaceQueryKey("", workspace.locale) });
    } catch (error) {
      setSaveError(error instanceof Error ? error.message : "Не удалось сохранить выборы страницы");
    } finally {
      setSaving(false);
    }
  };

  if (pages.isLoading) return <LoadingPage label="Загружаем страницы…" />;
  if (pages.error) return <ErrorState error={pages.error} title="Не удалось загрузить страницы" onRetry={() => void pages.refetch()} />;
  if (availablePages.length === 0) return <section className="border-y border-dashed border-border py-12 text-center"><h2 className="font-medium">Нет активных страниц</h2><p className="mt-1 text-sm text-muted-foreground">Выборы записей появятся после создания страницы и размещения фич с входами данных.</p></section>;

  return <div className="space-y-5">
    <label className="block max-w-xl space-y-1.5 text-sm">
      <span className="font-medium">Страница</span>
      <select aria-label="Страница для выбора записей" className="h-11 w-full rounded-md border border-input bg-background px-3" value={selectedPage?.id ?? ""} onChange={(event) => setPageID(event.currentTarget.value)}>
        {availablePages.map((page) => <option key={page.id} value={page.id}>{page.name}</option>)}
      </select>
    </label>
    {!workspace.dataModel ? <section className="border-y border-dashed border-border py-10 text-sm text-muted-foreground">Сначала создайте модель данных в разделе «Редактор страниц». Выборы будут доступны после добавления в неё сущностей и размещений.</section>
      : selectedPage?.latest_snapshot_state !== "ready" ? <section className="border-y border-dashed border-border py-10 text-sm text-muted-foreground">Последняя структура страницы ещё готовится. Глобальные записи и публикации доступны независимо.</section>
      : pageSelections.isLoading ? <LoadingPage label="Загружаем выборы страницы…" />
        : pageSelections.error ? <ErrorState error={pageSelections.error} title="Не удалось загрузить выборы страницы" onRetry={() => void pageSelections.refetch()} />
          : pageWorkspace && workspace.dataModel && pageSelections.data ? <>
            {pageSelections.data.orphanedSelections.length > 0 && <section role="status" className="rounded-md border border-warning/40 bg-warning/10 p-3 text-sm">
              {pageSelections.data.orphanedSelections.length} сохранённых выборов относятся к placements или входам, которых нет в последней структуре. Они не попадают в runtime и автоматически снова станут активны, если стабильные ID вернутся.
            </section>}
            <div className="flex flex-wrap items-center gap-3">
              {canWrite && <Button type="button" disabled={!dirty || saving} loading={saving} onClick={() => void save()}>{saving ? "Сохранение…" : "Сохранить выборы страницы"}</Button>}
              <span className="text-xs text-muted-foreground">Locale revision {pageSelections.data.revision} · page selection revision {pageSelections.data.selectionRevision}</span>
              {saveError && <p role="alert" className="basis-full text-sm text-destructive">{saveError}</p>}
            </div>
            <ContentPlacementsPage
              model={workspace.dataModel}
              workspace={pageWorkspace}
              draft={draft}
              savedDraft={savedDraft}
              disabled={saving || !canWrite}
              updateDraft={(updater) => setDraft((current) => updater(current))}
            />
          </> : null}
  </div>;
}
