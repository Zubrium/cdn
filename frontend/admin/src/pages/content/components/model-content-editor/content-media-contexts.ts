import { api } from "@/api";
import type { ModelContentPlacement, ModelContentWorkspace, WebsitePage } from "@/types";

export interface ContentMediaPageContext {
  snapshotId: string;
  placements: ModelContentPlacement[];
}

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

export async function loadContentMediaPageContexts(
  workspace: ModelContentWorkspace,
  signal: AbortSignal,
): Promise<ContentMediaPageContext[]> {
  if (!workspace.dataModel) return [];
  const pages = (await allPages(signal)).filter((page) =>
    page.lifecycle_state === "active" && page.latest_snapshot_id && page.latest_snapshot_state === "ready",
  );
  const contexts: ContentMediaPageContext[] = [];
  for (const page of pages) {
    const projection = await api.contentEngine.pageSelections(page.id, workspace.locale, workspace, signal);
    if (projection.pageId !== page.id || projection.pageSnapshotId !== page.latest_snapshot_id) {
      throw new Error(`Изменилась структура страницы «${page.name}». Обновите список профилей медиа.`);
    }
    contexts.push({ snapshotId: projection.pageSnapshotId, placements: projection.placements });
  }
  return contexts;
}
