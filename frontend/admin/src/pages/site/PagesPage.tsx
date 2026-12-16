import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, FilePlus2, Plus, Search, Trash2 } from "lucide-react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { api } from "@/api";
import { useAuth } from "@/app/auth";
import { ErrorState, useDocumentTitle } from "@/components/common/page";
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input, Label } from "@/components/ui/input";
import type { WebsitePage, WebsitePageRetirement } from "@/types";
import { errorMessage } from "@/lib/errors";
import { hasGroupAccess } from "@/lib/permissions";
import { siteContextQuery } from "./site-query";
import { inheritedFeaturePage, newFeaturePage } from "./feature-tree";

const PAGE_LIST_LIMIT = 100;
const RETIREMENT_POLL_MS = 1000;
const RETIREMENT_POLL_LIMIT = 120;

type CreateAttempt = { fingerprint: string; key: string };

function pageDetailURL(pageID: string, snapshotID: string): string {
  return `/site/pages/${encodeURIComponent(pageID)}${siteContextQuery(snapshotID, pageID)}`;
}

function retirementStateLabel(state: string): string {
  if (state === "queued") return "в очереди";
  if (state === "running") return "выполняется";
  if (state === "succeeded") return "завершено";
  return "требует повтора";
}

function waitForRetirementPoll(signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve();
      return;
    }
    const timer = window.setTimeout(() => {
      signal.removeEventListener("abort", onAbort);
      resolve();
    }, RETIREMENT_POLL_MS);
    const onAbort = () => {
      window.clearTimeout(timer);
      resolve();
    };
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

export default function PagesPage() {
  useDocumentTitle("Страницы");
  const auth = useAuth();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const createRequested = searchParams.get("create") === "1";
  const requestedTemplateID = searchParams.get("template_id") ?? "";
  const canEdit = hasGroupAccess(auth.principal, "features", 2);
  const [search, setSearch] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [templateID, setTemplateID] = useState("");
  const [documentID, setDocumentID] = useState("");
  const [templateEnabled, setTemplateEnabled] = useState(false);
  const [creating, setCreating] = useState(false);
  const createAttempt = useRef<CreateAttempt | null>(null);
  const [retireTarget, setRetireTarget] = useState<WebsitePage | null>(null);
  const [retireJob, setRetireJob] = useState<WebsitePageRetirement | null>(null);
  const [retiring, setRetiring] = useState(false);
  const [retireError, setRetireError] = useState("");
  const retireNotified = useRef("");
  const retireKey = useRef<string | null>(null);
  const retirePoll = useRef<AbortController | null>(null);

  const pages = useInfiniteQuery({
    queryKey: ["site", "website-pages"],
    queryFn: ({ pageParam, signal }) => api.website.pages(pageParam ?? undefined, PAGE_LIST_LIMIT, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => lastPage.next_cursor || undefined,
  });
  const builds = useQuery({ queryKey: ["site", "feature-builds"], queryFn: ({ signal }) => api.website.featureBuilds(signal), enabled: createOpen });
  const allPages = useMemo(() => pages.data?.pages.flatMap((page) => page.items) ?? [], [pages.data]);
  const templates = allPages.filter((page) => page.template_enabled && page.lifecycle_state === "active" && page.latest_snapshot_state === "ready");
  const documents = (builds.data?.items ?? []).filter((build) => build.manifest.composition.ui &&
    build.manifest.composition.document && build.manifest.composition.modes.includes("prerender"));
  const visiblePages = useMemo(() => {
    const query = search.trim().toLocaleLowerCase("ru-RU");
    if (!query) return allPages;
    return allPages.filter((page) => page.name.toLocaleLowerCase("ru-RU").includes(query));
  }, [allPages, search]);

  useEffect(() => () => retirePoll.current?.abort(), []);

  useEffect(() => {
    if (!createRequested) return;
    setName("");
    setTemplateID(requestedTemplateID);
    createAttempt.current = null;
    setCreateOpen(true);
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      next.delete("create");
      next.delete("template_id");
      return next;
    }, { replace: true });
  }, [createRequested, requestedTemplateID, setSearchParams]);

  const openCreate = (selectedTemplate = "") => {
    setName("");
    setTemplateID(selectedTemplate);
    setDocumentID("");
    setTemplateEnabled(false);
    createAttempt.current = null;
    setCreateOpen(true);
  };

  const closeCreate = (open: boolean) => {
    if (creating) return;
    setCreateOpen(open);
    if (!open) {
      setName("");
      setTemplateID("");
      setDocumentID("");
      setTemplateEnabled(false);
      createAttempt.current = null;
    }
  };

  const openRetire = (page: WebsitePage) => {
    if (retiring || page.lifecycle_state === "retired") return;
    retirePoll.current?.abort();
    retireKey.current = `page-retire-${crypto.randomUUID()}`;
    retireNotified.current = "";
    setRetireTarget(page);
    setRetireJob(null);
    setRetireError("");
  };

  const closeRetire = () => {
    if (retiring) return;
    retirePoll.current?.abort();
    retireKey.current = null;
    setRetireTarget(null);
    setRetireJob(null);
    setRetireError("");
  };

  const followRetirement = async (pageID: string, jobID: string, controller: AbortController) => {
    for (let attempt = 0; attempt < RETIREMENT_POLL_LIMIT && !controller.signal.aborted; attempt += 1) {
      const job = await api.website.pageRetirement(pageID, jobID, controller.signal);
      if (controller.signal.aborted) return;
      setRetireJob(job);
      if (job.state === "succeeded") {
        if (retireNotified.current !== jobID) {
          retireNotified.current = jobID;
          await Promise.all([
            queryClient.invalidateQueries({ queryKey: ["site", "website-pages"] }),
            queryClient.invalidateQueries({ queryKey: ["site", "snapshot-choices"] }),
          ]);
          toast.success("Страница выведена из публикации");
        }
        setRetireTarget(null);
        return;
      }
      if (job.state === "retryable_failed") {
        setRetireError("Вывод маршрутов прерван. Устраните причину и повторите действие.");
        return;
      }
      await waitForRetirementPoll(controller.signal);
    }
    if (!controller.signal.aborted) setRetireError("Вывод страницы ещё не завершён. Проверьте состояние позже.");
  };

  const confirmRetire = async () => {
    const target = retireTarget;
    if (!target || retiring) return;
    const controller = new AbortController();
    retirePoll.current?.abort();
    retirePoll.current = controller;
    setRetiring(true);
    setRetireError("");
    try {
      let jobID = target.retirement_job_id;
      if (!jobID || target.lifecycle_state !== "retiring") {
        const key = retireKey.current ?? `page-retire-${crypto.randomUUID()}`;
        retireKey.current = key;
        const job = await api.website.retirePage(target.id, JSON.stringify(target.revision), key);
        jobID = job.id;
        setRetireJob(job);
      }
      await followRetirement(target.id, jobID, controller);
    } catch (error) {
      if (!controller.signal.aborted) {
        const message = errorMessage(error);
        setRetireError(message);
        toast.error(message);
      }
    } finally {
      if (retirePoll.current === controller) retirePoll.current = null;
      setRetiring(false);
    }
  };

  const createPage = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const cleanName = name.trim();
    if (!cleanName || creating) return;
    const selectedTemplate = templates.find((item) => item.id === templateID);
    const document = documents.find((item) => item.id === documentID);
    if (templateID ? !selectedTemplate : !document) return;
    const fingerprint = JSON.stringify([cleanName, templateID, documentID, templateEnabled]);
    if (createAttempt.current?.fingerprint !== fingerprint) {
      createAttempt.current = { fingerprint, key: `page-create-${crypto.randomUUID()}` };
    }
    setCreating(true);
    try {
      const parent = selectedTemplate ? await api.website.featureTreeSnapshot(selectedTemplate.latest_snapshot_id) : null;
      const featureConfig = parent
        ? inheritedFeaturePage(cleanName, parent.config, parent.snapshot.id, parent.snapshot.revision)
        : newFeaturePage(cleanName, document!);
      const page = await api.website.createPage({
        name: cleanName, template_enabled: templateEnabled, feature_config: featureConfig,
      }, createAttempt.current.key);
      if (page.latest_snapshot_state !== "ready") {
        throw new Error("Сервер не подтвердил готовность корневого снапшота страницы.");
      }
      createAttempt.current = null;
      setCreateOpen(false);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["site", "website-pages"] }),
        queryClient.invalidateQueries({ queryKey: ["site", "snapshot-choices"] }),
      ]);
      toast.success("Страница создана");
      navigate(pageDetailURL(page.id, page.latest_snapshot_id));
    } catch (error) {
      toast.error(errorMessage(error));
    } finally {
      setCreating(false);
    }
  };

  if (pages.error) return <ErrorState error={pages.error} title="Не удалось загрузить страницы сайта" onRetry={() => void pages.refetch()} />;


  return <div className="h-full min-h-0 overflow-y-auto bg-background">
    <div className="mx-auto w-full max-w-5xl px-4 py-5 sm:px-7 sm:py-7">
      <header className="flex flex-wrap items-start justify-between gap-4 border-b border-border pb-5">
        <div className="min-w-0"><h1 className="text-2xl font-semibold tracking-tight">Страницы</h1><p className="mt-1 max-w-2xl text-sm leading-6 text-muted-foreground">Страницы создаются отдельно от публичных маршрутов. URL и привязки настраиваются в Router.</p></div>
        <div className="flex flex-wrap gap-2">
          {canEdit && <Button type="button" className="min-h-11" onClick={() => openCreate()}><Plus />Новая страница</Button>}
        </div>
      </header>

      <div className="border-b border-border py-4">
        <label className="relative block min-w-0">
          <span className="sr-only">Поиск страниц по названию</span>
          <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input type="search" className="min-h-11 pl-9" value={search} onChange={(event) => setSearch(event.currentTarget.value)} placeholder="Название страницы" />
        </label>
      </div>

      {pages.isLoading ? <p role="status" className="py-12 text-center text-sm text-muted-foreground">Загружаем страницы…</p> : visiblePages.length === 0 ? <section className="py-16 text-center">
        <h2 className="font-medium">{search ? "Страницы не найдены" : "На этом сайте ещё нет страниц"}</h2>
        <p className="mx-auto mt-1 max-w-lg text-sm leading-6 text-muted-foreground">{search ? "Измените поисковый запрос." : "Создайте пустую страницу или начните с точной текущей ревизии шаблона. Создание не назначает URL и не меняет Router."}</p>
        {canEdit && !search && <Button type="button" className="mt-5 min-h-11" onClick={() => openCreate()}><Plus />Создать страницу</Button>}
      </section> : <div className="divide-y divide-border">
        {visiblePages.map((page) => {
          const lifecycle = page.lifecycle_state === "retired" ? " · выведена" : page.lifecycle_state === "retiring" ? " · выводится" : "";
          const row = <div className="flex min-h-[4.5rem] min-w-0 items-center gap-3 px-1 py-3">
            <span className="flex size-10 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground"><FilePlus2 className="size-4" /></span>
            <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium">{page.name}</span><span className="mt-1 block text-xs text-muted-foreground">{page.latest_snapshot_state === "ready" ? "Готовый снапшот" : page.latest_snapshot_state === "provisioning" ? "Снапшот готовится" : "Сбой подготовки снапшота"}{lifecycle}</span></span>
            <span className="hidden shrink-0 text-xs text-muted-foreground sm:block">Создана {new Date(page.created_at).toLocaleDateString("ru-RU")}</span>
            {canEdit && <ArrowRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
          </div>;
          return <article key={page.id} className="flex min-w-0 items-stretch border-b border-border/70 last:border-0">
            {canEdit ? <Link to={pageDetailURL(page.id, page.latest_snapshot_id)} className="block min-w-0 flex-1 rounded-sm hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">{row}</Link> : <div className="min-w-0 flex-1">{row}</div>}
            {canEdit && page.lifecycle_state !== "retired" && <div className="flex shrink-0 items-center pr-1">
              <Button type="button" variant="ghost" size="icon" className="min-h-11 min-w-11 text-destructive hover:text-destructive" aria-label={`Вывести страницу ${page.name}`} title="Вывести страницу из публикации" disabled={retiring} onClick={() => openRetire(page)}>
                <Trash2 className="size-4" aria-hidden="true" />
              </Button>
            </div>}
          </article>;
        })}
        {pages.hasNextPage && <div className="py-4 text-center"><Button type="button" variant="outline" className="min-h-11" loading={pages.isFetchingNextPage} onClick={() => void pages.fetchNextPage()}>Загрузить ещё</Button></div>}
      </div>}
    </div>

    <Dialog open={createOpen} onOpenChange={closeCreate}>
      <DialogContent>
        <form className="space-y-5" onSubmit={(event) => void createPage(event)}>
          <DialogHeader>
            <DialogTitle>Новая страница</DialogTitle>
            <DialogDescription>Website создаст страницу с новым ID и готовым корневым снапшотом. Маршрут можно настроить позже в Router.</DialogDescription>
          </DialogHeader>
          <div className="space-y-1.5"><Label htmlFor="website-page-name">Название страницы</Label><Input id="website-page-name" className="min-h-11" required maxLength={120} autoFocus value={name} onChange={(event) => { setName(event.currentTarget.value); createAttempt.current = null; }} placeholder="Например, Каталог" /></div>
          <div className="space-y-1.5"><Label htmlFor="website-page-template">Родительская страница</Label>
            <select id="website-page-template" className="h-11 w-full rounded-md border border-input bg-background px-3 text-sm" value={templateID}
              onChange={(event) => { setTemplateID(event.currentTarget.value); createAttempt.current = null; }}>
              <option value="">Без наследования</option>
              {templates.map((page) => <option key={page.id} value={page.id}>{page.name}</option>)}
            </select>
            {pages.hasNextPage && <Button type="button" variant="ghost" onClick={() => void pages.fetchNextPage()}>Загрузить ещё страницы</Button>}
          </div>
          {!templateID && <div className="space-y-1.5"><Label htmlFor="website-page-document">Фича документа</Label>
            <select id="website-page-document" className="h-11 w-full rounded-md border border-input bg-background px-3 text-sm" value={documentID}
              onChange={(event) => { setDocumentID(event.currentTarget.value); createAttempt.current = null; }}>
              <option value="">Выберите версию фичи</option>
              {documents.map((build) => <option key={build.id} value={build.id}>{build.name} · {build.version}</option>)}
            </select>
            {builds.error && <p role="alert">{errorMessage(builds.error)}</p>}
            {!builds.isLoading && !documents.length && <p className="text-sm text-muted-foreground">Сначала импортируйте фичу документа.</p>}
          </div>}
          <label className="flex min-h-11 items-center gap-2 text-sm"><input type="checkbox" checked={templateEnabled}
            onChange={(event) => { setTemplateEnabled(event.currentTarget.checked); createAttempt.current = null; }} />Разрешить наследование этой страницы</label>
          <DialogFooter>
            <Button type="button" variant="outline" className="min-h-11" disabled={creating} onClick={() => closeCreate(false)}>Отмена</Button>
            <Button type="submit" className="min-h-11" disabled={creating || !name.trim() || (templateID ? !templates.some((page) => page.id === templateID) : !documentID)} loading={creating}>Создать страницу</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <AlertDialog open={retireTarget !== null} onOpenChange={(open) => { if (!open) closeRetire(); }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Вывести страницу из публикации?</AlertDialogTitle>
          <AlertDialogDescription>
            Страница «{retireTarget?.name ?? ""}» получит состояние «retiring». Сервер отзовёт все привязанные публичные маршруты и только после этого затем окончательно пометит страницу как «retired». ID страницы больше не будет использован повторно.
          </AlertDialogDescription>
        </AlertDialogHeader>
        {retireJob && <div role="status" className="space-y-2 rounded-md border border-border bg-muted/40 p-3 text-xs text-muted-foreground">
          <p>Задание {retireJob.id}: {retirementStateLabel(retireJob.state)}.</p>
          <ul className="space-y-1">
            {retireJob.routes.map((route) => <li key={route.route_id} className="truncate">
              {route.route_id}: {route.state === "removed" ? "маршрут отозван" : route.state === "retryable_failed" ? "требует повтора" : "ожидает отзыва"}
              {route.error_code ? ` (${route.error_code})` : ""}
            </li>)}
          </ul>
        </div>}
        {retireError && <p role="alert" className="text-xs text-destructive">{retireError}</p>}
        <AlertDialogFooter>
          <AlertDialogCancel asChild><Button type="button" variant="outline" className="min-h-11" disabled={retiring}>Отмена</Button></AlertDialogCancel>
          <AlertDialogAction asChild><Button type="button" variant="destructive" className="min-h-11" disabled={retiring} loading={retiring} onClick={() => void confirmRetire()}>{retireTarget?.lifecycle_state === "retiring" ? "Наблюдать за выводом" : "Вывести страницу"}</Button></AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </div>;
}
