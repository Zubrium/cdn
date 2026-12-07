import { useEffect, useState } from "react";
import { ArrowDown, ArrowLeft, ArrowUp, ChevronRight, GripVertical, Plus } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/api";
import { useDocumentTitle } from "@/components/common/page";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import { SortableItem, SortableList } from "@/components/ui/sortable-list";
import { MediaPickerDialog } from "@/domains/media/MediaPickerDialog";
import type { PageCustomFields, SiteMetadataOverride, SitePage, SitePlacement } from "@/types";
import { availablePlacementBuilds, groupFeatureBuilds } from "./feature-builds";
import { selectedFeatures } from "./feature-selection";
import { useSiteWorkspace } from "./SiteWorkspace";
import { siteContextQuery } from "./site-query";
import { emptyPageCustomFields } from "@/domains/site/page-custom-fields";
import { PageCustomFieldsEditor } from "./components/PageCustomFieldsEditor";

type PageTab = "features" | "seo" | "custom-fields";

export default function PageDetailPage() {
  const { pageId = "" } = useParams();
  const { config, metadata, updateMetadata, update } = useSiteWorkspace();
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const page = config.pages.find((item) => item.id === pageId);
  useDocumentTitle(page?.name ?? "Страница");
  const snapshotId = searchParams.get("snapshot") ?? "";
  const listPath = `/site/pages${siteContextQuery(snapshotId, searchParams.get("page_id") ?? "")}`;
  const requestedTab = searchParams.get("tab");
  const tab: PageTab = requestedTab === "seo" || requestedTab === "custom-fields" ? requestedTab : "features";
  const [seoImagePicker, setSeoImagePicker] = useState(false);
  const [newBuildId, setNewBuildId] = useState("");
  const buildsQuery = useQuery({ queryKey: ["site", "feature-builds"], queryFn: ({ signal }) => api.website.featureBuilds(signal) });
  const selected = selectedFeatures(config);
  const availableBuilds = availablePlacementBuilds(buildsQuery.data?.items ?? [], selected);
  const buildGroups = groupFeatureBuilds(availableBuilds);

  useEffect(() => {
    setNewBuildId("");
  }, [pageId]);

  if (!page) {
    return <div className="flex h-full items-center justify-center p-6 text-center">
      <div>
        <h1 className="text-xl font-semibold">Страница не найдена</h1>
        <p className="mt-2 text-sm text-muted-foreground">Возможно, она была удалена из рабочей копии.</p>
        <Button asChild variant="outline" className="mt-5 min-h-11"><Link to={listPath}><ArrowLeft />К страницам</Link></Button>
      </div>
    </div>;
  }

  const changeTab = (next: PageTab) => {
    const params = new URLSearchParams(searchParams);
    if (next === "features") params.delete("tab");
    else params.set("tab", next);
    setSearchParams(params, { replace: true });
  };
  const changePage = (patch: Partial<SitePage>) => update((current) => ({
    ...current,
    pages: current.pages.map((item) => item.id === page.id ? { ...item, ...patch } : item),
  }));
  const pageMetadata = metadata.pages?.[page.id] ?? {};
  const changeMetadata = (key: keyof SiteMetadataOverride, value?: string | boolean) => updateMetadata((current) => {
    const pages = { ...(current.pages ?? {}) };
    const next = { ...(pages[page.id] ?? {}) };
    if (value === undefined || value === "") delete next[key];
    else Object.assign(next, { [key]: value });
    if (Object.keys(next).length) pages[page.id] = next;
    else delete pages[page.id];
    return { ...current, pages };
  });
  const changeCustomFields = (customFields: PageCustomFields) => updateMetadata((current) => {
    const pages = { ...(current.pages ?? {}) };
    pages[page.id] = { ...(pages[page.id] ?? {}), customFields };
    return { ...current, pages };
  });
  const addFeature = () => {
    const build = availableBuilds.find((item) => item.id === newBuildId);
    if (!build || build.manifest.kind !== "placement") {
      toast.error("Выберите фичу из реестра.");
      return;
    }
    const placement: SitePlacement = {
      id: crypto.randomUUID(),
      build: { featureKey: build.key, version: build.version },
      slot: build.manifest.slots[0] ?? "main",
      arguments: {},
    };
    changePage({ placements: [...page.placements, placement] });
    setNewBuildId("");
    const params = new URLSearchParams(searchParams);
    navigate(`/site/pages/${page.id}/features/${placement.id}${params.size ? `?${params}` : ""}`);
  };
  const moveFeature = (index: number, direction: -1 | 1) => {
    const target = index + direction;
    if (target < 0 || target >= page.placements.length) return;
    const placements = [...page.placements];
    [placements[index], placements[target]] = [placements[target]!, placements[index]!];
    changePage({ placements });
  };
  const reorderFeatures = (orderedIDs: string[]) => {
    const byID = new Map(page.placements.map((placement) => [placement.id, placement]));
    const placements = orderedIDs.flatMap((id) => {
      const placement = byID.get(id);
      return placement ? [placement] : [];
    });
    if (placements.length === page.placements.length) changePage({ placements });
  };

  return <div className="h-full overflow-y-auto bg-background">
    <div className="mx-auto w-full max-w-5xl px-4 py-5 sm:px-7 sm:py-7">
      <Link to={listPath} className="inline-flex min-h-11 items-center gap-2 text-sm text-muted-foreground hover:text-foreground"><ArrowLeft className="size-4" />Все страницы</Link>

      <header className="mt-3 border-b border-border pb-5">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0 flex-1">
            <p className="text-xs text-muted-foreground">Страница</p>
            <input
              className="mt-1 block w-full min-w-0 rounded-sm border-0 bg-transparent p-0 text-2xl font-semibold tracking-tight outline-none focus-visible:ring-2 focus-visible:ring-ring"
              aria-label="Название страницы"
              maxLength={120}
              value={page.name}
              onChange={(event) => changePage({ name: event.currentTarget.value })}
            />
          </div>
        </div>
      </header>

      <nav aria-label="Разделы страницы" className="flex flex-wrap gap-1 border-b border-border py-3">
        {([["features", "Фичи"], ["seo", "SEO"], ["custom-fields", "Поля страницы"]] as const).map(([value, label]) => <button key={value} type="button" aria-current={tab === value ? "page" : undefined} className={`min-h-11 rounded-md px-3 text-sm font-medium ${tab === value ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`} onClick={() => changeTab(value)}>{label}</button>)}
      </nav>

      {tab === "features" && <section aria-labelledby="page-features-title" className="py-6">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div><h2 id="page-features-title" className="text-lg font-semibold">Фичи страницы</h2><p className="mt-1 text-sm text-muted-foreground">Откройте фичу, чтобы изменить её данные и аргументы.</p></div>
          <div className="flex min-w-0 flex-col gap-2 sm:flex-row">
            <label><span className="sr-only">Фича</span><select className="h-11 min-w-56 rounded-md border border-input bg-background px-3 text-sm" value={newBuildId} onChange={(event) => setNewBuildId(event.currentTarget.value)}><option value="">{buildsQuery.isLoading ? "Загружаем…" : "Добавить фичу"}</option>{buildGroups.map((group) => <optgroup key={group.key} label={group.name}>{group.versions.map((build) => <option key={build.id} value={build.id}>Версия {build.version}</option>)}</optgroup>)}</select></label>
            <Button type="button" className="min-h-11" disabled={!newBuildId} onClick={addFeature}><Plus />Добавить</Button>
          </div>
        </div>
        {page.placements.length === 0 ? <div className="mt-5 border-y border-dashed border-border py-10 text-center text-sm text-muted-foreground">На странице пока нет фич.</div> : <SortableList
          items={page.placements.map((placement) => placement.id)}
          onReorder={reorderFeatures}
          getItemLabel={(id) => {
            const placement = page.placements.find((item) => item.id === id);
            if (!placement) return "фича";
            const itemBuild = buildsQuery.data?.items.find((item) => item.key === placement.build.featureKey && item.version === placement.build.version);
            return `${itemBuild?.name ?? "Неизвестная фича"}, версия ${placement.build.version}`;
          }}
        >
          <ol className="mt-4 divide-y divide-border border-y border-border" aria-label="Порядок фич на странице">
            {page.placements.map((placement, index) => {
              const build = availableBuilds.find((item) => item.key === placement.build.featureKey && item.version === placement.build.version) ?? buildsQuery.data?.items.find((item) => item.key === placement.build.featureKey && item.version === placement.build.version);
              const query = new URLSearchParams(searchParams);
              return <SortableItem key={placement.id} id={placement.id}>{(handle) => <div className="flex min-w-0 items-center gap-1 py-2 sm:gap-2">
                <Button
                  ref={handle.setActivatorNodeRef}
                  type="button"
                  size="icon"
                  variant="ghost"
                  className="size-10 shrink-0 touch-none cursor-grab text-muted-foreground active:cursor-grabbing"
                  aria-label={`Перетащить ${build?.name ?? "фичу"}`}
                  {...handle.attributes}
                  {...handle.listeners}
                ><GripVertical /></Button>
                <Link className="flex min-h-14 min-w-0 flex-1 items-center gap-3 rounded-md px-2 hover:bg-muted/60" to={`/site/pages/${page.id}/features/${placement.id}${query.size ? `?${query}` : ""}`}>
                  <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted text-sm font-medium">{index + 1}</span>
                  <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium">{build?.name ?? "Неизвестная фича"}</span><span className="mt-0.5 block text-xs text-muted-foreground">Версия {placement.build.version} · {placement.slot}</span></span>
                  <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
                </Link>
                <Button type="button" size="icon" variant="ghost" className="size-11" aria-label={`Поднять ${build?.name ?? "фичу"}`} disabled={index === 0} onClick={() => moveFeature(index, -1)}><ArrowUp /></Button>
                <Button type="button" size="icon" variant="ghost" className="size-11" aria-label={`Опустить ${build?.name ?? "фичу"}`} disabled={index === page.placements.length - 1} onClick={() => moveFeature(index, 1)}><ArrowDown /></Button>
              </div>}</SortableItem>;
            })}
          </ol>
        </SortableList>}
      </section>}

      {tab === "seo" && <section className="space-y-5 py-6">
        <div><h2 className="text-lg font-semibold">Поисковое представление</h2><p className="mt-1 text-sm text-muted-foreground">Пустые поля наследуют общие настройки сайта.</p></div>
        <div className="grid max-w-2xl gap-4">
          {([["siteName", "Заголовок страницы"], ["description", "Описание"], ["ogTitle", "Заголовок ссылки"], ["ogDescription", "Описание ссылки"]] as const).map(([key, label]) => <div key={key} className="space-y-1.5"><Label htmlFor={`page-seo-${key}`}>{label}</Label><Input id={`page-seo-${key}`} className="min-h-11" value={pageMetadata[key] ?? ""} onChange={(event) => changeMetadata(key, event.currentTarget.value)} /></div>)}
          <div><Button type="button" variant="outline" className="min-h-11" onClick={() => setSeoImagePicker(true)}>{pageMetadata.ogImageMediaId ? "Заменить изображение ссылки" : "Выбрать изображение ссылки"}</Button>{pageMetadata.ogImageMediaId && <Button type="button" variant="ghost" className="ml-2 min-h-11" onClick={() => changeMetadata("ogImageMediaId")}>Убрать</Button>}</div>
          <label className="flex min-h-11 items-center gap-2 text-sm"><input type="checkbox" className="size-4 accent-primary" checked={pageMetadata.noIndex ?? metadata.noIndex ?? false} onChange={(event) => changeMetadata("noIndex", event.currentTarget.checked)} />Запретить индексацию</label>
          <Button type="button" variant="outline" className="min-h-11 justify-self-start" onClick={() => updateMetadata((current) => { const pages = { ...(current.pages ?? {}) }; delete pages[page.id]; return { ...current, pages }; })}>Наследовать общие настройки</Button>
        </div>
      </section>}

      {tab === "custom-fields" && <div className="max-w-3xl py-6">
        <PageCustomFieldsEditor value={pageMetadata.customFields ?? emptyPageCustomFields()} onChange={changeCustomFields} idPrefix={`page-${page.id}-custom-fields`} />
      </div>}
    </div>

    <MediaPickerDialog open={seoImagePicker} onClose={() => setSeoImagePicker(false)} accept="image" title="Изображение страницы для ссылки" initialSelected={pageMetadata.ogImageMediaId ? [pageMetadata.ogImageMediaId] : []} onSelect={(items) => {
      if (items[0]) changeMetadata("ogImageMediaId", items[0].id);
      setSeoImagePicker(false);
    }} />
  </div>;
}
