import { expect, test } from "@playwright/test";
import { adminGet } from "../helpers/api";
import { loadRunState, loginAdmin } from "../helpers/target";

interface ContentWorkspace {
  records: Array<{ id: string; values: Record<string, unknown> }>;
}

interface SnapshotView {
  id: string;
  payload: { config: { pages: Array<{ id: string; placements: Array<{ id: string; arguments: Record<string, unknown> }> }> } };
}

function escapeRegex(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function isLiteralArgument(value: unknown, expected: string): boolean {
  if (value === null || typeof value !== "object" || Array.isArray(value)) return false;
  const binding = value as Record<string, unknown>;
  return binding.source === "literal" && binding.value === expected;
}

async function openMediaPicker(page: import("@playwright/test").Page, buttonName: RegExp | string) {
  await page.getByRole("button", { name: buttonName, exact: typeof buttonName === "string" }).click();
  const dialog = page.getByRole("dialog", { name: /Выбрать медиа|Выбрать:/u });
  await expect(dialog).toBeVisible();
  return dialog;
}

async function selectMedia(
  dialog: import("@playwright/test").Locator,
  fileName: string,
  confirm: boolean,
) {
  await dialog.getByRole("textbox", { name: "Поиск медиа" }).fill(fileName);
  const tile = dialog.getByRole("button", { name: new RegExp(escapeRegex(fileName), "u") });
  await expect(tile).toBeVisible();
  await tile.click();
  if (confirm) await dialog.getByRole("button", { name: "Выбрать", exact: true }).click();
}

async function waitForWorkspaceValue(
  context: import("@playwright/test").BrowserContext,
  headers: Record<string, string>,
  recordID: string,
  expected: string,
) {
  await expect.poll(async () => {
    const result = await adminGet<ContentWorkspace>(context.request, headers, "/api/admin/content/workspace?locale=en-US");
    return result.body.records.find((record) => record.id === recordID)?.values.cover;
  }).toBe(expected);
}

test("E2E-MEDIA-001 prepares Site arguments and Content dataInputs without losing the previous selection", async ({ browser }) => {
  const state = await loadRunState();
  const session = await loginAdmin(browser);
  const { context, headers, page } = session;
  const privateName = `private-media-${state.runId}.png`;
  const alternateName = `alternate-media-${state.runId}.png`;
  let childSnapshotID = "";
  try {
    // This placement is only a local Site draft. Its preparation must resolve
    // the exact ready feature-catalog version, not a persisted placement.
    const siteQuery = new URLSearchParams({ snapshot: state.snapshotID, page_id: state.pageID });
    await page.goto(`/admin/site/pages/${encodeURIComponent(state.pageID)}?${siteQuery}`);
    const pageName = page.getByRole("textbox", { name: "Название страницы" });
    try {
      await expect(pageName).toHaveValue(`E2E ${state.runId}`);
    } catch (error) {
      const visibleText = await page.locator("body").innerText().catch(() => "<body text unavailable>");
      throw new Error(`Site page editor did not load at ${page.url()}: ${visibleText.slice(0, 2000)}; ${String(error)}`);
    }
    await page.getByLabel("Фича").selectOption({ label: `Версия ${state.featureVersion}` });
    await page.getByRole("button", { name: "Добавить", exact: true }).click();
    await expect(page.getByRole("heading", { name: "E2E Page", exact: true })).toBeVisible();

    const argumentRequestPromise = page.waitForRequest((request) =>
      request.method() === "POST" && new URL(request.url()).pathname.endsWith("/api/admin/media/derivatives") &&
      request.postDataJSON().schema_kind === "arguments",
    );
    const argumentDialog = await openMediaPicker(page, "Hero image");
    await selectMedia(argumentDialog, alternateName, true);
    const argumentRequest = await argumentRequestPromise;
    const argumentTarget = argumentRequest.postDataJSON() as Record<string, unknown>;
    const argumentResponse = await argumentRequest.response();
    expect(argumentResponse?.status()).toBe(202);
    expect(argumentTarget).toMatchObject({
      feature_key: state.featureKey,
      feature_version: state.featureVersion,
      schema_kind: "arguments",
      field_path: "/hero",
      source_file_id: state.alternateMediaID,
    });
    expect(argumentTarget).not.toHaveProperty("snapshot_id");
    expect(argumentTarget).not.toHaveProperty("placement_id");
    expect(argumentRequest.headers()["idempotency-key"]).toBeTruthy();
    await expect(page.getByRole("button", { name: "Hero image", exact: true })).toContainText("Файл выбран");

    const saveSnapshotResponse = page.waitForResponse((response) =>
      response.request().method() === "POST" && new URL(response.url()).pathname === "/api/admin/snapshots",
    );
    await page.getByRole("button", { name: "Сохранить", exact: true }).click();
    const savedSnapshot = await saveSnapshotResponse;
    expect(savedSnapshot.status()).toBe(202);
    childSnapshotID = ((await savedSnapshot.json()) as { id: string }).id;
    await expect.poll(async () => {
      const current = await adminGet<{ state: string }>(context.request, headers, `/api/admin/snapshots/${encodeURIComponent(childSnapshotID)}`);
      return current.body.state;
    }).toBe("ready");
    // Background refresh can remove the pending-state button between visibility and click.
    // Reopen the selected child and verify that the saved choice survives a fresh editor.
    await expect(page).toHaveURL((url) =>
      url.searchParams.get("snapshot") === childSnapshotID && url.searchParams.get("page_id") === state.pageID,
    );
    await page.reload();
    await expect(page.getByRole("heading", { name: "E2E Page", exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Hero image", exact: true })).toContainText("Файл выбран");
    const savedSite = await adminGet<SnapshotView>(context.request, headers, `/api/admin/snapshots/${encodeURIComponent(childSnapshotID)}`);
    const savedPlacement = savedSite.body.payload.config.pages.find((item) => item.id === state.pageID)?.placements.find((item) => isLiteralArgument(item.arguments.hero, state.alternateMediaID));
    expect(savedPlacement?.arguments.hero).toEqual({ source: "literal", value: state.alternateMediaID });

    await context.route("**/api/admin/media/derivatives", async (route) => {
      const body = route.request().postDataJSON() as Record<string, unknown>;
      if (body.schema_kind === "arguments" && body.source_file_id === state.privateMediaID) {
        await route.fulfill({ status: 403, contentType: "application/json", body: JSON.stringify({ error: { code: "forbidden", message: "permission denied" } }) });
        return;
      }
      await route.continue();
    });
    const failedArgumentRequest = page.waitForRequest((request) =>
      request.method() === "POST" && new URL(request.url()).pathname.endsWith("/api/admin/media/derivatives"),
    );
    const failedArgumentDialog = await openMediaPicker(page, "Hero image");
    await selectMedia(failedArgumentDialog, privateName, true);
    const rejectedArgumentRequest = await failedArgumentRequest;
    expect(rejectedArgumentRequest.postDataJSON()).toMatchObject({ schema_kind: "arguments", source_file_id: state.privateMediaID });
    expect((await rejectedArgumentRequest.response())?.status()).toBe(403);
    await expect(page.getByText(/permission denied|forbidden|Недостаточно прав/u)).toBeVisible();
    await failedArgumentDialog.getByRole("button", { name: "Отмена", exact: true }).click();
    await expect(page.getByRole("button", { name: "Hero image", exact: true })).toContainText("Файл выбран");
    const afterArgumentFailure = await adminGet<SnapshotView>(context.request, headers, `/api/admin/snapshots/${encodeURIComponent(childSnapshotID)}`);
    const unchangedSiteValue = afterArgumentFailure.body.payload.config.pages.find((item) => item.id === state.pageID)?.placements.find((item) => isLiteralArgument(item.arguments.hero, state.alternateMediaID));
    expect(unchangedSiteValue?.arguments.hero).toEqual({ source: "literal", value: state.alternateMediaID });
    await context.unroute("**/api/admin/media/derivatives");

    // Global Content remains locale scoped. The editor resolves media profiles
    // from every active page's latest trusted placement projection.
    await page.goto(`/admin/content/entities/e2e_article/records/${encodeURIComponent(state.publishedRecordID)}?locale=en-US`);
    await expect(page.getByRole("textbox", { name: "Title", exact: true })).toHaveValue(`published-${state.runId}`);
    await expect(page.getByRole("button", { name: /Заменить Private cover/u })).toBeVisible();

    const cancelledDialog = await openMediaPicker(page, /Заменить Private cover/u);
    await selectMedia(cancelledDialog, alternateName, false);
    await cancelledDialog.getByRole("button", { name: "Отмена", exact: true }).click();
    await waitForWorkspaceValue(context, headers, state.publishedRecordID, state.privateMediaID);

    const inputRequestPromise = page.waitForRequest((request) =>
      request.method() === "POST" && new URL(request.url()).pathname.endsWith("/api/admin/media/derivatives") &&
      request.postDataJSON().schema_kind === "dataInputs",
    );
    const inputDialog = await openMediaPicker(page, /Заменить Private cover/u);
    await selectMedia(inputDialog, alternateName, true);
    const inputRequest = await inputRequestPromise;
    const inputTarget = inputRequest.postDataJSON() as Record<string, unknown>;
    expect((await inputRequest.response())?.status()).toBe(202);
    expect(inputTarget).toMatchObject({
      snapshot_id: childSnapshotID,
      placement_id: "c1ad2ed7-2543-41e8-8b3a-4a06fe4f2aaa",
      schema_kind: "dataInputs",
      field_path: "/articles/cover",
      source_file_id: state.alternateMediaID,
    });
    expect(inputRequest.headers()["idempotency-key"]).toBeTruthy();
    await waitForWorkspaceValue(context, headers, state.publishedRecordID, state.alternateMediaID);

    await context.route("**/api/admin/media/derivatives", async (route) => {
      const body = route.request().postDataJSON() as Record<string, unknown>;
      if (body.schema_kind === "dataInputs" && body.source_file_id === state.privateMediaID) {
        await route.fulfill({ status: 403, contentType: "application/json", body: JSON.stringify({ error: { code: "forbidden", message: "permission denied" } }) });
        return;
      }
      await route.continue();
    });
    const failedInputRequest = page.waitForResponse((response) =>
      response.request().method() === "POST" && new URL(response.url()).pathname.endsWith("/api/admin/media/derivatives") &&
      response.request().postDataJSON().schema_kind === "dataInputs" &&
      response.request().postDataJSON().source_file_id === state.privateMediaID,
    );
    const failedInputDialog = await openMediaPicker(page, /Заменить Private cover/u);
    await selectMedia(failedInputDialog, privateName, true);
    expect((await failedInputRequest).status()).toBe(403);
    await expect(page.getByText(/permission denied|forbidden|Недостаточно прав/u)).toBeVisible();
    await failedInputDialog.getByRole("button", { name: "Отмена", exact: true }).click();
    await waitForWorkspaceValue(context, headers, state.publishedRecordID, state.alternateMediaID);

    // Restore the fixture's original draft so later browser scenarios remain independent.
    await context.unroute("**/api/admin/media/derivatives");
    const restoreRequestPromise = page.waitForRequest((request) =>
      request.method() === "POST" && new URL(request.url()).pathname.endsWith("/api/admin/media/derivatives") &&
      request.postDataJSON().schema_kind === "dataInputs" &&
      request.postDataJSON().source_file_id === state.privateMediaID,
    );
    const restoreDialog = await openMediaPicker(page, /Заменить Private cover/u);
    await selectMedia(restoreDialog, privateName, true);
    expect((await (await restoreRequestPromise).response())?.status()).toBe(202);
    await waitForWorkspaceValue(context, headers, state.publishedRecordID, state.privateMediaID);
  } finally {
    await context.close();
  }
});
