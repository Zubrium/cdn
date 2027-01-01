import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/api";
import { Button } from "@/components/ui/button";
import { useUnsavedChangesGuard } from "@/components/common/page";
import type { FeaturePageConfig } from "@/types";
import type { ShopProposal } from "@/domains/shop/types";
import { ArgumentValueEditor } from "@/pages/site/components/page-editor/FeatureArgumentsEditor";
import { pointerSegment, properties, requiredProperties } from "@/pages/site/components/page-editor/schema";
import { reviewChanges } from "@/domains/shop/review";
import { TreeBindings } from "@/pages/site/TreeBindings";
import { setTreeOverride, updateOwnedPlacement } from "@/pages/site/feature-tree";

export function ProposalEditor({ proposal, onSubmit, busy }: {
  proposal: ShopProposal;
  onSubmit: (config: FeaturePageConfig) => void;
  busy: boolean;
}) {
  const [config, setConfig] = useState(() => structuredClone(proposal.plan.proposed));
  const builds = useQuery({ queryKey: ["site", "feature-builds"], queryFn: ({ signal }) => api.website.featureBuilds(signal) });
  const dirty = JSON.stringify(config) !== JSON.stringify(proposal.plan.proposed);
  useUnsavedChangesGuard(dirty);
  const local = new Set(config.inheritance?.edits.inserts.map((item) => item.placement.id) ?? []);
  const diff = reviewChanges(proposal.plan.original, config);
  const oldLocks = new Map((proposal.plan.original.dependency_lock ?? []).map((p) => [p.key, p]));
  const locks = config.dependency_lock ?? [];
  if (builds.error) return <p role="alert">Не удалось загрузить каталог фич.</p>;
  return <section className="space-y-4 rounded-lg border border-border p-4">
    <h3 className="font-semibold">Предпросмотр конфигурации</h3>
    <ul className="list-disc pl-5 text-sm">{diff.map((line) => <li key={line}>{line}</li>)}</ul>
    <fieldset className="space-y-2"><legend className="font-medium">Библиотеки</legend>
      {locks.map((pin, index) => {
        const choices = (builds.data?.items ?? []).filter((b) => b.key === pin.key && b.manifest.composition.library_api);
        return <label key={pin.key} className="block text-sm">{pin.key} · {oldLocks.get(pin.key)?.version ?? "новая"}
          <select className="mt-1 h-10 w-full rounded-md border border-input bg-background px-2"
            value={pin.digest} onChange={(e) => {
              const build = choices.find((b) => b.digest === e.currentTarget.value);
              if (!build?.manifest.composition.library_api) return;
              const next = structuredClone(config);
              next.dependency_lock![index] = { key: build.key, version: build.version, digest: build.digest, api_version: build.manifest.composition.library_api };
              setConfig(next);
            }}>
            <option value={pin.digest}>{pin.version}</option>
            {choices.filter((b) => b.digest !== pin.digest).map((b) => <option key={b.digest} value={b.digest}>{b.version}</option>)}
          </select>
        </label>;
      })}
      <label className="block text-sm">Добавить библиотеку
        <select className="mt-1 h-10 w-full rounded-md border border-input bg-background px-2" value="" onChange={(e) => {
          const build = builds.data?.items.find((b) => b.id === e.currentTarget.value);
          if (!build?.manifest.composition.library_api) return;
          const next = structuredClone(config);
          next.dependency_lock = [...locks, { key: build.key, version: build.version, digest: build.digest, api_version: build.manifest.composition.library_api }];
          setConfig(next);
        }}><option value="">Выберите версию</option>
          {(builds.data?.items ?? []).filter((b) => b.manifest.composition.library_api && !locks.some((p) => p.key === b.key))
            .map((b) => <option key={b.id} value={b.id}>{b.key} · {b.version}</option>)}
        </select>
      </label>
      {locks.map((pin) => <Button key={pin.key} type="button" variant="outline" size="sm" onClick={() => {
        setConfig({ ...config, dependency_lock: locks.filter((p) => p.key !== pin.key) });
      }}>Удалить {pin.key}</Button>)}
    </fieldset>
    {(config.tree?.placements ?? []).map((placement) => {
      const build = builds.data?.items.find((b) => b.key === placement.feature.key && b.digest === placement.feature.digest);
      const owned = !config.inheritance || local.has(placement.id);
      if (!build) return <p key={placement.id} role="status">{placement.feature.key} · {placement.feature.version}</p>;
      const fields = properties(build.manifest.arguments);
      const required = requiredProperties(build.manifest.arguments);
      return <fieldset key={placement.id} className="space-y-2 rounded-md border border-border p-3">
        <legend className="px-1 text-sm font-medium">{build.name} · {build.version}</legend>
        {!owned && <p className="text-sm text-muted-foreground">Доступные изменения определяет родительский шаблон.</p>}
        <>
          {Object.entries(fields).filter(([key]) => owned ||
            placement.policy.argument_paths.includes("/" + pointerSegment(key)) && Object.hasOwn(placement.arguments, key)
          ).map(([key, schema]) => <ArgumentValueEditor key={key} schema={schema}
            value={placement.arguments[key]} label={schema.title ?? key} required={required.has(key)}
            argumentPath={"/" + pointerSegment(key)}
            preparation={{ featureKey: build.key, featureVersion: build.version, schemaKind: "arguments", fieldPath: "/" + pointerSegment(key) }}
            onChange={(value) => {
              const args = { ...placement.arguments };
              if (value === undefined) delete args[key]; else args[key] = value;
              if (owned) setConfig(updateOwnedPlacement(config, { ...placement, arguments: args }));
              else if (value !== undefined) setConfig(setTreeOverride(config, placement.id, "arguments", "/" + pointerSegment(key), value));
            }} />)}
          {owned && <TreeBindings build={build} value={placement.bindings} onChange={(bindings) =>
            setConfig(updateOwnedPlacement(config, { ...placement, bindings }))} />}
          {!owned && placement.policy.binding_paths.filter((path) =>
            Object.keys(placement.bindings).some((key) => path === "/" + pointerSegment(key))
          ).map((path) => {
            const key = Object.keys(placement.bindings).find((k) => path === "/" + pointerSegment(k))!;
            return <TreeBindings key={path} build={{ ...build, manifest: { ...build.manifest,
              dataInputs: build.manifest.dataInputs.filter((input) => input.key === key) } }}
              value={placement.bindings} onChange={(bindings) => {
                if (bindings[key] !== undefined) setConfig(setTreeOverride(config, placement.id, "bindings", path, bindings[key]));
              }} />;
          })}
        </>
      </fieldset>;
    })}
    <Button type="button" disabled={busy} onClick={() => onSubmit(config)}>Проверить конфигурацию</Button>
  </section>;
}
