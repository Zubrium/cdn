import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, isApiError } from "@/api";
import { Button } from "@/components/ui/button";
import { errorMessage } from "@/lib/errors";
import type { FeatureBuild, FeaturePageConfig, WebsitePage, WebsiteSnapshot } from "@/types";
import { rebaseFeaturePage, treeDiff } from "./feature-tree";

type Bundle = Awaited<ReturnType<typeof api.website.featureTreeSnapshot>>;
type Row = {
  page: WebsitePage;
  bundle: Bundle;
  parent: string;
  proposed?: FeaturePageConfig;
  diff: string[];
  status: "preview" | "invalid" | "blocked" | "saved" | "conflict" | "failed";
  message?: string;
};

async function loadPages(signal: AbortSignal): Promise<WebsitePage[]> {
  const pages: WebsitePage[] = [];
  const seen = new Set<string>();
  let cursor: string | undefined;
  do {
    const result = await api.website.pages(cursor, 100, signal);
    pages.push(...result.items);
    cursor = result.next_cursor || undefined;
    if (cursor && seen.has(cursor)) throw new Error("Повторный указатель списка страниц");
    if (cursor) seen.add(cursor);
  } while (cursor);
  return pages;
}

async function readySnapshot(id: string, signal: AbortSignal): Promise<WebsiteSnapshot> {
  for (let attempt = 0; attempt < 120; attempt += 1) {
    const snapshot = await api.website.snapshot(id, signal);
    if (snapshot.state === "ready") return snapshot;
    if (snapshot.state === "failed") throw new Error("Подготовка снапшота завершилась ошибкой");
    await new Promise<void>((resolve, reject) => {
      if (signal.aborted) { reject(new Error("Операция остановлена")); return; }
      const onAbort = () => { window.clearTimeout(timer); reject(new Error("Операция остановлена")); };
      const timer = window.setTimeout(() => { signal.removeEventListener("abort", onAbort); resolve(); }, 1000);
      signal.addEventListener("abort", onAbort, { once: true });
    });
  }
  throw new Error("Истекло время ожидания снапшота");
}

export function FeatureTreeUpdates({ root, builds, onBusy }: { root: Bundle; builds: FeatureBuild[]; onBusy: (busy: boolean) => void }) {
  const client = useQueryClient();
  const controller = useRef<AbortController | null>(null);
  const keys = useRef(new Map<string, string>());
  const [rows, setRows] = useState<Row[] | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => () => controller.current?.abort(), []);
  const setWorking = (value: boolean) => { setBusy(value); onBusy(value); };

  const preview = async () => {
    controller.current?.abort();
    const run = new AbortController(); controller.current = run;
    setWorking(true); setError(""); setRows(null); setSelected(new Set()); keys.current.clear();
    try {
      const pages = (await loadPages(run.signal)).filter((page) => page.lifecycle_state !== "retired" && page.id !== root.config.page.id);
      const bundles = new Map<string, { page: WebsitePage; bundle: Bundle }>();
      for (let offset = 0; offset < pages.length; offset += 8) {
        const batch = pages.slice(offset, offset + 8);
        const loaded = await Promise.all(batch.map(async (page) => ({
          page, bundle: await api.website.featureTreeSnapshot(page.latest_snapshot_id, run.signal),
        })));
        for (const item of loaded) bundles.set(item.page.id, item);
      }
      const result: Row[] = [];
      const visited = new Set([root.config.page.id]);
      const visit = (parent: Bundle, parentConfig: FeaturePageConfig | undefined) => {
        for (const { page, bundle } of bundles.values()) {
          if (bundle.config.inheritance?.parent.page_id !== parent.config.page.id || visited.has(page.id)) continue;
          visited.add(page.id);
          const row: Row = { page, bundle, parent: parent.config.page.id, diff: [], status: "preview" };
          try {
            if (!parentConfig || page.lifecycle_state !== "active" || bundle.snapshot.state !== "ready") throw new Error("Родитель или страница не готовы");
            row.proposed = rebaseFeaturePage(bundle.config, parentConfig, parent.snapshot.id, parent.snapshot.revision, builds);
            row.diff = treeDiff(bundle.config, row.proposed);
          } catch (reason) { row.status = "invalid"; row.message = errorMessage(reason); }
          result.push(row);
          visit(bundle, row.proposed);
        }
      };
      visit(root, root.config);
      setRows(result);
    } catch (reason) { if (!run.signal.aborted) setError(errorMessage(reason)); }
    finally { if (!run.signal.aborted) setWorking(false); }
  };

  const apply = async () => {
    if (!rows || !selected.size || !window.confirm("Создать новые снапшоты выбранных страниц?")) return;
    const run = new AbortController(); controller.current = run;
    setWorking(true); setError("");
    const results = rows.map((row) => ({ ...row }));
    const parents = new Map<string, Bundle>([[root.config.page.id, root]]);
    try {
      for (const row of results) {
        if (run.signal.aborted) break;
        if (!selected.has(row.page.id) || row.status !== "preview") continue;
        const parent = parents.get(row.parent);
        if (!parent) { row.status = "blocked"; row.message = "Родитель не обновлён"; continue; }
        try {
          const config = rebaseFeaturePage(row.bundle.config, parent.config, parent.snapshot.id, parent.snapshot.revision, builds);
          const input = {
            page_id: row.page.id, parent_id: row.bundle.snapshot.id, name: config.page.name,
            expected_revision: row.bundle.snapshot.revision,
            payload: { config, metadata: row.bundle.metadata, designSystem: row.bundle.designSystem },
          };
          const fingerprint = JSON.stringify(input);
          let key = keys.current.get(fingerprint);
          if (!key) { key = "tree-update-" + crypto.randomUUID(); keys.current.set(fingerprint, key); }
          const created = await api.website.createFeatureTreeSnapshot(input, key);
          const ready = await readySnapshot(created.id, run.signal);
          const bundle = await api.website.featureTreeSnapshot(ready.id, run.signal);
          parents.set(row.page.id, bundle);
          row.status = "saved"; row.message = "Создан снапшот " + ready.id;
        } catch (reason) {
          row.status = isApiError(reason) && reason.status === 409 ? "conflict" : "failed";
          row.message = errorMessage(reason);
        }
        setRows(results.map((item) => ({ ...item })));
      }
      setRows(results.map((item) => ({ ...item })));
      setSelected(new Set());
    } finally {
      if (!run.signal.aborted) {
        await client.invalidateQueries({ queryKey: ["site", "website-pages"] });
        await client.invalidateQueries({ queryKey: ["site", "feature-tree-page"] });
        setWorking(false);
      }
    }
  };

  return <section className="space-y-3 rounded-lg border border-border p-3">
    <h2 className="font-semibold">Обновление потомков</h2>
    <p className="text-sm text-muted-foreground">Проверьте изменения и выберите страницы. Обновление выполняется от родителей к детям.</p>
    <Button type="button" variant="outline" disabled={busy} onClick={() => void preview()}>Предпросмотр</Button>
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    {rows?.length === 0 && <p>Потомков нет.</p>}
    {rows?.map((row) => <div key={row.page.id} className="space-y-1 border-t border-border py-2 text-sm">
      <label className="flex items-center gap-2"><input type="checkbox" disabled={busy || row.status !== "preview"} checked={selected.has(row.page.id)}
        onChange={(event) => {
          const next = new Set(selected);
          if (event.currentTarget.checked) next.add(row.page.id); else next.delete(row.page.id);
          setSelected(next);
        }} />{row.page.name} · {row.status}</label>
      {row.diff.length ? <ul className="ml-6 list-disc">{row.diff.map((line) => <li key={line}>{line}</li>)}</ul> : <p className="ml-6 text-muted-foreground">Изменится привязка к родительскому снапшоту.</p>}
      {row.message && <p className="ml-6" role="status">{row.message}</p>}
    </div>)}
    {rows && rows.length > 0 && <Button type="button" disabled={busy || !selected.size} onClick={() => void apply()}>Обновить выбранные</Button>}
  </section>;
}
