import { useMemo, useRef, useState, type Dispatch, type FormEvent, type SetStateAction } from "react";
import { useInfiniteQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, Copy, FilePlus2, LayoutTemplate, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { Link, useNavigate } from "react-router-dom";
import { toast } from "sonner";
import { api } from "@/api";
import { useAuth } from "@/app/auth";
import { useConfirm } from "@/components/common/confirm";
import { EmptyState, ErrorState, useDocumentTitle } from "@/components/common/page";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input, Label, Textarea } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { PageCustomFields, SiteConfig, SiteDocumentShell, SiteMetadata, SiteSnapshot, WebsiteDocumentShell, WebsitePage, WebsitePageTemplate, WebsitePageTemplateConfiguration, WebsitePageTemplateStoredConfiguration, WebsiteSnapshot } from "@/types";
import { errorMessage } from "@/lib/errors";
import { hasGroupAccess } from "@/lib/permissions";
import { createBlankPageTemplateConfiguration } from "./page-template-config";
import { siteContextQuery } from "./site-query";
import { emptyPageCustomFields, pageCustomFieldsError } from "@/domains/site/page-custom-fields";
import { PageCustomFieldsEditor } from "./components/PageCustomFieldsEditor";
import { DocumentShellTreeEditor } from "./components/DocumentShellTreeEditor";
import { runPageTemplateApplications, type PageTemplateApplicationOutcome } from "@/domains/site/page-template-application";
import { documentShellSchema } from "@/domains/site/document-shell-schema";
import { queryKeys } from "@/lib/query-keys";

const LIST_LIMIT = 100;
const MAX_NAME_LENGTH = 120;
const MAX_DESCRIPTION_LENGTH = 1000;

type TemplateDraft = {
  id?: string;
  revision?: number;
  name: string;
  description: string;
  pageName: string;
  sourcePageID: string;
  sourceSnapshotID: string;
  shellDraftRevision: number | null;
  shellDraftDigest: string | null;
  customFields: PageCustomFields;
  configuration: WebsitePageTemplateConfiguration | null;
};

type ShellMigrationPreview = { template: WebsitePageTemplate; source: WebsiteDocumentShell | null };
type ShellMigrationOutcome = { templateID: string; state: "migrated" | "failed"; revision?: number; digest?: string; error?: string };
type ShellPromotionPreview = { template: WebsitePageTemplate; current: WebsiteDocumentShell };

type ApplicationPreview = {
  pageID: string;
  template: WebsitePageTemplate;
  page: WebsitePage;
  snapshot: SiteSnapshot;
  before: string;
  after: string;
  idempotencyKey: string;
};

type ApplicationResult = PageTemplateApplicationOutcome<WebsiteSnapshot>;

function blankDraft(): TemplateDraft {
  return { name: "", description: "", pageName: "Новая страница", sourcePageID: "", sourceSnapshotID: "", shellDraftRevision: null, shellDraftDigest: null, customFields: emptyPageCustomFields(), configuration: null };
}

function cloneValue<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function templatePage(configuration: WebsitePageTemplateStoredConfiguration): WebsitePageTemplateStoredConfiguration["payload"]["config"]["pages"][number] {
  const page = configuration.payload.config.pages?.[0];
  if (!page || typeof page.name !== "string" || !Array.isArray(page.placements)) {
    throw new Error("Шаблон не содержит корректную конфигурацию страницы.");
  }
  return page;
}

function featurePinsForConfig(config: { pages: readonly { placements: SiteConfig["pages"][number]["placements"] }[] }): Record<string, string> {
  return Object.fromEntries(config.pages[0].placements.map((placement) => [placement.build.featureKey, placement.build.version]));
}

function copySnapshotConfiguration(
  snapshot: { payload: { config: SiteConfig; metadata?: SiteMetadata }; snapshot: SiteSnapshot },
  pageName: string,
  documentShell: SiteDocumentShell,
): WebsitePageTemplateConfiguration {
  const config = cloneValue(snapshot.payload.config);
  const page = config.pages?.[0];
  if (!page) throw new Error("У выбранного снапшота нет конфигурации страницы.");
  page.id = "template-page";
  page.name = pageName.trim();

  const metadata = cloneValue(snapshot.payload.metadata ?? { formatVersion: 1 as const, siteName: snapshot.snapshot.name });
  const pageMetadata = metadata.pages?.[snapshot.snapshot.pageId];
  if (pageMetadata) {
    const nullableFields = ["siteName", "faviconMediaId", "description", "ogTitle", "ogDescription", "ogImageMediaId"] as const;
    for (const field of nullableFields) {
      const value = pageMetadata[field];
      if (value !== undefined && value !== null) Object.assign(metadata, { [field]: value });
    }
    if (pageMetadata.noIndex !== undefined) metadata.noIndex = pageMetadata.noIndex;
  }
  metadata.pages = {};
  const customFields: PageCustomFields = cloneValue(pageMetadata?.customFields ?? emptyPageCustomFields());

  return {
    schema_version: 3,
    payload: { config, metadata },
    feature_pins: featurePinsForConfig(config),
    custom_fields: customFields,
    document_shell: cloneValue(documentShell),
  };
}

function configurationWithPageName(configuration: WebsitePageTemplateConfiguration, pageName: string): WebsitePageTemplateConfiguration {
  const next = cloneValue(configuration);
  const page = templatePage(next);
  page.id = "template-page";
  page.name = pageName.trim();
  return next;
}

function readableConfiguration(configuration: WebsitePageTemplateStoredConfiguration, pageID: string): string {
  const value = cloneValue(configuration);
  const page = templatePage(value);
  page.id = pageID;
  return JSON.stringify({
    page: {
      name: page.name,
      placements: page.placements,
    },
    metadata: value.payload.metadata,
    feature_pins: value.feature_pins,
    placement_slots: value.placement_slots ?? [],
    custom_fields: value.custom_fields,
  }, null, 2);
}

function createPageURL(templateID: string): string {
  const query = new URLSearchParams();
  query.set("create", "1");
  query.set("template_id", templateID);
  return `/site/pages?${query.toString()}`;
}

function templateHasShell(configuration: WebsitePageTemplateStoredConfiguration): configuration is WebsitePageTemplateConfiguration {
  return configuration.schema_version === 3 && configuration.document_shell !== undefined;
}

export default function PageTemplatesPage() {
  useDocumentTitle("Шаблоны страниц");
  const auth = useAuth();
  const confirm = useConfirm();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const canEdit = hasGroupAccess(auth.principal, "features", 2);
  const [draft, setDraft] = useState<TemplateDraft>(blankDraft);
  const [editorOpen, setEditorOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [shellLoading, setShellLoading] = useState(false);
  const [editorTab, setEditorTab] = useState<"page" | "shell" | "fields">("page");
  const [sourceLoading, setSourceLoading] = useState(false);
  const [sourceError, setSourceError] = useState("");
  const [migrationPreview, setMigrationPreview] = useState<ShellMigrationPreview | null>(null);
  const [migrationLoading, setMigrationLoading] = useState(false);
  const [migrationError, setMigrationError] = useState("");
  const [migrationOutcome, setMigrationOutcome] = useState<ShellMigrationOutcome | null>(null);
  const [promotionPreview, setPromotionPreview] = useState<ShellPromotionPreview | null>(null);
  const [promotionLoading, setPromotionLoading] = useState(false);
  const [promotionSaving, setPromotionSaving] = useState(false);
  const [promotionError, setPromotionError] = useState("");
  const [applyingTemplateID, setApplyingTemplateID] = useState("");
  const [applicationPageIDs, setApplicationPageIDs] = useState<string[]>([]);
  const [applicationMode, setApplicationMode] = useState<"single" | "multiple">("single");
  const [applicationOpen, setApplicationOpen] = useState(false);
  const [applicationLoading, setApplicationLoading] = useState(false);
  const [applicationError, setApplicationError] = useState("");
  const [applicationPreview, setApplicationPreview] = useState<ApplicationPreview[] | null>(null);
  const [applicationResults, setApplicationResults] = useState<ApplicationResult[] | null>(null);
  const [applying, setApplying] = useState(false);
  const createAttempt = useRef<{ fingerprint: string; key: string } | null>(null);
  const sourceRequestID = useRef(0);
  const editorBaseline = useRef("");

  const templates = useInfiniteQuery({
    queryKey: ["site", "website-page-templates"],
    queryFn: ({ pageParam, signal }) => api.website.pageTemplates(pageParam ?? undefined, LIST_LIMIT, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => lastPage.next_cursor || undefined,
  });
  const pages = useInfiniteQuery({
    queryKey: ["site", "website-pages"],
    queryFn: ({ pageParam, signal }) => api.website.pages(pageParam ?? undefined, LIST_LIMIT, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => lastPage.next_cursor || undefined,
  });
  const templateItems = useMemo(() => templates.data?.pages.flatMap((page) => page.items) ?? [], [templates.data]);
  const pageItems = useMemo(() => pages.data?.pages.flatMap((page) => page.items) ?? [], [pages.data]);

  const openCreate = async () => {
    setShellLoading(true);
    setSourceError("");
    try {
      const currentShell = await api.website.documentShell();
      const next = blankDraft();
      next.configuration = createBlankPageTemplateConfiguration(next.pageName, currentShell.configuration);
      next.shellDraftRevision = currentShell.draft_revision;
      next.shellDraftDigest = currentShell.draft_digest;
      setDraft(next);
      editorBaseline.current = JSON.stringify(next);
      setEditorTab("page");
      createAttempt.current = null;
      setEditorOpen(true);
    } catch (error) {
      toast.error(`Не удалось загрузить текущий draft оболочки. Шаблон не создан: ${errorMessage(error)}`);
    } finally {
      setShellLoading(false);
    }
  };

  const openEdit = (template: WebsitePageTemplate) => {
    if (!templateHasShell(template.configuration)) {
      toast.error("Сначала добавьте к legacy-шаблону снимок текущей оболочки.");
      return;
    }
    let pageName = "Новая страница";
    try { pageName = templatePage(template.configuration).name; } catch { /* invalid saved configuration will be reported on save */ }
    const next: TemplateDraft = {
      id: template.id,
      revision: template.revision,
      name: template.name,
      description: template.description,
      pageName,
      sourcePageID: "",
      sourceSnapshotID: "",
      shellDraftRevision: null,
      shellDraftDigest: null,
      customFields: cloneValue(template.configuration.custom_fields),
      configuration: cloneValue(template.configuration),
    };
    setDraft(next);
    editorBaseline.current = JSON.stringify(next);
    setSourceError("");
    setEditorTab("page");
    createAttempt.current = null;
    setEditorOpen(true);
  };

  const closeEditor = async (open: boolean) => {
    if (open) {
      setEditorOpen(true);
      return;
    }
    if (saving || sourceLoading || shellLoading) return;
    if (JSON.stringify(draft) !== editorBaseline.current) {
      const accepted = await confirm({
        title: "Закрыть редактор шаблона?",
        description: "Несохранённые изменения шаблона будут потеряны.",
        confirmLabel: "Закрыть без сохранения",
        cancelLabel: "Продолжить редактирование",
      });
      if (!accepted) return;
    }
    setEditorOpen(false);
    setDraft(blankDraft());
    setSourceError("");
    createAttempt.current = null;
  };

  const selectSourcePage = async (sourcePageID: string) => {
    const requestID = ++sourceRequestID.current;
    setSourceError("");
    if (!sourcePageID) {
      setSourceLoading(false);
      setDraft((current) => ({
        ...current,
        sourcePageID: "",
        sourceSnapshotID: "",
        customFields: current.id && current.configuration ? cloneValue(current.configuration.custom_fields) : emptyPageCustomFields(),
      }));
      return;
    }
    setSourceLoading(true);
    const listedPage = pageItems.find((page) => page.id === sourcePageID);
    setDraft((current) => ({ ...current, sourcePageID, sourceSnapshotID: "", ...(listedPage ? { pageName: listedPage.name } : {}) }));
    try {
      const source = await api.website.page(sourcePageID);
      if (source.lifecycle_state !== "active" || source.latest_snapshot_state !== "ready") {
        throw new Error("Выберите активную страницу с готовым последним снапшотом.");
      }
      const detail = await api.siteBuilder.snapshot(source.latest_snapshot_id);
      if (detail.snapshot.pageId !== source.id || detail.snapshot.id !== source.latest_snapshot_id || detail.snapshot.state !== "ready") {
        throw new Error("Последний снапшот исходной страницы изменился. Обновите список и повторите действие.");
      }
      if (requestID !== sourceRequestID.current) return;
      const customFields = detail.payload.metadata?.pages?.[source.id]?.customFields ?? emptyPageCustomFields();
      setDraft((current) => ({
        ...current,
        sourcePageID,
        sourceSnapshotID: detail.snapshot.id,
        pageName: source.name,
        customFields: cloneValue(customFields),
      }));
    } catch (error) {
      if (requestID === sourceRequestID.current) setSourceError(errorMessage(error));
    } finally {
      if (requestID === sourceRequestID.current) setSourceLoading(false);
    }
  };

  const saveTemplate = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const cleanName = draft.name.trim();
    const pageName = draft.pageName.trim();
    if (!cleanName || !pageName || saving || sourceLoading || shellLoading || sourceError || !draft.configuration ||
      (draft.sourcePageID !== "" && draft.sourceSnapshotID === "") || pageCustomFieldsError(draft.customFields)) return;
    setSaving(true);
    try {
      let configuration: WebsitePageTemplateConfiguration;
      if (draft.sourcePageID) {
        const source = pageItems.find((page) => page.id === draft.sourcePageID);
        if (!source) throw new Error("Исходная страница не найдена. Обновите список и выберите её снова.");
        const currentPage = await api.website.page(source.id);
        if (currentPage.lifecycle_state !== "active" || currentPage.latest_snapshot_state !== "ready") throw new Error("Для шаблона выберите активную страницу с готовым последним снапшотом.");
        if (draft.sourceSnapshotID && currentPage.latest_snapshot_id !== draft.sourceSnapshotID) {
          throw new Error("Исходная страница изменилась после preview. Выберите её заново и проверьте поля.");
        }
        const sourceSnapshot = await api.siteBuilder.snapshot(currentPage.latest_snapshot_id);
        if (sourceSnapshot.snapshot.pageId !== currentPage.id || sourceSnapshot.snapshot.state !== "ready") {
          throw new Error("Последний снапшот исходной страницы изменился. Обновите список и повторите действие.");
        }
        if (!draft.configuration) throw new Error("Сначала загрузите снимок оболочки для шаблона.");
        configuration = copySnapshotConfiguration(sourceSnapshot, pageName, draft.configuration.document_shell);
      } else if (draft.configuration) {
        configuration = configurationWithPageName(draft.configuration, pageName);
      } else {
        throw new Error("Сначала загрузите снимок оболочки для шаблона.");
      }
      configuration.custom_fields = cloneValue(draft.customFields);
      const input = { name: cleanName, description: draft.description.trim(), configuration };
      if (draft.id) {
        if (!draft.revision) throw new Error("Не удалось определить ревизию шаблона. Обновите список.");
        await api.website.updatePageTemplate(draft.id, draft.revision, input);
      } else {
        const fingerprint = JSON.stringify(input);
        if (!createAttempt.current || createAttempt.current.fingerprint !== fingerprint) {
          createAttempt.current = { fingerprint, key: `template-create-${crypto.randomUUID()}` };
        }
        await api.website.createPageTemplate(input, createAttempt.current.key);
        createAttempt.current = null;
      }
      setEditorOpen(false);
      setDraft(blankDraft());
      editorBaseline.current = JSON.stringify(blankDraft());
      await queryClient.invalidateQueries({ queryKey: ["site", "website-page-templates"] });
      toast.success(draft.id ? "Шаблон обновлён" : "Шаблон создан");
    } catch (error) {
      toast.error(errorMessage(error));
      void queryClient.invalidateQueries({ queryKey: ["site", "website-page-templates"] });
      void queryClient.invalidateQueries({ queryKey: ["site", "website-pages"] });
    } finally {
      setSaving(false);
    }
  };

  const deleteTemplate = async (template: WebsitePageTemplate) => {
    const accepted = await confirm({
      title: "Удалить шаблон?",
      description: `«${template.name}» будет удалён. Уже созданные страницы и их снапшоты не изменятся. Будет удалена ревизия ${template.revision}.`,
      confirmLabel: "Удалить шаблон",
      cancelLabel: "Оставить",
      destructive: true,
    });
    if (!accepted) return;
    try {
      await api.website.deletePageTemplate(template.id, template.revision);
      await queryClient.invalidateQueries({ queryKey: ["site", "website-page-templates"] });
      toast.success("Шаблон удалён");
    } catch (error) {
      toast.error(errorMessage(error));
      void queryClient.invalidateQueries({ queryKey: ["site", "website-page-templates"] });
    }
  };

  const openMigrationPreview = async (template: WebsitePageTemplate) => {
    setMigrationLoading(true);
    setMigrationError("");
    setMigrationOutcome(null);
    try {
      const source = await api.website.documentShell();
      setMigrationPreview({ template, source });
    } catch (error) {
      setMigrationError(errorMessage(error));
      setMigrationPreview({ template, source: null });
    } finally {
      setMigrationLoading(false);
    }
  };

  const migrateTemplateShell = async () => {
    if (!migrationPreview || !migrationPreview.source || migrationLoading) return;
    setMigrationLoading(true);
    setMigrationError("");
    try {
      const migrated = await api.website.migratePageTemplateShell(
        migrationPreview.template.id,
        migrationPreview.template.revision,
        migrationPreview.source.draft_revision,
        migrationPreview.source.draft_digest,
      );
      setMigrationOutcome({ templateID: migrated.id, state: "migrated", revision: migrated.revision, digest: migrated.digest });
      await queryClient.invalidateQueries({ queryKey: ["site", "website-page-templates"] });
    } catch (error) {
      const message = errorMessage(error);
      setMigrationError(message);
      setMigrationOutcome({ templateID: migrationPreview.template.id, state: "failed", error: message });
      void queryClient.invalidateQueries({ queryKey: ["site", "website-page-templates"] });
    } finally {
      setMigrationLoading(false);
    }
  };

  const openShellPromotionPreview = async (template: WebsitePageTemplate) => {
    if (!templateHasShell(template.configuration)) return;
    setPromotionLoading(true);
    setPromotionError("");
    try {
      const current = await api.website.documentShell();
      setPromotionPreview({ template, current });
    } catch (error) {
      setPromotionError(errorMessage(error));
      setPromotionPreview(null);
    } finally {
      setPromotionLoading(false);
    }
  };

  const saveTemplateShellToGlobalDraft = async () => {
    if (!promotionPreview || !templateHasShell(promotionPreview.template.configuration) || promotionSaving) return;
    setPromotionSaving(true);
    setPromotionError("");
    try {
      await api.website.saveDocumentShell(
        promotionPreview.current.draft_revision,
        promotionPreview.template.configuration.document_shell,
        `template-shell-copy:${crypto.randomUUID()}`,
      );
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.website.documentShell }),
        queryClient.invalidateQueries({ queryKey: ["website", "document-shell", "publication"] }),
      ]);
      setPromotionPreview(null);
      toast.success("Draft оболочки сайта сохранён. Публикация не запускалась.");
    } catch (error) {
      setPromotionError(errorMessage(error));
      void queryClient.invalidateQueries({ queryKey: queryKeys.website.documentShell });
    } finally {
      setPromotionSaving(false);
    }
  };

  const startApplication = async () => {
    const targetIDs = applicationMode === "single" ? applicationPageIDs.slice(0, 1) : applicationPageIDs;
    if (!applyingTemplateID || targetIDs.length === 0 || applicationLoading) return;
    setApplicationLoading(true);
    setApplicationError("");
    setApplicationPreview(null);
    setApplicationResults(null);
    try {
      const template = await api.website.pageTemplate(applyingTemplateID);
      if (!templateHasShell(template.configuration)) throw new Error("Перед применением страницы добавьте шаблону снимок оболочки.");
      const previews: ApplicationPreview[] = [];
      for (const pageID of targetIDs) {
        const page = await api.website.page(pageID);
        if (page.lifecycle_state !== "active" || page.latest_snapshot_state !== "ready") {
          throw new Error(`Страница «${page.name}» не активна или её последний снапшот не готов. Обновите список и повторите preview.`);
        }
        const detail = await api.siteBuilder.snapshot(page.latest_snapshot_id);
        if (detail.snapshot.pageId !== page.id || detail.snapshot.id !== page.latest_snapshot_id || detail.snapshot.state !== "ready" || detail.snapshot.revision === undefined) {
          throw new Error(`Последний снапшот страницы «${page.name}» изменился или не готов. Обновите список страниц.`);
        }
        const beforeConfiguration: WebsitePageTemplateStoredConfiguration = {
          schema_version: 2,
          payload: { config: detail.payload.config, metadata: detail.payload.metadata ?? { formatVersion: 1, siteName: page.name } },
          feature_pins: featurePinsForConfig(detail.payload.config),
          custom_fields: cloneValue(detail.payload.metadata?.pages?.[page.id]?.customFields ?? emptyPageCustomFields()),
        };
        if (!templateHasShell(template.configuration)) throw new Error("Перед применением страницы добавьте шаблону снимок оболочки.");
        const afterConfiguration = cloneValue(template.configuration);
        templatePage(afterConfiguration).id = page.id;
        previews.push({
          pageID: page.id,
          template,
          page,
          snapshot: detail.snapshot,
          before: readableConfiguration(beforeConfiguration, page.id),
          after: readableConfiguration(afterConfiguration, page.id),
          idempotencyKey: `template-apply-${crypto.randomUUID()}`,
        });
      }
      setApplicationPreview(previews);
    } catch (error) {
      setApplicationError(errorMessage(error));
    } finally {
      setApplicationLoading(false);
    }
  };

  const applyTemplate = async () => {
    if (!applicationPreview?.length || applying) return;
    setApplying(true);
    setApplicationError("");
    setApplicationResults([]);
    try {
      const results = await runPageTemplateApplications<ApplicationPreview, WebsiteSnapshot>(applicationPreview, async (preview) => {
        const created = await api.website.applyPageTemplate(preview.page.id, {
          template_id: preview.template.id,
          template_revision: preview.template.revision,
          expected_snapshot_id: preview.snapshot.id,
          expected_snapshot_revision: preview.snapshot.revision!,
          confirmed: true,
        }, preview.idempotencyKey);
        if (created.page_id !== preview.page.id || created.parent_id !== preview.snapshot.id) {
          throw new Error("Сервер вернул снапшот, не соответствующий preview этой страницы.");
        }
        return created;
      }, (outcome) => setApplicationResults((current) => [...(current ?? []), outcome]));
      setApplicationResults(results);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["site", "website-pages"] }),
        queryClient.invalidateQueries({ queryKey: ["site", "snapshot-choices"] }),
        queryClient.invalidateQueries({ queryKey: ["website", "snapshots"] }),
        queryClient.invalidateQueries({ queryKey: ["content"] }),
      ]);
      const successful = results.filter((result): result is Extract<ApplicationResult, { state: "succeeded" }> => result.state === "succeeded");
      if (applicationPreview.length === 1 && successful.length === 1) {
        const created = successful[0].result;
        const pageID = applicationPreview[0].page.id;
        toast.success(created.state === "ready" ? "Шаблон применён: создан дочерний снапшот" : "Дочерний снапшот создан и готовится");
        navigate(`/site/pages/${encodeURIComponent(pageID)}${siteContextQuery(created.id, pageID)}`);
      } else {
        toast.success(`Готово: ${successful.length} из ${results.length} страниц обновлено`);
      }
    } catch (error) {
      setApplicationError(errorMessage(error));
      void queryClient.invalidateQueries({ queryKey: ["site", "website-pages"] });
      void queryClient.invalidateQueries({ queryKey: ["site", "website-page-templates"] });
    } finally {
      setApplying(false);
    }
  };

  const openApplication = (template: WebsitePageTemplate) => {
    if (!templateHasShell(template.configuration)) {
      toast.error("Сначала добавьте к legacy-шаблону снимок текущей оболочки.");
      return;
    }
    setApplyingTemplateID(template.id);
    setApplicationPageIDs([]);
    setApplicationMode("single");
    setApplicationPreview(null);
    setApplicationResults(null);
    setApplicationError("");
    setApplicationOpen(true);
  };

  const selectedApplicationPages = pageItems.filter((page) => applicationPageIDs.includes(page.id));
  const changeApplicationMode = (mode: "single" | "multiple") => {
    setApplicationMode(mode);
    setApplicationPageIDs([]);
    setApplicationPreview(null);
    setApplicationResults(null);
    setApplicationError("");
  };
  const changeApplicationPageIDs = (pageIDs: string[]) => {
    setApplicationPageIDs(pageIDs);
    setApplicationPreview(null);
    setApplicationResults(null);
    setApplicationError("");
  };
  const resetApplicationPreview = () => {
    setApplicationPreview(null);
    setApplicationResults(null);
    setApplicationError("");
  };

  if (templates.error) return <ErrorState error={templates.error} title="Не удалось загрузить шаблоны страниц" onRetry={() => void templates.refetch()} />;

  const applicationTemplate = templateItems.find((item) => item.id === applyingTemplateID);
  const editingConfigurationError = (() => {
    if (!draft.configuration || draft.sourcePageID) return "";
    try { templatePage(draft.configuration); return ""; } catch (error) { return errorMessage(error); }
  })();
  const shellValidation = draft.configuration ? documentShellSchema.safeParse(draft.configuration.document_shell) : null;
  const setTemplateShell: Dispatch<SetStateAction<SiteDocumentShell>> = (update) => {
    setDraft((current) => {
      if (!current.configuration) return current;
      const documentShell = typeof update === "function" ? update(current.configuration.document_shell) : update;
      return { ...current, configuration: { ...current.configuration, document_shell: documentShell } };
    });
  };

  return <div className="min-h-full bg-background">
    <div className="mx-auto w-full max-w-5xl px-4 py-5 sm:px-7 sm:py-7">
      <header className="flex flex-wrap items-start justify-between gap-4 border-b border-border pb-5">
        <div className="min-w-0"><h1 className="text-2xl font-semibold tracking-tight">Шаблоны страниц</h1><p className="mt-1 max-w-2xl text-sm leading-6 text-muted-foreground">Шаблон хранит точную структуру страницы и независимый снимок оболочки сайта с собственной ревизией. Созданные страницы не меняются при последующем обновлении шаблона.</p></div>
        {canEdit && <Button type="button" className="min-h-11" disabled={shellLoading} loading={shellLoading} onClick={() => void openCreate()}><Plus />Создать шаблон</Button>}
      </header>

      {templates.isLoading ? <p role="status" className="py-12 text-center text-sm text-muted-foreground">Загружаем шаблоны…</p> : templateItems.length === 0 ? <EmptyState title="Шаблонов пока нет" description={canEdit ? "Создайте шаблон из готового снапшота страницы или начните с пустой конфигурации." : "Администратор ещё не создал шаблоны для этого сайта."} action={canEdit ? <Button type="button" className="min-h-11" disabled={shellLoading} onClick={() => void openCreate()}><Plus />Создать шаблон</Button> : undefined} /> : <div className="divide-y divide-border">
        {templateItems.map((template) => {
          const hasShell = templateHasShell(template.configuration);
          let featureCount = 0;
          let placementCount = 0;
          let pageName = "Страница";
          try {
            const page = templatePage(template.configuration);
            pageName = page.name;
            placementCount = page.placements.length;
            featureCount = new Set(page.placements.map((placement) => placement.build.featureKey)).size;
          } catch { /* invalid state is made visible to the editor when opened */ }
          return <article key={template.id} className="flex flex-col gap-4 py-5 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex min-w-0 gap-3">
              <span className="flex size-10 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground"><LayoutTemplate className="size-4" /></span>
              <div className="min-w-0"><h2 className="truncate text-sm font-semibold">{template.name}</h2><p className="mt-1 line-clamp-2 text-sm leading-5 text-muted-foreground">{template.description || "Описание не задано."}</p><p className="mt-2 text-xs text-muted-foreground">Страница «{pageName}» · {featureCount} фич · {placementCount} размещений · ревизия {template.revision}</p><p className={hasShell ? "mt-1 text-xs text-muted-foreground" : "mt-1 text-xs font-medium text-warning"}>{hasShell ? "Независимый снимок оболочки сохранён" : "Legacy: требуется добавить снимок оболочки"}</p></div>
            </div>
            {canEdit && <div className="flex flex-wrap gap-2 sm:shrink-0">
              {hasShell ? <>
                <Button asChild type="button" variant="outline" className="min-h-10"><Link to={createPageURL(template.id)}><FilePlus2 />Создать страницу</Link></Button>
                <Button type="button" variant="outline" className="min-h-10" onClick={() => openApplication(template)}><Copy />Применить к странице</Button>
                <Button type="button" variant="outline" className="min-h-10" onClick={() => openEdit(template)}><Pencil />Изменить</Button>
                <Button type="button" variant="outline" className="min-h-10" disabled={promotionLoading} onClick={() => void openShellPromotionPreview(template)}>Взять оболочку сайта</Button>
              </> : <Button type="button" variant="outline" className="min-h-10" disabled={migrationLoading} onClick={() => void openMigrationPreview(template)}>Добавить снимок оболочки</Button>}
              <Button type="button" variant="destructive" className="min-h-10" onClick={() => void deleteTemplate(template)} aria-label={`Удалить шаблон ${template.name}`}><Trash2 /><span className="hidden sm:inline">Удалить</span></Button>
            </div>}
          </article>;
        })}
        {templates.hasNextPage && <div className="py-4 text-center"><Button type="button" variant="outline" className="min-h-11" loading={templates.isFetchingNextPage} onClick={() => void templates.fetchNextPage()}>Загрузить ещё шаблоны</Button></div>}
      </div>}
    </div>

    <Dialog open={editorOpen} onOpenChange={closeEditor}>
      <DialogContent className="max-h-[92dvh] overflow-y-auto sm:max-w-6xl">
        <form className="min-w-0 space-y-5" onSubmit={(event) => void saveTemplate(event)}>
          <DialogHeader><DialogTitle>{draft.id ? "Изменить шаблон" : "Новый шаблон"}</DialogTitle><DialogDescription>Шаблон хранит независимые снимки конфигурации страницы и оболочки сайта. Изменения шаблона не меняют уже созданные страницы.</DialogDescription></DialogHeader>
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5"><Label htmlFor="website-template-name">Название шаблона</Label><Input id="website-template-name" className="min-h-11" required maxLength={MAX_NAME_LENGTH} autoFocus value={draft.name} onChange={(event) => { const name = event.currentTarget.value; setDraft((current) => ({ ...current, name })); createAttempt.current = null; }} placeholder="Например, Информационная страница" /></div>
            <div className="space-y-1.5"><Label htmlFor="website-template-page-name">Название страницы</Label><Input id="website-template-page-name" className="min-h-11" required maxLength={MAX_NAME_LENGTH} value={draft.pageName} onChange={(event) => { const pageName = event.currentTarget.value; setDraft((current) => ({ ...current, pageName })); }} /></div>
          </div>
          <div className="space-y-1.5"><Label htmlFor="website-template-description">Описание</Label><Textarea id="website-template-description" maxLength={MAX_DESCRIPTION_LENGTH} rows={3} value={draft.description} onChange={(event) => { const description = event.currentTarget.value; setDraft((current) => ({ ...current, description })); }} placeholder="Для каких страниц подходит этот шаблон" /></div>
          <Tabs value={editorTab} onValueChange={(value) => setEditorTab(value as "page" | "shell" | "fields")}>
            <TabsList className="grid h-auto w-full grid-cols-3">
              <TabsTrigger value="page">Страница</TabsTrigger>
              <TabsTrigger value="shell">Оболочка</TabsTrigger>
              <TabsTrigger value="fields">Поля</TabsTrigger>
            </TabsList>
            <TabsContent value="page" className="space-y-3 rounded-lg border border-border p-3 sm:p-4">
              <div className="space-y-1.5"><Label htmlFor="website-template-source">Структура страницы</Label><select id="website-template-source" className="h-11 w-full rounded-md border border-input bg-background px-3 text-sm" value={draft.sourcePageID} onChange={(event) => { void selectSourcePage(event.currentTarget.value); }} disabled={saving || sourceLoading}>
                <option value="">{draft.id ? "Сохранённая конфигурация шаблона" : "Пустая страница без размещений"}</option>
                {pageItems.filter((page) => page.lifecycle_state === "active").map((page) => <option key={page.id} value={page.id}>{page.name}{page.latest_snapshot_state === "ready" ? "" : " · снапшот не готов"}</option>)}
              </select>
              <p className="text-xs leading-5 text-muted-foreground">При выборе страницы конфигурация берётся из её последнего готового снапшота. Роуты Router и контентные записи в шаблон не входят.</p>
              {sourceLoading && <p role="status" className="text-xs text-muted-foreground">Загружаем настройки выбранной страницы…</p>}
              {sourceError && <p role="alert" className="text-xs text-destructive">{sourceError}</p>}
              {pages.error && <p role="alert" className="text-xs text-destructive">Не удалось загрузить список страниц. <button type="button" className="underline underline-offset-2" onClick={() => void pages.refetch()}>Повторить</button></p>}
              {pages.hasNextPage && <Button type="button" size="sm" variant="ghost" onClick={() => void pages.fetchNextPage()}>Загрузить ещё страницы</Button>}
              {editingConfigurationError && !draft.sourcePageID && <p role="alert" className="text-xs text-destructive">{editingConfigurationError}. Выберите страницу, чтобы заменить конфигурацию.</p>}
              </div>
            </TabsContent>
            <TabsContent value="shell" className="space-y-3">
              {draft.shellDraftRevision !== null && draft.shellDraftDigest && <p className="rounded-md border border-border bg-muted/40 p-3 text-xs leading-5 text-muted-foreground">Начальная копия взята из global draft #{draft.shellDraftRevision} · {draft.shellDraftDigest}. Текущие изменения оболочки в шаблоне независимы.</p>}
              {draft.configuration ? <DocumentShellTreeEditor configuration={draft.configuration.document_shell} onChange={setTemplateShell} disabled={saving || sourceLoading} /> : <p role="alert" className="text-sm text-destructive">Не загружена оболочка. Закройте редактор и повторите открытие.</p>}
              {shellValidation && !shellValidation.success && <p role="alert" className="text-sm text-destructive">Снимок оболочки не прошёл проверку.</p>}
            </TabsContent>
            <TabsContent value="fields" className="space-y-3">
              <p className="text-sm text-muted-foreground">Типизированные поля переносятся в новую страницу отдельно от SEO и runtime.</p>
              <PageCustomFieldsEditor value={draft.customFields} disabled={saving || sourceLoading} onChange={(customFields) => setDraft((current) => ({ ...current, customFields }))} idPrefix="website-template-custom-fields" />
            </TabsContent>
          </Tabs>
          <DialogFooter>
            <Button type="button" variant="outline" className="min-h-11" disabled={saving || sourceLoading || shellLoading} onClick={() => void closeEditor(false)}>Отмена</Button>
            <Button type="submit" className="min-h-11" disabled={saving || sourceLoading || shellLoading || Boolean(sourceError) || (draft.sourcePageID !== "" && draft.sourceSnapshotID === "") || !draft.name.trim() || !draft.pageName.trim() || Boolean(editingConfigurationError) || !draft.configuration || !shellValidation?.success || Boolean(pageCustomFieldsError(draft.customFields))} loading={saving}>{draft.id ? "Сохранить шаблон" : "Создать шаблон"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog open={migrationPreview !== null} onOpenChange={(open) => {
      if (migrationLoading) return;
      if (!open) { setMigrationPreview(null); setMigrationError(""); setMigrationOutcome(null); }
    }}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader><DialogTitle>Добавить снимок оболочки</DialogTitle><DialogDescription>{migrationPreview ? `Шаблон «${migrationPreview.template.name}» сохранён без оболочки. Операция сохранит его страницу и custom fields, добавит копию текущего global draft и повысит ревизию шаблона.` : "Загрузите текущий global draft для preview."}</DialogDescription></DialogHeader>
        {migrationPreview?.source && <div className="space-y-3">
          <div className="rounded-md border border-border bg-muted/40 p-3 text-sm"><p>Шаблон: ревизия {migrationPreview.template.revision} · {migrationPreview.template.digest}</p><p className="mt-1">Источник: global draft #{migrationPreview.source.draft_revision} · {migrationPreview.source.draft_digest}</p></div>
          <section aria-label="Снимок оболочки для миграции"><h3 className="mb-1 text-sm font-medium">Оболочка, которая будет скопирована</h3><pre className="max-h-64 overflow-auto rounded-md border border-border bg-background p-3 text-xs"><code>{JSON.stringify(migrationPreview.source.configuration, null, 2)}</code></pre></section>
          <p className="text-xs leading-5 text-muted-foreground">Проверяются текущая ревизия шаблона и revision/digest draft. При конфликте шаблон не меняется. Старые страницы останутся независимыми.</p>
        </div>}
        {migrationLoading && <p role="status" className="text-sm text-muted-foreground">Проверяем текущую оболочку и мигрируем шаблон…</p>}
        {migrationError && <p role="alert" className="rounded-md border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive">{migrationError}</p>}
        {migrationOutcome && <div className={migrationOutcome.state === "migrated" ? "rounded-md border border-success/30 bg-success/5 p-3 text-sm" : "rounded-md border border-destructive/30 bg-destructive/5 p-3 text-sm"} role={migrationOutcome.state === "migrated" ? "status" : "alert"}>
          {migrationOutcome.state === "migrated" ? <p>Миграция завершена: ревизия {migrationOutcome.revision}, digest {migrationOutcome.digest}.</p> : <p>Миграция не выполнена: {migrationOutcome.error}</p>}
        </div>}
        <DialogFooter>
          <Button type="button" variant="outline" className="min-h-11" disabled={migrationLoading} onClick={() => { setMigrationPreview(null); setMigrationError(""); setMigrationOutcome(null); }}>Закрыть</Button>
          {migrationOutcome?.state === "failed" && migrationPreview && <Button type="button" variant="outline" className="min-h-11" disabled={migrationLoading} onClick={() => void openMigrationPreview(migrationPreview.template)}>Обновить preview</Button>}
          {migrationPreview?.source && !migrationOutcome && <Button type="button" className="min-h-11" disabled={migrationLoading} loading={migrationLoading} onClick={() => void migrateTemplateShell()}>Подтвердить миграцию</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog open={promotionPreview !== null} onOpenChange={(open) => {
      if (promotionSaving) return;
      if (!open) { setPromotionPreview(null); setPromotionError(""); }
    }}>
      <DialogContent className="max-h-[92dvh] overflow-y-auto sm:max-w-5xl">
        <DialogHeader><DialogTitle>Взять оболочку из шаблона</DialogTitle><DialogDescription>{promotionPreview ? `Скопировать оболочку шаблона «${promotionPreview.template.name}», ревизия ${promotionPreview.template.revision}, в общий черновик сайта. Сохранение не запускает публикацию.` : "Загрузите текущий draft оболочки для сравнения."}</DialogDescription></DialogHeader>
        {promotionPreview && templateHasShell(promotionPreview.template.configuration) && <>
          <div className="rounded-md border border-border bg-muted/40 p-3 text-sm"><p>Источник шаблона: revision {promotionPreview.template.revision} · {promotionPreview.template.digest}</p><p className="mt-1">Цель сайта: global draft #{promotionPreview.current.draft_revision} · {promotionPreview.current.draft_digest}</p></div>
          <div className="grid gap-3 lg:grid-cols-2">
            <section aria-label="Текущий global draft"><h3 className="mb-1 text-sm font-medium">Текущий global draft</h3><pre className="max-h-80 overflow-auto rounded-md border border-border bg-background p-3 text-xs"><code>{JSON.stringify(promotionPreview.current.configuration, null, 2)}</code></pre></section>
            <section aria-label="Оболочка шаблона"><h3 className="mb-1 text-sm font-medium">Оболочка из шаблона</h3><pre className="max-h-80 overflow-auto rounded-md border border-border bg-background p-3 text-xs"><code>{JSON.stringify(promotionPreview.template.configuration.document_shell, null, 2)}</code></pre></section>
          </div>
          <p className="text-xs leading-5 text-muted-foreground">При подтверждении используется CAS по текущей ревизии draft. Затем отдельно откройте «Оболочка сайта» и нажмите «Опубликовать», когда будете готовы запускать rebuild по настроенным targets.</p>
        </>}
        {promotionError && <p role="alert" className="rounded-md border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive">{promotionError}</p>}
        {promotionLoading && <p role="status" className="text-sm text-muted-foreground">Загружаем текущий global draft…</p>}
        <DialogFooter>
          <Button type="button" variant="outline" className="min-h-11" disabled={promotionSaving} onClick={() => { setPromotionPreview(null); setPromotionError(""); }}>Закрыть</Button>
          {promotionPreview && <Button type="button" variant="outline" className="min-h-11" disabled={promotionSaving || promotionLoading} onClick={() => void openShellPromotionPreview(promotionPreview.template)}>Обновить сравнение</Button>}
          {promotionPreview && <Button type="button" className="min-h-11" disabled={promotionSaving || promotionLoading} loading={promotionSaving} onClick={() => void saveTemplateShellToGlobalDraft()}>Сохранить draft сайта</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog open={applicationOpen} onOpenChange={(open) => { if (applying) return; setApplicationOpen(open); if (!open) { setApplicationPreview(null); setApplicationResults(null); setApplicationError(""); } }}>
      <DialogContent className="max-h-[92dvh] overflow-y-auto sm:max-w-5xl">
        <DialogHeader><DialogTitle>Применить шаблон</DialogTitle><DialogDescription>{applicationTemplate ? `«${applicationTemplate.name}» создаст отдельный дочерний снапшот для каждой выбранной страницы.` : "Шаблон будет применён к выбранным страницам."}</DialogDescription></DialogHeader>
        <div className="space-y-4">
          <fieldset className="flex flex-wrap gap-4 rounded-md border border-border p-3">
            <legend className="px-1 text-xs font-medium">Область применения</legend>
            <label className="flex min-h-10 items-center gap-2 text-sm"><input type="radio" name="template-application-mode" checked={applicationMode === "single"} disabled={applicationLoading || applying} onChange={() => changeApplicationMode("single")} />Одна страница</label>
            <label className="flex min-h-10 items-center gap-2 text-sm"><input type="radio" name="template-application-mode" checked={applicationMode === "multiple"} disabled={applicationLoading || applying} onChange={() => changeApplicationMode("multiple")} />Несколько страниц</label>
          </fieldset>
          {applicationMode === "single" ? <div className="space-y-1.5"><Label htmlFor="website-apply-page">Страница</Label><select id="website-apply-page" className="h-11 w-full rounded-md border border-input bg-background px-3 text-sm" value={applicationPageIDs[0] ?? ""} disabled={applicationLoading || applying} onChange={(event) => changeApplicationPageIDs(event.currentTarget.value ? [event.currentTarget.value] : [])}>
            <option value="">Выберите страницу</option>
            {pageItems.filter((page) => page.lifecycle_state === "active").map((page) => <option key={page.id} value={page.id}>{page.name}{page.latest_snapshot_state === "ready" ? "" : " · снапшот не готов"}</option>)}
          </select>
          {selectedApplicationPages[0] && <span className="text-xs text-muted-foreground">Последний снапшот: {selectedApplicationPages[0].latest_snapshot_state}</span>}
          </div> : <fieldset className="space-y-2">
            <legend className="text-sm font-medium">Страницы для обновления</legend>
            <div className="max-h-64 divide-y divide-border overflow-auto rounded-md border border-border">
              {pageItems.filter((page) => page.lifecycle_state === "active").map((page) => {
                const disabled = applicationLoading || applying || page.latest_snapshot_state !== "ready";
                return <label key={page.id} className={`flex min-h-12 items-center gap-3 px-3 text-sm ${disabled ? "opacity-60" : "hover:bg-muted/60"}`}>
                  <input type="checkbox" checked={applicationPageIDs.includes(page.id)} disabled={disabled} onChange={(event) => changeApplicationPageIDs(event.currentTarget.checked ? [...applicationPageIDs, page.id] : applicationPageIDs.filter((id) => id !== page.id))} />
                  <span className="min-w-0 flex-1 truncate">{page.name}</span>
                  <span className="text-xs text-muted-foreground">{page.latest_snapshot_state === "ready" ? "Готова" : `Снапшот: ${page.latest_snapshot_state}`}</span>
                </label>;
              })}
              {pageItems.filter((page) => page.lifecycle_state === "active").length === 0 && <p className="p-4 text-sm text-muted-foreground">Нет активных страниц.</p>}
            </div>
            <p className="text-xs text-muted-foreground">Выбрано страниц: {applicationPageIDs.length}. Доступны страницы из загруженного списка.</p>
          </fieldset>}
          {pages.hasNextPage && <Button type="button" size="sm" variant="ghost" onClick={() => void pages.fetchNextPage()} loading={pages.isFetchingNextPage}>Загрузить ещё страницы</Button>}
          {pages.error && <p role="alert" className="text-xs text-destructive">Не удалось загрузить страницы. <button type="button" className="underline underline-offset-2" onClick={() => void pages.refetch()}>Повторить</button></p>}
          {!applicationPreview && <div className="flex flex-wrap items-center gap-2">
            <Button type="button" variant="outline" className="min-h-11" disabled={applicationPageIDs.length === 0 || applicationLoading || applying || pages.hasNextPage && pages.isFetchingNextPage} loading={applicationLoading} onClick={() => void startApplication()}><RefreshCw />Проверить изменения</Button>
          </div>}
          {applicationError && <p role="alert" className="rounded-md border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive">{applicationError}</p>}
          {applicationPreview && <div className="space-y-4">
            <div className="rounded-md border border-amber-500/40 bg-amber-500/5 p-3 text-sm leading-6">
              <p className="font-medium">Будет создано дочерних снапшотов: {applicationPreview.length}. Текущие снапшоты останутся нетронутыми.</p>
              <p className="mt-1 text-muted-foreground">Поля и структуру каждой страницы можно проверить отдельно. Выборы Content сохраняются по стабильным ID; отсутствующие размещения станут orphan. Подтверждение запускает независимый CAS для каждой страницы: результат одной не отменяет остальные.</p>
              <p className="mt-1 text-xs text-muted-foreground">Ревизия шаблона: {applicationPreview[0]?.template.revision}. Конфликты и ошибки будут показаны для каждой страницы.</p>
            </div>
            {applicationPreview.map((preview) => <article key={preview.page.id} className="space-y-3 rounded-lg border border-border p-3 sm:p-4">
              <h3 className="text-sm font-semibold">{preview.page.name} · родитель {preview.snapshot.id} · ревизия {preview.snapshot.revision}</h3>
              <div className="grid gap-3 lg:grid-cols-2">
                <section className="min-w-0 space-y-1" aria-label={`Сейчас: ${preview.page.name}`}><h4 className="text-xs font-medium text-muted-foreground">Сейчас</h4><pre className="max-h-72 overflow-auto rounded-md border border-border bg-muted/40 p-3 text-xs leading-5"><code>{preview.before}</code></pre></section>
                <section className="min-w-0 space-y-1" aria-label={`Будет применено: ${preview.page.name}`}><h4 className="text-xs font-medium text-muted-foreground">Будет применено</h4><pre className="max-h-72 overflow-auto rounded-md border border-border bg-muted/40 p-3 text-xs leading-5"><code>{preview.after}</code></pre></section>
              </div>
            </article>)}
            <p className="text-xs leading-5 text-muted-foreground">Если шаблон или родительский снапшот изменится после preview, сервер отклонит соответствующую операцию по CAS. Для повтора откройте новый preview.</p>
          </div>}
          {applicationResults && <section className="space-y-2 rounded-lg border border-border p-3" aria-labelledby="template-application-results">
            <h3 id="template-application-results" className="text-sm font-semibold">Результаты по страницам</h3>
            <ul className="space-y-2">
              {applicationResults.map((result) => {
                const preview = applicationPreview?.find((item) => item.page.id === result.pageID);
                return <li key={result.pageID} className="rounded-md bg-muted/40 p-3 text-sm">
                  <p className="font-medium">{preview?.page.name ?? result.pageID}: {result.state === "succeeded" ? "снапшот создан" : "не применено"}</p>
                  {result.state === "succeeded" ? <p className="mt-1 text-xs text-muted-foreground">ID снапшота: {result.result.id} · состояние: {result.result.state}</p> : <p role="alert" className="mt-1 text-xs text-destructive">{result.error}</p>}
                </li>;
              })}
            </ul>
          </section>}
        </div>
        <DialogFooter>
          {applicationResults && !applying && <Button type="button" variant="outline" className="min-h-11" onClick={resetApplicationPreview}>Новый preview</Button>}
          <Button type="button" variant="outline" className="min-h-11" disabled={applying} onClick={() => setApplicationOpen(false)}>Закрыть</Button>
          {applicationPreview && !applicationResults && <Button type="button" className="min-h-11" disabled={applying || applicationLoading} loading={applying} onClick={() => void applyTemplate()}><ArrowRight />Подтвердить для {applicationPreview.length} {applicationPreview.length === 1 ? "страницы" : "страниц"}</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>;
}
