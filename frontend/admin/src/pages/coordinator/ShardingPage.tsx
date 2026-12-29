import { useRef, useState, type FormEvent, type ReactNode } from "react";
import { useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/api";
import { useConfirm } from "@/components/common/confirm";
import { EmptyState, ErrorState, PageHeader, TableSkeleton, useDocumentTitle } from "@/components/common/page";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { errorMessage } from "@/lib/errors";
import type { MigrationInput, ShardingPermissions } from "@/domains/sharding/types";

const client = api.coordinator.sharding;
const root = ["coordinator-sharding"] as const;

function QueryView<T>({ query, children }: { query: UseQueryResult<T, Error>; children: (data: T) => ReactNode }) {
  if (query.isPending) return <TableSkeleton rows={3} />;
  if (query.error) return <ErrorState error={query.error} onRetry={() => void query.refetch()} />;
  return <>{children(query.data)}</>;
}

function Rows({ rows }: { rows: Array<Record<string, string | number | boolean>> }) {
  if (!rows.length) return <EmptyState title="Нет записей" />;
  const columns = Object.keys(rows[0]);
  return <div className="overflow-x-auto rounded-md border border-border">
    <table className="w-full text-left text-sm">
      <thead><tr className="border-b border-border bg-muted">{columns.map((key) => <th key={key} className="px-3 py-2 font-medium">{key}</th>)}</tr></thead>
      <tbody>{rows.map((row, i) => <tr key={i} className="border-b border-border last:border-0">{columns.map((key) =>
        <td key={key} className="break-all px-3 py-2">{String(row[key] ?? "—")}</td>)}</tr>)}</tbody>
    </table>
  </div>;
}

function Field({ label, value, onChange, type = "text" }: { label: string; value: string; onChange: (value: string) => void; type?: string }) {
  return <label className="grid gap-1 text-sm font-medium">{label}<Input type={type} value={value}
    onChange={(event) => onChange(event.target.value)} required min={type === "number" ? 0 : undefined} /></label>;
}

export default function ShardingPage() {
  useDocumentTitle("Шарды");
  const permissions = useQuery({ queryKey: [...root, "permissions"], queryFn: ({ signal }) => client.permissions(signal), retry: false });
  return <main className="space-y-5">
    <PageHeader title="Шарды" description="Размещение данных, балансировка и состояние ресурсов Core." />
    <QueryView query={permissions}>{(p) => !p.enabled
      ? <EmptyState title="Шардирование не настроено" description="Включите размещение в конфигурации Core." />
      : <ShardingSections permissions={p} />}</QueryView>
  </main>;
}

function ShardingSections({ permissions: p }: { permissions: ShardingPermissions }) {
  const tabs = [
    ...(p.monitoring.read || p.shards.write ? [{ id: "shards", label: "Шарды" }] : []),
    ...(p.monitoring.read || p.balancing.read ? [{ id: "placement", label: "Размещение" }] : []),
    ...(p.balancing.read ? [{ id: "balancing", label: "Балансировка" }] : []),
    ...(p.resources.read ? [{ id: "resources", label: "Ресурсы" }] : []),
    ...(p.coordinator.read ? [{ id: "pools", label: "Coordinator" }] : []),
    ...(p.audit.read ? [{ id: "audit", label: "Аудит" }] : []),
  ];
  if (!tabs.length) return <EmptyState title="Нет доступа к управлению" />;
  return <Tabs defaultValue={tabs[0].id}>
    <TabsList className="h-auto max-w-full flex-wrap justify-start">{tabs.map((tab) => <TabsTrigger key={tab.id} value={tab.id}>{tab.label}</TabsTrigger>)}</TabsList>
    {tabs.map((tab) => <TabsContent key={tab.id} value={tab.id}>
      {tab.id === "shards" && <Shards monitoring={p.monitoring.read} write={p.shards.write} />}
      {tab.id === "placement" && <Placement monitoring={p.monitoring.read} migrate={p.balancing.write} />}
      {tab.id === "balancing" && <Balancing write={p.balancing.write} />}
      {tab.id === "resources" && <Resources />}
      {tab.id === "pools" && <Pools />}
      {tab.id === "audit" && <Audit />}
    </TabsContent>)}
  </Tabs>;
}

function useOperation() {
  const cache = useQueryClient();
  const confirm = useConfirm();
  const [busy, setBusy] = useState(false);
  async function run(action: () => Promise<void>, title: string) {
    if (busy) return;
    if (!await confirm({ title, description: "Подтвердите изменение состояния инфраструктуры.", destructive: true })) return;
    setBusy(true);
    try {
      await action();
      toast.success("Запрос выполнен");
      await cache.invalidateQueries({ queryKey: root });
    } catch (error) {
      toast.error(errorMessage(error));
      await cache.invalidateQueries({ queryKey: [...root, "permissions"] });
    } finally { setBusy(false); }
  }
  return { busy, run };
}

function Shards({ monitoring, write }: { monitoring: boolean; write: boolean }) {
  const query = useQuery({ queryKey: [...root, "shards"], queryFn: ({ signal }) => client.shards(signal), enabled: monitoring });
  const [id, setID] = useState("");
  const operation = useOperation();
  return <div className="space-y-4">
    {monitoring && <QueryView query={query}>{(data) => <Rows rows={data} />}</QueryView>}
    {write && <div className="grid gap-3 rounded-md border border-border p-4 sm:grid-cols-2">
      <Field label="ID настроенного шарда" value={id} onChange={setID} />
      <div className="flex flex-wrap items-end gap-2">{(["register", "drain", "detach"] as const).map((action) =>
        <Button key={action} type="button" disabled={!id || operation.busy} variant={action === "detach" ? "destructive" : "outline"}
          onClick={() => void operation.run(() => client.changeShard(id, action), { register: "Подключить шард", drain: "Вывести шард", detach: "Отключить шард" }[action])}>
          {{ register: "Подключить", drain: "Вывести", detach: "Отключить" }[action]}
        </Button>)}</div>
    </div>}
  </div>;
}

function Placement({ monitoring, migrate }: { monitoring: boolean; migrate: boolean }) {
  const [module, setModule] = useState("");
  const [namespace, setNamespace] = useState("");
  const [selected, setSelected] = useState<{ module: string; namespace: string } | null>(null);
  const [partition, setPartition] = useState("0");
  const [target, setTarget] = useState("");
  const [receipt, setReceipt] = useState("");
  const pending = useRef<{ fingerprint: string; key: string }>();
  const placement = useQuery({ queryKey: [...root, "placement", selected], queryFn: ({ signal }) => client.placement(selected!.module, selected!.namespace, signal), enabled: monitoring && !!selected });
  const migration = useQuery({ queryKey: [...root, "migration", receipt], queryFn: ({ signal }) => client.migration(receipt, signal), enabled: !!receipt, refetchInterval: (q) => ["finished", "cancelled"].includes(q.state.data?.phase ?? "") ? false : 5000 });
  const operation = useOperation();
  function find(event: FormEvent) { event.preventDefault(); setSelected({ module, namespace }); }
  function submit() {
    if (!selected || !placement.data) return;
    const index = Number(partition);
    const source = placement.data.owners[index];
    if (!Number.isInteger(index) || !source || !target || target === source) { toast.error("Проверьте раздел и целевой шард."); return; }
    const input: MigrationInput = { ...selected, partition: index, generation: placement.data.generation, source, target };
    const fingerprint = JSON.stringify(input);
    if (pending.current?.fingerprint !== fingerprint) pending.current = { fingerprint, key: crypto.randomUUID() };
    const key = pending.current.key;
    void operation.run(async () => {
      const result = await client.migrate(input, key);
      setReceipt(result.migration_id);
      pending.current = undefined;
    }, "Запустить перенос раздела");
  }
  return <div className="space-y-4">
    {!monitoring && <EmptyState title="Нет доступа к карте размещения" description="Для просмотра карты нужен уровень чтения мониторинга." />}
    {monitoring && <form onSubmit={find} className="grid gap-3 sm:grid-cols-3">
      <Field label="Модуль" value={module} onChange={setModule} /><Field label="Namespace" value={namespace} onChange={setNamespace} />
      <Button className="self-end" type="submit">Показать карту</Button>
    </form>}
    {monitoring && selected && <QueryView query={placement}>{(data) => <div className="space-y-3">
      <p className="text-sm text-muted-foreground">{data.strategy}, поколение {data.generation}, разделов {data.partitions}</p>
      <Rows rows={data.owners.map((owner, index) => ({ partition: index, owner }))} />
      {migrate && <div className="grid gap-3 sm:grid-cols-3">
        <Field label="Номер раздела" type="number" value={partition} onChange={setPartition} />
        <Field label="Целевой шард" value={target} onChange={setTarget} />
        <Button className="self-end" disabled={operation.busy} onClick={submit}>Перенести</Button>
      </div>}
    </div>}</QueryView>}
    {receipt && <QueryView query={migration}>{(data) => <Rows rows={[{ id: data.id, phase: data.phase, source: data.source, target: data.target }]} />}</QueryView>}
  </div>;
}

function Balancing({ write }: { write: boolean }) {
  const query = useQuery({ queryKey: [...root, "balancing"], queryFn: ({ signal }) => client.balancing(signal) });
  const operation = useOperation();
  return <QueryView query={query}>{(data) => <div className="flex flex-wrap items-center gap-3">
    <span>Приём автоматических переносов {data.enabled ? "включён" : "приостановлен"}</span>
    {write && <Button disabled={operation.busy} onClick={() => void operation.run(async () => { await client.setBalancing(!data.enabled); }, data.enabled ? "Приостановить балансировку" : "Возобновить балансировку")}>
      {data.enabled ? "Приостановить" : "Возобновить"}
    </Button>}
  </div>}</QueryView>;
}

function Resources() {
  const query = useQuery({ queryKey: [...root, "resources"], queryFn: ({ signal }) => client.resources(signal) });
  return <QueryView query={query}>{(data) => <Rows rows={data} />}</QueryView>;
}
function Pools() {
  const query = useQuery({ queryKey: [...root, "pools"], queryFn: ({ signal }) => client.pools(signal) });
  return <QueryView query={query}>{(data) => <Rows rows={data.map((v) => ({ class_id: v.class_id, healthy: v.healthy, failure: v.failure ?? "" }))} />}</QueryView>;
}
function Audit() {
  const [cursors, setCursors] = useState<Array<{ at: number; id: string }>>([]);
  const cursor = cursors.at(-1);
  const query = useQuery({ queryKey: [...root, "audit", cursor], queryFn: ({ signal }) => client.audit(cursor, signal) });
  return <QueryView query={query}>{(data) => <div className="space-y-3">
    <Rows rows={data} />
    <div className="flex gap-2">
      <Button variant="outline" disabled={!cursors.length} onClick={() => setCursors((v) => v.slice(0, -1))}>Назад</Button>
      <Button variant="outline" disabled={data.length < 50} onClick={() => { const last = data.at(-1); if (last) setCursors((v) => [...v, { at: last.at_us, id: last.id }]); }}>Далее</Button>
    </div>
  </div>}</QueryView>;
}
