import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import { useLocation, useParams, useSearchParams } from "react-router-dom";
import { api, isApiError } from "@/api";
import { ErrorState, LoadingPage, useDocumentTitle } from "@/components/common/page";
import { ModelContentEditor } from "./model-content-editor";
import { loadContentMediaPageContexts } from "./components/model-content-editor/content-media-contexts";
import ContentLocaleSetup from "./ContentLocaleSetup";

export default function ContentHomePage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const location = useLocation();
  const { entityKey = "", recordId = "" } = useParams();
  const requestedLocale = searchParams.get("locale") ?? "";
  const localeConfig = useQuery({
    queryKey: ["content", "locales"],
    queryFn: ({ signal }) => api.contentEngine.localeConfig(signal),
  });
  const selectedLocale = localeConfig.data?.locales.includes(requestedLocale)
    ? requestedLocale
    : localeConfig.data?.default_locale ?? "";

  useDocumentTitle("Контент");

  useEffect(() => {
    if (!selectedLocale || requestedLocale === selectedLocale) return;
    const next = new URLSearchParams(searchParams);
    next.set("locale", selectedLocale);
    setSearchParams(next, { replace: true });
  }, [requestedLocale, searchParams, selectedLocale, setSearchParams]);

  const workspace = useQuery({
    queryKey: ["content", "model-workspace", selectedLocale],
    queryFn: ({ signal }) => api.contentEngine.workspace(selectedLocale, signal),
    enabled: Boolean(selectedLocale),
  });
  const mediaContexts = useQuery({
    queryKey: ["content", "media-contexts", selectedLocale, workspace.data?.modelRevision],
    queryFn: ({ signal }) => {
      if (!workspace.data) throw new Error("Рабочая область контента недоступна");
      return loadContentMediaPageContexts(workspace.data, signal);
    },
    enabled: Boolean(recordId && workspace.data?.dataModel),
  });
  if (localeConfig.isLoading) return <LoadingPage label="Загружаем каталог локалей…" />;
  if (localeConfig.error) {
    if (isApiError(localeConfig.error) && localeConfig.error.status === 404) return <ContentLocaleSetup onRetry={() => void localeConfig.refetch()} />;
    return <div className="page-grid"><ErrorState error={localeConfig.error} title="Не удалось загрузить локали контента" onRetry={() => void localeConfig.refetch()} /></div>;
  }
  if (!localeConfig.data || !selectedLocale) return <div className="page-grid"><ErrorState error={new Error("Для сайта не настроен каталог локалей контента")} title="Каталог локалей недоступен" /></div>;
  if (workspace.isLoading) return <LoadingPage label="Загружаем контент…" />;
  if (workspace.error) return <div className="page-grid"><ErrorState error={workspace.error} title="Не удалось загрузить контент" onRetry={() => void workspace.refetch()} /></div>;
  if (!workspace.data) return <LoadingPage />;

  const view = location.pathname.endsWith("/content/placements")
    ? "placements"
    : recordId ? "record" : entityKey ? "entity" : "overview";

  return <>
    <div className="page-grid pb-0">
      <label className="block max-w-xs space-y-1.5 text-sm">
        <span className="font-medium">Язык контента</span>
        <select
          aria-label="Язык контента"
          className="h-11 w-full rounded-md border border-input bg-background px-3 text-sm"
          value={selectedLocale}
          onChange={(event) => {
            const next = new URLSearchParams(searchParams);
            next.set("locale", event.currentTarget.value);
            setSearchParams(next);
          }}
        >
          {localeConfig.data.locales.map((locale) => <option key={locale} value={locale}>{locale}{locale === localeConfig.data.default_locale ? " · по умолчанию" : ""}</option>)}
        </select>
      </label>
    </div>
    <ModelContentEditor
      key={selectedLocale}
      snapshots={[]}
      workspace={workspace.data}
      view={view}
      entityKey={entityKey}
      recordId={recordId}
      mediaContextPages={mediaContexts.data ?? []}
      mediaPreparationState={view === "record" && workspace.data.dataModel
        ? mediaContexts.isError ? "error" : mediaContexts.isSuccess && !mediaContexts.isFetching ? "ready" : "loading"
        : "ready"}
      mediaPreparationError={mediaContexts.error instanceof Error ? mediaContexts.error.message : undefined}
      onSnapshotChange={() => undefined}
    />
  </>;
}
