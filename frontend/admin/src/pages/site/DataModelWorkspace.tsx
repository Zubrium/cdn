import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Outlet } from "react-router-dom";
import { toast } from "sonner";
import { api, isApiError } from "@/api";
import { ErrorState, LoadingPage, useDocumentTitle, useUnsavedChangesGuard } from "@/components/common/page";
import { useConfirm } from "@/components/common/confirm";
import { Button } from "@/components/ui/button";
import type { DataModel } from "@/types";
import { emptyDataModel } from "./components/data-model/model-operations";

type DataModelWorkspaceValue = {
  dataModel: DataModel;
  updateDataModel: (next: DataModel | ((current: DataModel) => DataModel)) => void;
};

const WorkspaceContext = createContext<DataModelWorkspaceValue | null>(null);

function isDataModelPath(path: string): boolean {
  return path === "/content/data-model" || path.startsWith("/content/data-model/");
}

export function useDataModelWorkspace(): DataModelWorkspaceValue {
  const value = useContext(WorkspaceContext);
  if (!value) throw new Error("useDataModelWorkspace must be used inside DataModelWorkspace");
  return value;
}

export default function DataModelWorkspace({ children }: { children?: ReactNode }) {
  useDocumentTitle("Модель данных");
  const confirm = useConfirm();
  const queryClient = useQueryClient();
  const [dataModel, setDataModel] = useState<DataModel>(() => emptyDataModel());
  const [savedDataModel, setSavedDataModel] = useState<DataModel | null>(null);
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [conflict, setConflict] = useState(false);
  const currentModel = useRef(dataModel);
  const savedModel = useRef<DataModel | null>(null);
  const revisionRef = useRef(0);
  const requestNumber = useRef(0);
  const savingRef = useRef(false);
  const dirty = savedDataModel !== null && JSON.stringify(dataModel) !== JSON.stringify(savedDataModel);
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;

  const reload = useCallback(async () => {
    const request = ++requestNumber.current;
    setLoading(true);
    setError(null);
    try {
      let model: DataModel;
      let modelRevision: number;
      try {
        const response = await api.website.contentModel();
        model = response.dataModel;
        modelRevision = response.modelRevision;
      } catch (reason) {
        if (!isApiError(reason) || reason.status !== 404) throw reason;
        model = emptyDataModel();
        modelRevision = 0;
      }
      if (request !== requestNumber.current) return;
      currentModel.current = model;
      savedModel.current = model;
      revisionRef.current = modelRevision;
      setDataModel(model);
      setSavedDataModel(model);
      setRevision(modelRevision);
      setConflict(false);
    } catch (reason) {
      if (request === requestNumber.current) setError(reason);
    } finally {
      if (request === requestNumber.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void reload();
  }, [reload]);

  const updateDataModel = useCallback((next: DataModel | ((current: DataModel) => DataModel)) => {
    setDataModel((current) => {
      const updated = typeof next === "function" ? next(current) : next;
      currentModel.current = updated;
      return updated;
    });
  }, []);

  const save = useCallback(async () => {
    if (savingRef.current || !savedModel.current) return false;
    savingRef.current = true;
    setSaving(true);
    const submitted = currentModel.current;
    try {
      const response = await api.website.saveContentModel(revisionRef.current, submitted);
      const canonical = response.dataModel;
      revisionRef.current = response.modelRevision;
      savedModel.current = canonical;
      setRevision(response.modelRevision);
      setSavedDataModel(canonical);
      setConflict(false);
      if (JSON.stringify(currentModel.current) === JSON.stringify(submitted)) {
        currentModel.current = canonical;
        setDataModel(canonical);
      }
      await queryClient.invalidateQueries({ queryKey: ["content"] });
      toast.success("Системная модель данных сохранена");
      return true;
    } catch (reason) {
      if (isApiError(reason) && reason.status === 409) setConflict(true);
      toast.error(reason instanceof Error ? `Модель не сохранена: ${reason.message}` : "Модель не сохранена");
      return false;
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  }, [queryClient]);

  const reloadAfterConfirm = useCallback(async () => {
    if (dirtyRef.current && !(await confirm({
      title: "Загрузить актуальную версию модели?",
      description: "Несохранённые изменения будут заменены последней версией с сервера.",
      confirmLabel: "Загрузить",
      cancelLabel: "Остаться",
      destructive: true,
    }))) return;
    await reload();
  }, [confirm, reload]);

  const guard = useUnsavedChangesGuard(dirty, undefined, {
    allowPathChange: (current, next) => isDataModelPath(current) && isDataModelPath(next),
    description: "Несохранённая системная модель будет потеряна. Сохраните изменения или покиньте редактор.",
  });
  const context = useMemo(() => ({ dataModel, updateDataModel }), [dataModel, updateDataModel]);

  if (loading) return <LoadingPage label="Загружаем системную модель данных…" />;
  if (error) return <div className="page-grid"><ErrorState error={error} title="Не удалось загрузить модель данных" onRetry={() => void reload()} /></div>;

  return <WorkspaceContext.Provider value={context}>
    {guard.dialog}
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-2">
        <span className="text-xs text-muted-foreground">Общая модель сайта</span>
        <span role="status" aria-live="polite" className={`text-xs ${dirty ? "text-warning" : "text-success"}`}>{dirty ? "Есть изменения" : `Сохранено · версия ${revision}`}</span>
        {conflict && <Button type="button" size="sm" variant="outline" disabled={saving} onClick={() => void reloadAfterConfirm()}>Загрузить актуальную версию</Button>}
        <Button type="button" size="sm" className="ml-auto h-11 sm:h-9" disabled={!dirty || saving} onClick={() => void save()}>{saving ? "Сохраняем…" : "Сохранить модель"}</Button>
      </div>
      <div className="min-h-0 flex-1">{children ?? <Outlet />}</div>
    </div>
  </WorkspaceContext.Provider>;
}
