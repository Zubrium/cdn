import { expect, test } from "@playwright/test";
import {
  adminGet,
  adminWrite,
  getFileContent,
  getRoute,
  getWorkspace,
  localeManifest,
  sleep,
  waitFor,
} from "../helpers/api";
import { loadRunState, loginAdmin, publicURL } from "../helpers/target";

interface Manifest {
  format?: string;
  document?: { file_id?: string };
}

interface DraftRecord {
  id: string;
  entity_id: string;
  sort_order: number;
  values: Record<string, unknown>;
}

interface DraftWorkspace {
  revision: number;
  published_revision: number;
  records: DraftRecord[];
}

test("WEB-030 hydrates two prerendered placements on their original roots", async ({ browser }) => {
  const state = await loadRunState();
  const path = state.routes[0]!.path;
  const initialContext = await browser.newContext({ javaScriptEnabled: false });
  const hydratedContext = await browser.newContext();
  try {
    const initial = await initialContext.newPage();
    const response = await initial.goto(publicURL + path);
    expect(response?.status()).toBe(200);
    const html = await response!.text();
    expect(html).toContain("\\u003c/script> marker");
    expect(html).not.toContain("Sibling </script> marker");
    const roots = initial.locator("main [data-feature-placement]");
    await expect(initial.locator("main")).toHaveCount(1);
    await expect(roots).toHaveCount(2);
    await expect(initial.locator("main [data-feature-placement] [data-feature-placement]")).toHaveCount(0);
    await expect(roots.nth(0).getByRole("heading", { level: 1 })).toHaveText(`published-${state.runId}`);
    await expect(roots.nth(1).getByRole("heading", { level: 2 })).toHaveText("Sibling </script> marker");
    await expect(roots.nth(1).locator("h2")).toHaveCSS("text-decoration-line", "underline");
    const ids = await roots.evaluateAll((elements) => elements.map((element) => element.getAttribute("data-feature-placement")!));
    const initialMarkup = await roots.evaluateAll((elements) => elements.map((element) => element.innerHTML));

    const page = await hydratedContext.newPage();
    const pageErrors: string[] = [];
    page.on("pageerror", (error) => pageErrors.push(error.message));
    await page.goto(publicURL + path);
    const [mainID, siblingID] = ids;
    await expect(page.locator(`[data-feature-placement="${mainID}"] h1`)).toHaveAttribute("data-hydrated", "true");
    await expect(page.locator(`[data-feature-placement="${siblingID}"]`)).toHaveAttribute("data-hydrate-attempted", "true");
    const finalRoots = page.locator("main [data-feature-placement]");
    expect(await finalRoots.evaluateAll((elements) => elements.map((element) => element.getAttribute("data-feature-placement")!))).toEqual(ids);
    expect(await finalRoots.evaluateAll((elements) => elements.map((element) => {
      const copy = element.cloneNode(true) as Element;
      copy.querySelector("[data-hydrated]")?.removeAttribute("data-hydrated");
      return copy.innerHTML;
    }))).toEqual(initialMarkup);
    expect(pageErrors).toEqual([]);
    const bootstrap = JSON.parse((await page.locator("#website-bootstrap").textContent())!);
    expect(bootstrap.placements.map((placement: { context: { route: { path: string } } }) => placement.context.route.path)).toEqual([path, path, path]);
    for (const { context } of bootstrap.placements) {
      expect(Object.keys(context)).not.toContain("credential");
      expect(Object.keys(context)).not.toContain("token");
    }
    expect((await hydratedContext.request.get(`${publicURL}${path.replace(/\/$/, "")}/assets/unlisted.mjs`)).status()).toBe(404);
  } finally {
    await initialContext.close();
    await hydratedContext.close();
  }
});

test("E2E-PUB-001 publishes one locale across every configured route target", async ({ browser }) => {
  const state = await loadRunState();
  const session = await loginAdmin(browser);
  const publicContext = await browser.newContext();

  const initial = await Promise.all(
    state.routes.map(async (route) => {
      const view = await getRoute(session, route.id);
      return {
        route,
        en: localeManifest(view.body, "en-US"),
        de: localeManifest(view.body, "de-DE"),
      };
    }),
  );
  for (const entry of initial) {
    expect(entry.en, `initial en-US artifact on ${entry.route.path}`).toBe(
      entry.route.initial["en-US"],
    );
    expect(entry.de, `initial de-DE artifact on ${entry.route.path}`).toBe(
      entry.route.initial["de-DE"],
    );
  }

  const workspaceResult = await adminGet<DraftWorkspace>(
    session.context.request,
    session.headers,
    "/api/admin/content/workspace?locale=en-US",
  );
  expect(workspaceResult.status, "global draft workspace status").toBe(200);
  const workspace = workspaceResult.body;
  const pageSelections = await adminGet<{
    page_id?: string;
    locale?: string;
    selections?: unknown[];
    orphaned_selections?: unknown[];
  }>(
    session.context.request,
    session.headers,
    `/api/admin/content/pages/${encodeURIComponent(state.pageID)}/selections?locale=en-US`,
  );
  expect(pageSelections.status, "page-ID Content selections status").toBe(200);
  expect(pageSelections.body.page_id, "stable page selection scope").toBe(state.pageID);
  expect(pageSelections.body.locale, "page selection locale").toBe("en-US");
  expect(pageSelections.body.selections).toBeTruthy();
  expect(pageSelections.body.orphaned_selections).toBeTruthy();

  const publish = await adminWrite<{ published_revision?: number }>(
    session.context.request,
    session.headers,
    "POST",
    "/api/admin/content/workspace/publish?locale=en-US",
    {
      body: {
        expected_revision: workspace.revision,
      },
      extraHeaders: { "Idempotency-Key": `e2e-${state.runId}-pub-en` },
    },
  );
  expect(publish.status, "content publication status").toBe(200);

  const activated = await waitFor(
    "en-US fan-out activation",
    async () =>
      Promise.all(
        state.routes.map(async (route) => {
          const view = await getRoute(session, route.id);
          return { path: route.path, manifest: localeManifest(view.body, "en-US") };
        }),
      ),
    (routes) => routes.every((route) => route.manifest !== routePathInitial(route.path)),
    180_000,
  );

  for (const route of activated) {
    const original = initial.find((entry) => entry.route.path === route.path)!;
    expect(route.manifest, `published en-US artifact on ${route.path}`).not.toBe(original.en);
  }

  const unchanged = await Promise.all(
    state.routes.map(async (route) => {
      const view = await getRoute(session, route.id);
      return localeManifest(view.body, "de-DE");
    }),
  );
  unchanged.forEach((manifest, index) => {
    expect(manifest, `de-DE target on ${state.routes[index].path}`).toBe(
      state.routes[index].initial["de-DE"],
    );
  });

  for (const route of state.routes) {
    const view = await getRoute(session, route.id);
    const enManifestID = localeManifest(view.body, "en-US");
    const deManifestID = localeManifest(view.body, "de-DE");
    expect(enManifestID, "locale-specific en-US manifest identity").not.toBe(deManifestID);

    const enManifest = await getFileContent(session, enManifestID);
    expect(enManifest.status, "en-US manifest read").toBe(200);
    expect((enManifest.body as Manifest).format, "artifact format").toBe("static-page-artifact/v1");
    const documentID = (enManifest.body as Manifest).document?.file_id;
    expect(documentID, "manifest document file id").toBeTruthy();
    const document = await getFileContent(session, documentID!);
    expect(document.status, "en-US document read").toBe(200);
    expect(document.text, "en-US locale marker in artifact document").toContain('lang="en-US"');
    expect(document.text, "rendered locale marker in artifact document").toContain("data-rendered=\"en-US\"");

    const en = await publicContext.request.get(`${publicURL}${route.path}`, {
      headers: { "Accept-Language": "en-US" },
    });
    expect(en.status(), `public en-US GET ${route.path}`).toBe(200);
    expect(await en.text(), `public en-US locale ${route.path}`).toContain('lang="en-US"');

    const hydrated = await publicContext.newPage();
    try {
      await hydrated.goto(`${publicURL}${route.path}`);
      const heading = hydrated.getByRole("heading", { level: 1 });
      await expect(heading).toHaveText(`published-${state.runId}`);
      await expect(heading).toHaveAttribute("data-route", route.path);
      await expect(heading).toHaveAttribute("data-hydrated", "true");
    } finally {
      await hydrated.close();
    }

    const de = await publicContext.request.get(`${publicURL}${route.path}`, {
      headers: { "Accept-Language": "de-DE" },
    });
    expect(de.status(), `public de-DE GET ${route.path}`).toBe(200);
    expect(await de.text(), `public de-DE locale ${route.path}`).toContain('lang="de-DE"');
  }

  const afterPublish = await getWorkspace(session, "en-US");
  const staleDraft = await adminWrite(
    session.context.request,
    session.headers,
    "PUT",
    "/api/admin/content/workspace?locale=en-US",
    {
      body: {
        expected_revision: afterPublish.revision,
        records: workspace.records.map(({ id, entity_id, sort_order, values }) => ({
          id,
          entity_id,
          sort_order,
          values: { ...values, title: `unpublished-${state.runId}` },
        })),
      },
      extraHeaders: { "Idempotency-Key": `e2e-${state.runId}-stale-draft` },
    },
  );
  expect(staleDraft.status, "unpublished draft save status").toBe(200);
  await sleep(3_000);
  for (const route of state.routes) {
    const view = await getRoute(session, route.id);
    expect(localeManifest(view.body, "en-US"), `stale output must stay inactive on ${route.path}`).toBe(
      activated.find((entry) => entry.path === route.path)!.manifest,
    );
  }

  const currentDraft = await getWorkspace(session, "en-US");
  const restoredDraft = await adminWrite(
    session.context.request,
    session.headers,
    "PUT",
    "/api/admin/content/workspace?locale=en-US",
    {
      body: {
        expected_revision: currentDraft.revision,
        records: workspace.records.map(({ id, entity_id, sort_order, values }) => ({ id, entity_id, sort_order, values })),
      },
      extraHeaders: { "Idempotency-Key": `e2e-${state.runId}-restore-draft` },
    },
  );
  expect(
    restoredDraft.status,
    `restore baseline locale records after the stale-draft assertion: ${JSON.stringify(restoredDraft.body)}`,
  ).toBe(200);

  function routePathInitial(path: string): string {
    return initial.find((entry) => entry.route.path === path)!.en;
  }
});
