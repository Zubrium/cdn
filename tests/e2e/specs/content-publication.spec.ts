import { expect, test } from "@playwright/test";
import { adminGet, adminWrite } from "../helpers/api";
import { loadRunState, loginAdmin, publicURL } from "../helpers/target";

const contentPlacementID = "c1ad2ed7-2543-41e8-8b3a-4a06fe4f2aaa";

interface ContentRecord {
  id: string;
  entity_id: string;
  values: Record<string, unknown>;
}

interface Workspace {
  revision: number;
  records: ContentRecord[];
  published_revision: number;
}

test("CONTENT-005 publishes feature-backed records and keeps private media bytes private", async ({ browser }) => {
  const state = await loadRunState();
  const session = await loginAdmin(browser);
  const workspaceResult = await adminGet<Workspace>(
    session.context.request,
    session.headers,
    "/api/admin/content/workspace?locale=en-US",
  );
  expect(workspaceResult.status, "global locale workspace status").toBe(200);

  const publishedTitle = `content-005-published-${state.runId}`;
  const draftTitle = `content-005-draft-${state.runId}`;
  const saved = await adminWrite<Workspace>(
    session.context.request,
    session.headers,
    "PUT",
    "/api/admin/content/workspace?locale=en-US",
    {
      body: {
        expected_revision: workspaceResult.body.revision,
        records: [
          {
            client_key: "content-005-published-article",
            entity_id: state.contentEntityID,
            sort_order: 0,
            values: { title: publishedTitle, cover: state.privateMediaID },
          },
        ],
      },
      extraHeaders: { "Idempotency-Key": `e2e-${state.runId}-content-005-record` },
    },
  );
  expect(saved.status, "saved model-backed draft status").toBe(200);
  const publishedRecord = saved.body.records.find((record) => record.values.title === publishedTitle);
  expect(publishedRecord?.id, "new model-backed draft record ID").toBeTruthy();
  const publishedRecordID = publishedRecord!.id;

  const pagePath = `/api/admin/content/pages/${encodeURIComponent(state.pageID)}/selections?locale=en-US`;
  const selectionState = await adminGet<{
    revision: number;
    selection_revision: number;
    selections: Array<{ placement_id: string; input_key: string; mode: string; record_ids?: string[] }>;
  }>(session.context.request, session.headers, pagePath);
  expect(selectionState.status, "page-ID selections status").toBe(200);
  const nextSelections = selectionState.body.selections.filter(
    (item) => !(item.placement_id === contentPlacementID && item.input_key === "articles"),
  );
  nextSelections.push({
    placement_id: contentPlacementID,
    input_key: "articles",
    mode: "ids",
    record_ids: [publishedRecordID],
  });
  const savedSelections = await adminWrite(
    session.context.request,
    session.headers,
    "PUT",
    pagePath,
    {
      body: {
        expected_revision: selectionState.body.revision,
        expected_selection_revision: selectionState.body.selection_revision,
        selections: nextSelections,
      },
      extraHeaders: { "Idempotency-Key": `e2e-${state.runId}-content-005-selection` },
    },
  );
  expect(savedSelections.status, "stable page selection save status").toBe(200);

  const currentWorkspace = await adminGet<Workspace>(
    session.context.request,
    session.headers,
    "/api/admin/content/workspace?locale=en-US",
  );
  expect(currentWorkspace.body.revision, "selection mutation advances locale revision").toBe(
    saved.body.revision + 1,
  );

  const publish = await adminWrite<Workspace>(
    session.context.request,
    session.headers,
    "POST",
    "/api/admin/content/workspace/publish?locale=en-US",
    {
      body: { expected_revision: currentWorkspace.body.revision },
      extraHeaders: { "Idempotency-Key": `e2e-${state.runId}-content-005-publish` },
    },
  );
  expect(publish.status, "atomic locale publication status").toBe(200);

  const publicContentResponse = await session.context.request.get(`${publicURL}${state.contentRuntimePath}`);
  expect(publicContentResponse.status(), "configured public content runtime status").toBe(200);
  expect(publicContentResponse.headers()["cache-control"], "public content is not cached").toBe("no-store");
  const publicContentText = await publicContentResponse.text();
  const publicContent = JSON.parse(publicContentText) as {
    locale: string;
    records: ContentRecord[];
    selections: Array<{ page_id?: string; placement_id: string; input_key: string; record_ids?: string[] }>;
  };
  expect(publicContent.locale, "published locale").toBe("en-US");
  const publicRecord = publicContent.records.find((record) => record.id === publishedRecordID);
  expect(publicRecord?.values.title, "published model value").toBe(publishedTitle);
  expect(publicRecord?.values.cover, "published media reference remains an ID").toBe(state.privateMediaID);
  expect(publicContent.selections).toContainEqual({
    page_id: state.pageID,
    placement_id: contentPlacementID,
    input_key: "articles",
    mode: "ids",
    record_ids: [publishedRecordID],
  });
  expect(publicContentText, "private file contents never enter public Content JSON").not.toContain(
    `private-e2e-media-${state.runId}`,
  );

  const mediaPath = `${state.contentRuntimePath}/${encodeURIComponent(state.privateMediaID)}`;
  const privateFileAttempt = await session.context.request.get(`${publicURL}${mediaPath}`);
  expect(privateFileAttempt.status(), "unconfigured private media path status").toBe(404);
  expect(await privateFileAttempt.text(), "private media bytes are not returned by public route").not.toContain(
    `private-e2e-media-${state.runId}`,
  );

  const latestDraft = await adminGet<Workspace>(
    session.context.request,
    session.headers,
    "/api/admin/content/workspace?locale=en-US",
  );
  const draftSave = await adminWrite<Workspace>(
    session.context.request,
    session.headers,
    "PUT",
    "/api/admin/content/workspace?locale=en-US",
    {
      body: {
        expected_revision: latestDraft.body.revision,
        records: [
          {
            id: publishedRecordID,
            entity_id: state.contentEntityID,
            sort_order: 0,
            values: { title: draftTitle, cover: state.privateMediaID },
          },
        ],
      },
      extraHeaders: { "Idempotency-Key": `e2e-${state.runId}-content-005-draft-only` },
    },
  );
  expect(draftSave.status, "post-publication draft save status").toBe(200);
  const unchangedPublic = await session.context.request.get(`${publicURL}${state.contentRuntimePath}`);
  expect(unchangedPublic.status(), "public runtime remains available after draft-only save").toBe(200);
  const unchangedText = await unchangedPublic.text();
  expect(unchangedText, "draft-only value does not replace published value").toContain(publishedTitle);
  expect(unchangedText, "draft-only value is not public").not.toContain(draftTitle);
});
