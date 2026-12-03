import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { adminGet, adminWrite } from "../helpers/api";
import { pngFixtureBytes, uploadPNGFixture, woff2FixtureBytes } from "../helpers/files";
import { idempotencyKey, loadRunState, loginAdmin, publicURL } from "../helpers/target";

interface SnapshotDesign {
  designSystem: { baseTokens: Array<{ name: string }> };
}

test("E2E-DESIGN-001 edits a theme, protects drafts, and saves an immutable child", async ({ browser }) => {
  const { context, headers, page } = await loginAdmin(browser);
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  try {
    const unique = randomUUID();
    const creation = await adminWrite<{ id: string; latest_snapshot_id: string }>(
      context.request, headers, "POST", "/api/admin/pages", {
        body: { name: `QA Design ${unique}` },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`design-${unique}`) },
      },
    );
    expect(creation.status).toBe(201);
    const { id: pageID, latest_snapshot_id: parentID } = creation.body;
    const designPath = (snapshotID: string) =>
      `/admin/site/design-system?${new URLSearchParams({ snapshot: snapshotID, page_id: pageID })}`;
    const snapshotPath = (snapshotID: string) => `/api/admin/snapshots/${encodeURIComponent(snapshotID)}`;
    await page.goto(designPath(parentID));
    await expect(page.getByRole("heading", { name: "Дизайн-система" })).toBeVisible();
    await page.getByText("Добавить группу или токен", { exact: true }).click();

    const group = page.getByRole("textbox", { name: "Название группы" }).first();
    await group.fill("Typography");
    await group.press("Tab");
    await expect(page.getByRole("button", { name: "Группа", exact: true })).toBeFocused();
    await page.keyboard.press("Enter");
    await page.getByRole("textbox", { name: "Название токена", exact: true }).first().fill("Heading");
    await page.getByRole("button", { name: "Токен", exact: true }).click();

    const siteNav = page.getByRole("navigation", { name: "Режим редактора сайта" });
    await siteNav.getByRole("link", { name: "Настройки", exact: true }).click();
    await expect(page.getByRole("alertdialog", { name: "Есть несохранённые изменения" })).toBeVisible();
    await page.getByRole("button", { name: "Остаться" }).click();
    await expect(page.getByText("Heading", { exact: true })).toBeVisible();

    const saved = page.waitForResponse((response) =>
      response.request().method() === "POST" && response.url().endsWith(`${snapshotPath(parentID)}/design-system`));
    await page.getByRole("button", { name: "Сохранить дизайн" }).click();
    const accepted = await saved;
    expect(accepted.status()).toBe(202);
    const child = await accepted.json() as { id: string; parent_id: string; payload: SnapshotDesign };
    expect(child.parent_id).toBe(parentID);
    expect(child.payload.designSystem.baseTokens).toEqual([expect.objectContaining({ name: "Heading" })]);
    const parent = await adminGet<SnapshotDesign>(context.request, headers, `${snapshotPath(parentID)}/design-system`);
    expect(parent.status).toBe(200);
    expect(parent.body.designSystem.baseTokens).toEqual([]);

    await expect.poll(async () => {
      const result = await adminGet<{ state: string }>(context.request, headers, snapshotPath(child.id));
      return result.body.state;
    }).toBe("ready");
    await page.goto(designPath(child.id));
    await expect(page.getByText("Heading", { exact: true })).toBeVisible();
    await expect(page.getByText("Новый относительно родителя", { exact: true })).toBeVisible();
    for (const width of [360, 390, 768, 1024, 1280, 1440, 1920]) {
      await page.setViewportSize({ width, height: 900 });
      for (const colorScheme of ["light", "dark"] as const) {
        await page.emulateMedia({ colorScheme });
        const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
        expect(overflow, `${width}px / ${colorScheme}`).toBe(false);
      }
    }
    expect(errors).toEqual([]);
  } finally {
    await context.close();
  }
});

test("E2E-DESIGN-002 validates media by its intended use and retains the selected file", async ({ browser }) => {
  const session = await loginAdmin(browser);
  const { context, headers, page } = session;
  try {
    const unique = randomUUID();
    const { id: fileID } = await uploadPNGFixture(session);

    const creation = await adminWrite<{ id: string; latest_snapshot_id: string }>(
      context.request, headers, "POST", "/api/admin/pages", {
        body: { name: `QA Brand ${unique}` },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`design-brand-${unique}`) },
      },
    );
    expect(creation.status).toBe(201);
    const { id: pageID, latest_snapshot_id: parentID } = creation.body;
    const designPath = `/api/admin/snapshots/${encodeURIComponent(parentID)}/design-system`;
    const parent = await adminGet<SnapshotDesign>(context.request, headers, designPath);
    expect(parent.status).toBe(200);
    const body = { name: "Brand", designSystem: { ...parent.body.designSystem, brandLogoMediaId: fileID } };
    const extraHeaders = { "Idempotency-Key": idempotencyKey(`design-save-brand-${unique}`), "If-Match": parent.headers.etag! };
    const rejected = await adminWrite(context.request, headers, "POST", designPath, {
      body: {
        ...body,
        designSystem: {
          ...body.designSystem,
          fonts: [{ family: "Fixture", mediaId: fileID, weight: "400", style: "normal" }],
        },
      },
      extraHeaders,
    });
    expect(rejected.status).toBe(400);
    const accepted = await adminWrite<{ id: string; payload: { designSystem: { brandLogoMediaId: string } } }>(
      context.request, headers, "POST", designPath, { body, extraHeaders },
    );
    expect(accepted.status).toBe(202);
    expect(accepted.body.payload.designSystem.brandLogoMediaId).toBe(fileID);

    const childID = accepted.body.id;
    await expect.poll(async () => {
      const child = await adminGet<{ state: string }>(context.request, headers, `/api/admin/snapshots/${childID}`);
      return child.body.state;
    }).toBe("ready");
    const replay = await adminWrite<{ id: string }>(context.request, headers, "POST", designPath, { body, extraHeaders });
    expect(replay.status).toBe(201);
    expect(replay.body.id).toBe(childID);

    const query = new URLSearchParams({ snapshot: childID, page_id: pageID });
    await page.goto(`/admin/site/design-system?${query}`);
    await page.getByRole("button", { name: "Шрифты и бренд" }).click();
    const logo = page.getByRole("img", { name: "Логотип сайта" });
    await expect(logo).toBeVisible();
    await expect.poll(() => logo.evaluate((element) => (element as HTMLImageElement).naturalWidth)).toBe(1);
  } finally {
    await context.close();
  }
});

test("DESIGN-008 serves the published v2 theme, WOFF2 font, and logo through path-scoped artifacts", async ({ browser, request }) => {
  const state = await loadRunState();
  const session = await loginAdmin(browser);
  const { context, headers } = session;
  const route = state.routes[0]!;
  const siblingPath = `/qa-design-static-${state.runId}`;
  let publicContext: import("@playwright/test").BrowserContext | undefined;
  try {
    const childSnapshot = await adminGet<{
      id: string;
      parent_id: string;
      state: string;
    }>(context.request, headers, "/api/admin/snapshots/" + encodeURIComponent(state.themeSnapshotID));
    expect(childSnapshot.status).toBe(200);
    expect(childSnapshot.body.state).toBe("ready");
    expect(childSnapshot.body.parent_id).toBe(state.themeParentSnapshotID);

    const childDesign = await adminGet<{ designSystem: Record<string, unknown> }>(
      context.request,
      headers,
      "/api/admin/snapshots/" + encodeURIComponent(state.themeSnapshotID) + "/design-system",
    );
    expect(childDesign.body.designSystem).toEqual(state.themeSystem);
    const parentDesign = await adminGet<{ designSystem: Record<string, unknown> }>(
      context.request,
      headers,
      "/api/admin/snapshots/" + encodeURIComponent(state.themeParentSnapshotID) + "/design-system",
    );
    expect(parentDesign.body.designSystem).toEqual(state.themeParentDesignSystem);

    const publishedRoutes = await Promise.all(state.routes.map(async (publishedRoute) => {
      const current = await adminGet<{
        target: {
          kind: string;
          locale_targets: Array<{ locale: string; artifact_manifest_file_id: string }>;
        };
      }>(context.request, headers, "/api/admin/router/routes/" + encodeURIComponent(publishedRoute.id));
      expect(current.status).toBe(200);
      expect(current.body.target.kind).toBe("static-site-artifact");
      return current.body.target.locale_targets;
    }));
    const manifestFor = (routeIndex: number, locale: string) =>
      publishedRoutes[routeIndex]?.find((target) => target.locale === locale)?.artifact_manifest_file_id;
    for (const locale of state.locales) {
      expect(manifestFor(0, locale), `${locale} route artifact`).toBeTruthy();
      expect(manifestFor(1, locale), `${locale} second-route artifact`).toBeTruthy();
      expect(manifestFor(0, locale), `${locale} has a route-specific artifact`).not.toBe(manifestFor(1, locale));
    }

    const unthemedTarget = {
      kind: "static-site-artifact",
      default_locale: "en-US",
      locale_targets: ["en-US", "de-DE"].map((locale) => ({
        locale,
        artifact_manifest_file_id: route.bootstrap[locale]!,
      })),
    };
    const siblingRoute = await adminWrite<{ id: string }>(context.request, headers, "POST", "/api/admin/router/routes", {
      body: { path: siblingPath, match: "prefix", target: unthemedTarget },
      extraHeaders: { "Idempotency-Key": idempotencyKey("design-runtime-static-sibling") },
    });
    expect(siblingRoute.status, JSON.stringify(siblingRoute.body)).toBe(201);

    publicContext = await browser.newContext();
    const publicPage = await publicContext.newPage();
    await publicPage.setViewportSize({ width: 390, height: 844 });
    const response = await publicPage.goto(publicURL + route.path);
    expect(response?.status()).toBe(200);
    const heading = publicPage.getByRole("heading", { level: 1 });
    await expect(heading).toBeVisible();
    await expect.poll(() => heading.evaluate((element) => getComputedStyle(element).fontSize)).toBe("20px");
    await expect(heading).toHaveCSS("color", "rgb(18, 83, 164)");
    await publicPage.setViewportSize({ width: 800, height: 900 });
    await expect.poll(() => heading.evaluate((element) => getComputedStyle(element).fontSize)).toBe("32px");
    await expect(heading).toHaveCSS("font-family", "\"Zubrium QA Display\"");

    const loadedFace = await publicPage.evaluate(async (fontFamily) => {
      await document.fonts.load("32px \"" + fontFamily + "\"");
      await document.fonts.ready;
      return Array.from(document.fonts).find((face) => face.family.includes(fontFamily))?.status;
    }, "Zubrium QA Display");
    expect(loadedFace).toBe("loaded");

    const themePath = await publicPage.locator('link[rel="stylesheet"]').evaluateAll(
      (links, expectedPath) =>
        (links as HTMLLinkElement[]).map((link) => new URL(link.href).pathname)
          .find((path) => path.startsWith(expectedPath + "/theme.") && path.endsWith(".css")) ?? "",
      route.path,
    );
    expect(themePath.startsWith(route.path + "/theme.")).toBe(true);
    expect(themePath.endsWith(".css")).toBe(true);
    const themeURL = publicURL + themePath;
    const themeResponse = await request.get(themeURL);
    expect(themeResponse.status()).toBe(200);
    expect(themeResponse.headers()["content-type"]).toContain("text/css");
    const themeCSS = await themeResponse.text();
    expect(themeCSS).not.toContain(state.themeFontID);
    const fontAsset = themeCSS.match(/url\(["']?([^"')]+\.woff2)["']?\)/)?.[1];
    expect(fontAsset).toBeTruthy();
    const fontURL = new URL(fontAsset!, themeURL);
    expect(fontURL.pathname.startsWith(route.path + "/design/")).toBe(true);
    const fontResponse = await request.get(fontURL.href);
    expect(fontResponse.status()).toBe(200);
    expect(fontResponse.headers()["content-type"]).toContain("font/woff2");
    expect(await fontResponse.body()).toEqual(woff2FixtureBytes());

    const logoImage = publicPage.getByRole("img", { name: "E2E theme logo" });
    await expect(logoImage).toBeVisible();
    await expect.poll(() => logoImage.evaluate((image) => (image as HTMLImageElement).naturalWidth)).toBe(1);
    const logoSource = await logoImage.getAttribute("src");
    expect(logoSource).toBeTruthy();
    const logoURL = new URL(logoSource!, publicURL);
    expect(logoURL.pathname.startsWith(route.path + "/assets/")).toBe(true);
    expect(logoURL.pathname).not.toContain(state.themeLogoID);
    const logoResponse = await request.get(logoURL.href);
    expect(logoResponse.status()).toBe(200);
    expect(logoResponse.headers()["content-type"]).toContain("image/png");
    expect(await logoResponse.body()).toEqual(pngFixtureBytes());

    const themeSuffix = themePath.slice(route.path.length);
    const fontSuffix = fontURL.pathname.slice(route.path.length);
    const logoSuffix = logoURL.pathname.slice(route.path.length);
    expect((await request.get(publicURL + siblingPath + themeSuffix)).status()).toBe(404);
    expect((await request.get(publicURL + siblingPath + fontSuffix)).status()).toBe(404);
    expect((await request.get(publicURL + siblingPath + logoSuffix)).status()).toBe(404);
    expect((await request.get(publicURL + "/api/files/objects/" + encodeURIComponent(state.themeFontID) + "/content")).status()).toBe(404);
    expect((await request.get(publicURL + "/api/files/objects/" + encodeURIComponent(state.themeLogoID) + "/content")).status()).toBe(404);
    const markup = await publicPage.locator("main").innerHTML();
    expect(markup).not.toContain(state.themeFontID);
    expect(markup).not.toContain(state.themeLogoID);
  } finally {
    await publicContext?.close();
    await context.close();
  }
});
