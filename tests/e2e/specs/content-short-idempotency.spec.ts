import { expect, test } from "@playwright/test";
import { adminGet, adminWrite, sleep, waitFor } from "../helpers/api";
import { loadRunState, loginAdmin } from "../helpers/target";

interface Workspace {
  revision: number;
  published_revision: number;
}

interface CoordinatorWorkflow {
  id: string;
  owner_engine_id: string;
  state: string;
}

interface CoordinatorWorkflowPage {
  items: CoordinatorWorkflow[];
  next_cursor?: string;
}

interface CoordinatorWorkflowDetail {
  workflow: CoordinatorWorkflow;
}

test("CONTENT-006 replays a locale publication with a one-character key exactly once", async ({ browser }) => {
  await loadRunState();
  const session = await loginAdmin(browser);
  const listPublicationWorkflows = async () => {
    const workflows: CoordinatorWorkflow[] = [];
    const seenCursors = new Set<string>();
    let before = "";
    for (let page = 0; page < 1000; page += 1) {
      const query = new URLSearchParams({ limit: "100" });
      if (before) query.set("before", before);
      const response = await adminGet<CoordinatorWorkflowPage>(
        session.context.request,
        session.headers,
        `/api/coordinator/workflows?${query.toString()}`,
      );
      expect(response.status, "Coordinator workflow list status").toBe(200);
      workflows.push(...response.body.items.filter((workflow) => workflow.owner_engine_id === "engine.publication"));
      const next = response.body.next_cursor ?? "";
      if (!next) return workflows;
      expect(seenCursors.has(next), "Coordinator workflow cursor must advance without cycles").toBe(false);
      seenCursors.add(next);
      before = next;
    }
    throw new Error("Coordinator workflow inventory exceeded 1000 pages");
  };

  const initialWorkspace = await adminGet<Workspace>(
    session.context.request,
    session.headers,
    "/api/admin/content/workspace?locale=en-US",
  );
  expect(initialWorkspace.status, "global en-US workspace status").toBe(200);
  const before = await listPublicationWorkflows();
  const request = {
    body: { expected_revision: initialWorkspace.body.revision },
    extraHeaders: { "Idempotency-Key": "x" },
  };
  const first = await adminWrite<Workspace>(
    session.context.request,
    session.headers,
    "POST",
    "/api/admin/content/workspace/publish?locale=en-US",
    request,
  );
  expect(first.status, "first short-key publication status").toBe(200);
  expect(first.body.revision, "publication advances the workspace once").toBe(initialWorkspace.body.revision + 1);
  expect(first.body.published_revision, "publication advances the locale revision once").toBe(
    initialWorkspace.body.published_revision + 1,
  );

  const replay = await adminWrite<Workspace>(
    session.context.request,
    session.headers,
    "POST",
    "/api/admin/content/workspace/publish?locale=en-US",
    request,
  );
  expect(replay.status, "same short-key request replay status").toBe(200);
  expect(replay.body.revision, "replay returns the original workspace revision").toBe(first.body.revision);
  expect(replay.body.published_revision, "replay returns the original publication revision").toBe(
    first.body.published_revision,
  );

  const afterReplay = await adminGet<Workspace>(
    session.context.request,
    session.headers,
    "/api/admin/content/workspace?locale=en-US",
  );
  expect(afterReplay.status, "workspace read after replay status").toBe(200);
  expect(afterReplay.body.revision, "replay does not commit a second workspace revision").toBe(first.body.revision);
  expect(afterReplay.body.published_revision, "replay does not create a second locale publication").toBe(
    first.body.published_revision,
  );

  await waitFor(
    "exactly one durable publication workflow",
    listPublicationWorkflows,
    (workflows) => workflows.length >= before.length + 1,
  );
  const started = (await listPublicationWorkflows()).filter(
    (workflow) => !before.some((previous) => previous.id === workflow.id),
  );
  expect(started, "one publication request creates one durable workflow").toHaveLength(1);
  const completed = await waitFor(
    "short-key publication workflow completion",
    async () =>
      adminGet<CoordinatorWorkflowDetail>(
        session.context.request,
        session.headers,
        `/api/coordinator/workflows/${encodeURIComponent(started[0]!.id)}?limit=100`,
      ),
    (response) => response.status === 200 && response.body.workflow.state === "succeeded",
  );
  expect(completed.body.workflow.state, "durable publication workflow state").toBe("succeeded");

  for (let sample = 0; sample < 5; sample += 1) {
    await sleep(300);
    expect(await listPublicationWorkflows(), "replay does not enqueue a delayed duplicate workflow").toHaveLength(
      before.length + 1,
    );
  }
  console.log("PASS CONTENT-006");
});
