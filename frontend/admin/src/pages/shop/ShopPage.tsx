import { useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/api";
import { useAuth } from "@/app/auth";
import { hasGroupAccess } from "@/lib/permissions";
import { errorMessage } from "@/lib/errors";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PageHeader, useDocumentTitle } from "@/components/common/page";
import type { ShopImport, ShopKind, ShopList, ShopOwner, ShopPolicy, ShopProposal, ShopRelease, ShopSource } from "@/domains/shop/types";
import { ProposalEditor } from "./ProposalEditor";

async function allPages<T>(load: (cursor?: string) => Promise<ShopList<T>>): Promise<T[]> {
  const items: T[] = [];
  const seen = new Set<string>();
  let cursor: string | undefined;
  for (let i = 0; i < 1000; i++) {
    const page = await load(cursor);
    if (!Array.isArray(page.items)) throw new Error("Некорректный ответ каталога");
    items.push(...page.items);
    cursor = page.next_cursor || undefined;
    if (!cursor) return items;
    if (seen.has(cursor)) throw new Error("Повторный указатель каталога");
    seen.add(cursor);
  }
  throw new Error("Каталог превышает допустимый размер");
}
function useShopList<T>(kind: ShopKind, source?: string) {
  return useQuery({
    queryKey: ["shop", kind, source],
    queryFn: ({ signal }) => allPages((cursor) => api.shop.list<T>(kind, cursor, source, signal)),
    refetchInterval: kind === "imports" || kind === "proposals" ? 5000 : false,
  });
}
function patchRange(version: string): { min: string; max: string } | undefined {
  const match = /^(\d+)\.(\d+)\.(\d+)$/.exec(version);
  if (!match) return undefined;
  const minor = Number(match[2]);
  if (!Number.isSafeInteger(minor + 1)) return undefined;
  return { min: version, max: `${match[1]}.${minor + 1}.0` };
}

export default function ShopPage() {
  useDocumentTitle("Магазин фич");
  const { principal } = useAuth();
  const canWrite = hasGroupAccess(principal, "features", 2);
  const client = useQueryClient();
  const keys = useRef(new Map<string, string>());
  const [tab, setTab] = useState<"sources" | "policies" | "imports" | "proposals">("sources");
  const [source, setSource] = useState("");
  const [owner, setOwner] = useState("");
  const [repository, setRepository] = useState("");
  const [interval, setIntervalValue] = useState("3600");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [policyKey, setPolicyKey] = useState("");
  const [policyMin, setPolicyMin] = useState("");
  const [policyMax, setPolicyMax] = useState("");
  const [channel, setChannel] = useState<"stable" | "prerelease">("stable");
  const [enabled, setEnabled] = useState(false);
  const [previewImport, setPreviewImport] = useState(true);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [editing, setEditing] = useState<ShopProposal | null>(null);
  const [transferKey, setTransferKey] = useState("");
  const [transferTo, setTransferTo] = useState("");
  const sources = useShopList<ShopSource>("sources");
  const policies = useShopList<ShopPolicy>("policies");
  const owners = useShopList<ShopOwner>("owners");
  const imports = useShopList<ShopImport>("imports");
  const proposals = useShopList<ShopProposal>("proposals");
  const releases = useQuery({
    queryKey: ["shop", "releases", source], enabled: !!source,
    queryFn: ({ signal }) => allPages<ShopRelease>((cursor) => api.shop.releases(source, cursor, signal)),
    refetchInterval: source ? 15000 : false,
  });
  const run = async (label: string, action: (key: string) => Promise<unknown>) => {
    const key = keys.current.get(label) ?? crypto.randomUUID();
    keys.current.set(label, key);
    setBusy(true); setError(""); setMessage("");
    try {
      await action(key);
      keys.current.delete(label);
      setMessage("Запрос выполнен");
      await client.invalidateQueries({ queryKey: ["shop"] });
      return true;
    } catch (reason) { setError(errorMessage(reason)); return false; }
    finally { setBusy(false); }
  };
  const submitPolicy = () => {
    const old = policies.data?.find((p) => p.key === policyKey);
    const p: ShopPolicy = { key: policyKey, enabled, channel, min_inclusive: policyMin, max_exclusive: policyMax, revision: old?.revision ?? 0 };
    void run("policy/" + JSON.stringify(p), () => api.shop.policy(p, p.revision));
  };
  const loading = sources.isLoading || policies.isLoading || owners.isLoading || imports.isLoading || proposals.isLoading;
  const loadError = sources.error ?? policies.error ?? owners.error ?? imports.error ?? proposals.error;
  const currentOwner = owners.data?.find((o) => o.key === transferKey);
  return <main className="space-y-5 p-4 md:p-6">
    <PageHeader title="Магазин фич" description="Репозитории GitHub, версии и проверяемые обновления страниц." />
    <nav aria-label="Разделы магазина" className="flex flex-wrap gap-2">
      {([["sources", "Источники"], ["policies", "Автообновление"], ["imports", "Импорты"], ["proposals", "Предложения"]] as const).map(([id, label]) =>
        <Button key={id} type="button" variant={tab === id ? "default" : "outline"} aria-pressed={tab === id}
          onClick={() => {
            if (editing && id !== tab && !window.confirm("Закрыть редактор предложения? Несохранённые изменения будут потеряны.")) return;
            if (id !== tab) setEditing(null);
            setTab(id); setError(""); setMessage("");
          }}>{label}</Button>)}
    </nav>
    {loading && <p role="status">Загружаем магазин…</p>}
    {loadError && <p role="alert">{errorMessage(loadError)}</p>}
    {error && <p role="alert" className="text-destructive">{error}</p>}
    {message && <p role="status" className="text-sm text-muted-foreground">{message}</p>}
    {tab === "sources" && <section className="space-y-4">
      {canWrite && <form className="grid gap-3 md:grid-cols-3" onSubmit={(e) => {
        e.preventDefault();
        const seconds = Number(interval);
        if (!Number.isInteger(seconds) || seconds < 60) { setError("Интервал должен быть не меньше 60 секунд"); return; }
        void run("register/" + owner + "/" + repository + "/" + seconds, async (key) => {
          await api.shop.register({ owner, repository, poll_interval_seconds: seconds }, key);
          setOwner(""); setRepository("");
        });
      }}>
        <label className="space-y-1 text-sm">Владелец GitHub<Input required value={owner} onChange={(e) => setOwner(e.target.value)} /></label>
        <label className="space-y-1 text-sm">Репозиторий<Input required value={repository} onChange={(e) => setRepository(e.target.value)} /></label>
        <label className="space-y-1 text-sm">Интервал, секунд<Input type="number" min={60} required value={interval} onChange={(e) => setIntervalValue(e.target.value)} /></label>
        <Button disabled={busy} type="submit">Добавить источник</Button>
      </form>}
      {sources.data?.length === 0 && <p>Источников пока нет.</p>}
      {sources.data?.map((s) => <article key={s.id} className="space-y-2 rounded-lg border border-border p-3">
        <h2 className="font-semibold">{s.github.owner}/{s.github.repository}</h2>
        <p className="text-sm text-muted-foreground">{s.enabled ? "Активен" : "Отключён"} · проверка {new Date(s.next_check).toLocaleString()}</p>
        {s.last_error && <p role="alert" className="text-destructive">{s.last_error}</p>}
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" onClick={() => setSource(s.id)}>Каталог</Button>
          {canWrite && <>
            <Button type="button" disabled={busy || !s.enabled} onClick={() => void run("check/" + s.id, (key) => api.shop.check(s.id, key))}>Проверить</Button>
            <Button type="button" variant="outline" disabled={busy} onClick={() => void run("enable/" + s.id + "/" + s.revision, () => api.shop.enable(s.id, s.revision, !s.enabled))}>{s.enabled ? "Отключить" : "Включить"}</Button>
          </>}
        </div>
      </article>)}
      {source && <section className="space-y-3">
        <h2 className="text-lg font-semibold">Релизы</h2>
        {canWrite && <label className="flex items-center gap-2"><input type="checkbox" checked={previewImport} onChange={(e) => setPreviewImport(e.target.checked)} />Подготовить предложения обновления страниц</label>}
        {releases.isLoading && <p role="status">Загружаем релизы…</p>}
        {releases.error && <p role="alert">{errorMessage(releases.error)}</p>}
        {releases.data?.length === 0 && <p>Опубликованных релизов нет.</p>}
        {releases.data?.map((release) => <article key={release.id} className="space-y-2 rounded-lg border border-border p-3">
          <h3 className="font-medium">{release.tag} {release.prerelease && "· prerelease"}</h3>
          {release.error && <p role="alert">{release.error}</p>}
          {release.features?.map((f) => {
            const blocked = release.blocked?.[f.key + "@" + f.version];
            return <div key={f.key + "@" + f.version} className="flex flex-wrap items-center gap-2">
              <span>{f.key} · {f.version}</span>
              {blocked && <span className="text-destructive">{blocked}</span>}
              {canWrite && <Button type="button" variant="outline" size="sm" disabled={busy || !!blocked}
                onClick={() => void run("import/" + source + "/" + release.id + "/" + f.key + "/" + f.version + "/" + previewImport,
                  (key) => api.shop.importFeature(source, release.id, f.key, f.version, previewImport, key))}>Импортировать</Button>}
            </div>;
          })}
        </article>)}
      </section>}
    </section>}
    {tab === "policies" && <section className="space-y-4">
      <p className="text-sm text-muted-foreground">Автоимпорт создаёт предложения для проверки. Страницы и маршруты автоматически не публикуются.</p>
      {policies.data?.map((p) => <div key={p.key} className="flex flex-wrap items-center gap-2">
        <span>{p.key} · {p.enabled ? "включено" : "выключено"} · [{p.min_inclusive}, {p.max_exclusive})</span>
        {canWrite && <Button variant="outline" size="sm" onClick={() => {
          setPolicyKey(p.key); setPolicyMin(p.min_inclusive); setPolicyMax(p.max_exclusive); setChannel(p.channel); setEnabled(p.enabled);
        }}>Изменить</Button>}
      </div>)}
      {canWrite && <form className="grid gap-3 md:max-w-xl" onSubmit={(e) => { e.preventDefault(); submitPolicy(); }}>
        <label className="text-sm">Ключ фичи<Input required value={policyKey} onChange={(e) => setPolicyKey(e.target.value)} /></label>
        <label className="text-sm">Минимальная версия<Input required value={policyMin} onChange={(e) => {
          setPolicyMin(e.target.value);
          const range = patchRange(e.target.value); if (range) setPolicyMax(range.max);
        }} /></label>
        <label className="text-sm">Верхняя граница, не включительно<Input required value={policyMax} onChange={(e) => setPolicyMax(e.target.value)} /></label>
        <label className="text-sm">Канал<select className="ml-2 h-10 rounded-md border border-input bg-background px-2" value={channel}
          onChange={(e) => setChannel(e.target.value as typeof channel)}><option value="stable">Stable</option><option value="prerelease">Prerelease и stable</option></select></label>
        <label className="flex items-center gap-2"><input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />Автоимпорт</label>
        <Button disabled={busy} type="submit">Сохранить политику</Button>
      </form>}
      {canWrite && <form className="space-y-2 border-t border-border pt-3" onSubmit={(e) => {
        e.preventDefault(); if (!currentOwner || !transferTo || !window.confirm("Передать владение фичей выбранному источнику?")) return;
        void run("transfer/" + currentOwner.key + "/" + transferTo, () => api.shop.transfer(currentOwner.key, currentOwner.source_id, transferTo, currentOwner.revision));
      }}>
        <h2 className="font-medium">Передача владения</h2>
        <label className="block text-sm">Фича<select className="ml-2 h-10 rounded-md border border-input bg-background px-2" value={transferKey} onChange={(e) => setTransferKey(e.target.value)}>
          <option value="">Выберите</option>{owners.data?.map((o) => <option key={o.key}>{o.key}</option>)}</select></label>
        <label className="block text-sm">Новый источник<select className="ml-2 h-10 rounded-md border border-input bg-background px-2" value={transferTo} onChange={(e) => setTransferTo(e.target.value)}>
          <option value="">Выберите</option>{sources.data?.filter((s) => s.id !== currentOwner?.source_id).map((s) => <option key={s.id} value={s.id}>{s.github.owner}/{s.github.repository}</option>)}</select></label>
        <Button type="submit" variant="outline" disabled={busy || !currentOwner || !transferTo}>Передать</Button>
      </form>}
    </section>}
    {tab === "imports" && <section className="space-y-2">
      {imports.data?.length === 0 && <p>Импортов пока нет.</p>}
      {imports.data?.map((i) => <p key={i.id} className="rounded-md border border-border p-3">{i.feature.key} · {i.feature.version} · {i.state} {i.error}</p>)}
    </section>}
    {tab === "proposals" && <section className="space-y-3">
      <p className="text-sm text-muted-foreground">Выберите предложения. Родительские страницы должны быть сохранены первыми. Публикация выполняется отдельно.</p>
      {proposals.data?.length === 0 && <p>Предложений пока нет.</p>}
      {proposals.data?.map((p) => <article key={p.id} className="space-y-2 rounded-lg border border-border p-3">
        <label className="flex items-center gap-2"><input type="checkbox" disabled={!canWrite || p.state !== "review"} checked={selected.has(p.id)}
          onChange={(e) => { const next = new Set(selected); if (e.target.checked) next.add(p.id); else next.delete(p.id); setSelected(next); }} />
          {p.plan.original?.page?.name || p.page_id} · {p.state}</label>
        <p className="text-sm text-muted-foreground">{p.plan.request.key} → {p.plan.request.version}{p.parent_id && " · зависит от родителя"}</p>
        {p.error && <p role="alert">{p.error}</p>}
        {["review", "invalid"].includes(p.state) && p.plan.proposed?.tree?.placements && <Button type="button" variant="outline" size="sm"
          onClick={() => {
            if (editing && !window.confirm("Закрыть текущий редактор? Несохранённые изменения будут потеряны.")) return;
            setEditing(editing?.id === p.id ? null : structuredClone(p));
          }}>{editing?.id === p.id ? "Закрыть" : "Посмотреть и исправить"}</Button>}
        {editing?.id === p.id && <ProposalEditor key={editing.id + "/" + editing.revision} proposal={editing} busy={busy || !canWrite} onSubmit={(candidate) => {
          const revision = editing.revision;
          void run("draft/" + p.id + "/" + JSON.stringify(candidate), (key) => api.shop.draft(p.id, revision, candidate, key))
            .then((ok) => { if (ok) setEditing(null); });
        }} />}
      </article>)}
      {canWrite && <Button type="button" disabled={busy || !selected.size} onClick={() => {
        if (!window.confirm("Создать дочерние снапшоты выбранных страниц?")) return;
        const ids = [...selected];
        void run("apply/" + ids.sort().join("/"), async (key) => { await api.shop.apply(ids, key); setSelected(new Set()); });
      }}>Применить выбранные</Button>}
    </section>}
  </main>;
}
