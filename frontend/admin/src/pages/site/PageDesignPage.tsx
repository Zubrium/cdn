import { Link, useParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/api";
import { ErrorState, LoadingPage, useDocumentTitle } from "@/components/common/page";
import { DesignEditor } from "./DesignSystemPage";

export default function PageDesignPage() {
  const { pageId = "" } = useParams();
  const client = useQueryClient();
  useDocumentTitle("Дизайн страницы");
  const page = useQuery({
    queryKey: ["site", "feature-tree-page", pageId],
    queryFn: ({ signal }) => api.website.page(pageId, signal),
    refetchInterval: (query) => query.state.data?.latest_snapshot_state === "provisioning" ? 1500 : false,
  });
  const snapshotId = page.data?.latest_snapshot_id ?? "";
  const design = useQuery({
    queryKey: ["snapshot-design-system", snapshotId],
    queryFn: ({ signal }) => api.website.snapshotDesignSystem(snapshotId, signal),
    enabled: page.data?.latest_snapshot_state === "ready",
  });
  if (page.error || design.error) return <ErrorState error={page.error ?? design.error} />;
  if (page.data?.latest_snapshot_state === "failed") return <p role="alert">Подготовка снапшота завершилась ошибкой.</p>;
  if (!design.data) return <LoadingPage label="Загружаем дизайн страницы…" />;
  return <div className="space-y-5 px-4 py-6 sm:px-7">
    <Link to={`/site/pages/${pageId}`} className="text-sm text-muted-foreground underline">К дереву страницы</Link>
    <DesignEditor key={snapshotId} workspace={design.data} onSaved={() => {
      void client.invalidateQueries({ queryKey: ["site", "feature-tree-page", pageId] });
      void client.invalidateQueries({ queryKey: ["site", "website-pages"] });
    }} />
  </div>;
}
