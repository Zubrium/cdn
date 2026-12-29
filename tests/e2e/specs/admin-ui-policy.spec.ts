import { randomUUID } from "node:crypto";
import { mkdir, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { expect, request, test } from "@playwright/test";
import * as chromeLauncher from "chrome-launcher";
import lighthouse from "lighthouse";
import { adminGet, adminWrite } from "../helpers/api";
import { uploadPNGFixture } from "../helpers/files";
import { adminURL, credential, expectedBuildIdentity, idempotencyKey, loadRunState, loginAdmin, runId } from "../helpers/target";

interface ContentWorkspaceView {
  revision: number;
  records: Array<{
    id: string;
    translation_id: string;
    entity_id: string;
    sort_order: number;
    values: Record<string, unknown>;
  }>;
}

test("UI-POL-004 keeps the authenticated Forms page at perfect Lighthouse scores", async ({ browser }) => {
  const { context, headers } = await loginAdmin(browser);
  let chrome: Awaited<ReturnType<typeof chromeLauncher.launch>> | undefined;
  let auditBrowser: import("@playwright/test").Browser | undefined;
  try {
    const cookies = await context.cookies();
    expect(cookies.some(({ name }) => name === "zubrium_admin_session")).toBe(true);

    chrome = await chromeLauncher.launch({
      chromePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH || browser.browserType().executablePath(),
      chromeFlags: ["--headless"],
    });
    auditBrowser = await browser.browserType().connectOverCDP(`http://127.0.0.1:${chrome.port}`);
    const auditContext = auditBrowser.contexts()[0];
    if (!auditContext) throw new Error("Lighthouse Chrome did not expose its default browser context");
    await auditContext.addCookies(cookies.map(({ name, value, domain, path, expires, httpOnly, secure, sameSite }) => ({
      name,
      value,
      domain,
      path,
      ...(expires > 0 ? { expires } : {}),
      httpOnly,
      secure,
      sameSite,
    })));
    await auditContext.setExtraHTTPHeaders(headers);
    const auditPage = await auditContext.newPage();
    await auditPage.goto(`${adminURL}/admin/forms`);
    await expect(auditPage.getByRole("heading", { name: "Формы", exact: true })).toBeVisible();
    await auditPage.close();

    const result = await lighthouse(adminURL + "/admin/forms", {
      logLevel: "error",
      output: "json",
      onlyCategories: ["accessibility", "best-practices", "seo"],
      port: chrome.port,
      extraHeaders: headers,
      throttlingMethod: "provided",
    });
    if (!result) throw new Error("Lighthouse did not return a report");

    const categories = result.lhr.categories;
    const scores = {
      accessibility: categories.accessibility?.score ?? null,
      bestPractices: categories["best-practices"]?.score ?? null,
      seo: categories.seo?.score ?? null,
    };
    const failedAudits = Object.fromEntries(
      ["accessibility", "best-practices", "seo"].map((categoryId) => {
        const category = categories[categoryId];
        const failures = (category?.auditRefs ?? [])
          .map(({ id, weight }) => ({ audit: result.lhr.audits[id], weight }))
          .filter(({ audit }) => audit && audit.score !== null && audit.score !== 1)
          .map(({ audit, weight }) => {
            if (!audit) return null;
            const details = (audit.details as unknown as { items?: Array<Record<string, unknown>> } | undefined)?.items ?? [];
            const detailItems = details.slice(0, 20).map((item) => Object.fromEntries(
              ["source", "description", "coverage", "fontSize", "selector", "sourceLocation", "scriptUrl", "sourceMapUrl"]
                .filter((key) => key in item)
                .map((key) => {
                  const value = item[key];
                  if (key === "sourceLocation" && value && typeof value === "object") {
                    const location = value as { type?: unknown; url?: unknown; lineNumber?: unknown; columnNumber?: unknown };
                    const safeLocation: Record<string, unknown> = {};
                    if (typeof location.type === "string") safeLocation.type = location.type;
                    if (typeof location.url === "string") {
                      try { safeLocation.url = new URL(location.url).pathname; } catch { safeLocation.url = location.url.slice(0, 300); }
                    }
                    if (typeof location.lineNumber === "number") safeLocation.lineNumber = location.lineNumber;
                    if (typeof location.columnNumber === "number") safeLocation.columnNumber = location.columnNumber;
                    return [key, safeLocation];
                  }
                  if (typeof value === "string") {
                    const safeValue = key === "scriptUrl" || key === "sourceMapUrl"
                      ? (() => { try { return new URL(value).pathname; } catch { return value; } })()
                      : value.replace(/\b(Bearer|Basic)\s+\S+/gi, "$1 [redacted]").slice(0, 400);
                    return [key, safeValue];
                  }
                  if (value && typeof value === "object" && "value" in value) {
                    const cell = value as { type?: unknown; value?: unknown; selector?: unknown; snippet?: unknown };
                    const safeCell: Record<string, unknown> = {};
                    if (typeof cell.type === "string") safeCell.type = cell.type;
                    if (typeof cell.value === "string") safeCell.value = cell.value.slice(0, 400);
                    if (typeof cell.selector === "string") safeCell.selector = cell.selector.slice(0, 300);
                    if (typeof cell.snippet === "string") safeCell.snippet = cell.snippet.slice(0, 300);
                    return [key, safeCell];
                  }
                  return [key, value];
                }),
            ));
            return { id: audit.id, title: audit.title, score: audit.score, weight, displayValue: audit.displayValue, detailItems };
          })
          .filter((audit): audit is NonNullable<typeof audit> => audit !== null);
        return [categoryId, failures];
      }),
    );
    const finalDisplayedPath = new URL(result.lhr.finalDisplayedUrl).pathname;
    const reportPath = process.env.E2E_LIGHTHOUSE_OUTPUT_FILE;
    if (!reportPath) throw new Error("E2E_LIGHTHOUSE_OUTPUT_FILE is required for sanitized evidence");
    const output = resolve(reportPath);
    await mkdir(dirname(output), { recursive: true });
    await writeFile(output, JSON.stringify({
      url: new URL(adminURL + "/admin/forms").origin + "/admin/forms",
      finalDisplayedPath,
      lighthouseVersion: result.lhr.lighthouseVersion,
      networkUserAgent: result.lhr.environment.networkUserAgent,
      scores,
      failedAudits,
    }, null, 2) + "\n", { mode: 0o600 });

    expect(scores.accessibility, JSON.stringify(failedAudits.accessibility)).toBe(1);
    expect(scores.bestPractices, JSON.stringify(failedAudits["best-practices"])).toBe(1);
    expect(scores.seo, JSON.stringify(failedAudits.seo)).toBe(1);
    expect(finalDisplayedPath).toBe("/admin/forms");
  } finally {
    await auditBrowser?.close();
    chrome?.kill();
    await context.close();
  }
});

test("UI-POL-001 targets the current disposable build and readiness endpoint", async ({ browser }) => {
  const { context } = await loginAdmin(browser);
  try {
    const health = await context.request.get(`${adminURL}/healthz`);
    expect(health.status()).toBe(204);
    expect(health.headers()["x-zubrium-build-identity"]).toBe(expectedBuildIdentity);
    const ready = await context.request.get(`${adminURL}/readyz`);
    expect(ready.status()).toBe(204);
    expect(ready.headers()["cache-control"]).toBe("no-store");
  } finally {
    await context.close();
  }
});

test("UI-POL-002 keeps key Admin screens usable across viewport widths and themes", async ({ browser }) => {
  const { context, page } = await loginAdmin(browser);
  const routes = [
    "/admin",
    "/admin/content",
    "/admin/forms",
    "/admin/submissions",
    "/admin/media",
    "/admin/site/pages",
    "/admin/router/routes",
    "/admin/access/users",
  ];
  const issues: string[] = [];
  try {
    for (const route of routes) {
      await page.goto(route);
      await expect(page.locator("main")).toBeVisible();
      for (const width of [360, 390, 768, 1024, 1280, 1440, 1920]) {
        await page.setViewportSize({ width, height: 900 });
        for (const colorScheme of ["light", "dark"] as const) {
          await page.emulateMedia({ colorScheme });
          const result = await page.evaluate(() => {
            const overflow = document.documentElement.scrollWidth > window.innerWidth;
            const controls = [...document.querySelectorAll<HTMLElement>(
              "main button, main input:not([type=checkbox]):not([type=radio]), main select, main textarea, nav a.sidebar-link",
            )].filter((element) => element.getClientRects().length > 0);
            const undersized = controls.flatMap((element) => {
              const rect = element.getBoundingClientRect();
              return rect.height < 44 || rect.width < 44
                ? [`${element.tagName.toLowerCase()} ${element.getAttribute("aria-label") ?? element.textContent?.trim().slice(0, 32) ?? ""} ${Math.round(rect.width)}x${Math.round(rect.height)}`]
                : [];
            });
            return { overflow, undersized };
          });
          if (result.overflow) issues.push(`${route} ${width}px ${colorScheme}: horizontal overflow`);
          if (width <= 390 && result.undersized.length > 0) {
            issues.push(`${route} ${width}px ${colorScheme}: targets <44px: ${result.undersized.slice(0, 8).join("; ")}`);
          }
        }
      }
    }
    expect(issues, issues.join("\n")).toEqual([]);
  } finally {
    await context.close();
  }
});

test("UI-POL-003 cycles and persists the theme across Admin routes", async ({ browser }) => {
  const { context, page } = await loginAdmin(browser);
  const toggle = page.locator('button[aria-label^="Переключить тему"]');
  try {
    const next = async (mode: string, resolved: string) => {
      await toggle.click();
      await expect.poll(() => page.evaluate(() => localStorage.getItem("we_admin_theme"))).toBe(mode);
      await expect.poll(() => page.evaluate(() => document.documentElement.classList.contains("dark"))).toBe(resolved === "dark");
      const color = await page.locator('meta[name="theme-color"]').getAttribute("content");
      expect(color).toMatch(/^#[0-9a-f]{6}$/i);
    };
    await next("light", "light");
    await page.goto("/admin/content");
    await next("dark", "dark");
    await page.goto("/admin/forms");
    const systemTheme = await page.evaluate(() => window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light");
    await next("system", systemTheme);
    await page.goto("/admin/site/pages");
    await expect.poll(() => page.evaluate(() => localStorage.getItem("we_admin_theme"))).toBe("system");
  } finally {
    await context.close();
  }
});

test("UI-POL-005 reports an invalid Go RE2 pattern without creating a form", async ({ browser }) => {
  const { context, page } = await loginAdmin(browser);
  try {
    await page.goto("/admin/forms/new");
    const key = `qa_invalid_${randomUUID().replaceAll("-", "")}`;
    await page.locator("#form-schema-key").fill(key);
    await page.locator("#form-field-pattern-0").fill("[");
    await page.getByRole("button", { name: "Сохранить", exact: true }).click();
    const alert = page.getByRole("alert").last();
    await expect(alert).toBeVisible();
    await expect(alert).toContainText(/шаблон|RE2|регулярн/i);
    await expect(page).toHaveURL(/\/admin\/forms\/new$/);
    expect(await page.locator("#form-schema-key").inputValue()).toBe(key);
  } finally {
    await context.close();
  }
});

test("UI-POL-006 confirms dirty Form, Content and Site navigation and preserves local drafts", async ({ browser }) => {
  const { context, headers, page } = await loginAdmin(browser);
  try {
    await page.goto("/admin/forms/new");
    const formKey = `qa_dirty_${randomUUID().replaceAll("-", "")}`;
    await page.locator("#form-schema-key").fill(formKey);
    await page.getByRole("link", { name: "Заявки", exact: true }).click();
    const formGuard = page.getByRole("alertdialog", { name: "Есть несохранённые изменения" });
    await expect(formGuard).toBeVisible();
    await formGuard.getByRole("button", { name: "Остаться" }).click();
    expect(await page.locator("#form-schema-key").inputValue()).toBe(formKey);
    await page.getByRole("link", { name: "Заявки", exact: true }).click();
    await page.getByRole("alertdialog", { name: "Есть несохранённые изменения" }).getByRole("button", { name: "Покинуть страницу" }).click();
    await expect(page).toHaveURL(/\/admin\/submissions/);

    const state = await loadRunState();
    const workspace = await adminGet<ContentWorkspaceView>(
      context.request,
      headers,
      "/api/admin/content/workspace?locale=en-US",
    );
    expect(workspace.status).toBe(200);
    const unique = randomUUID();
    const originalContentTitle = `content-dirty-${runId}-${unique}`;
    const createdWorkspace = await adminWrite<ContentWorkspaceView>(
      context.request,
      headers,
      "PUT",
      "/api/admin/content/workspace?locale=en-US",
      {
        body: {
          expected_revision: workspace.body.revision,
          records: [
            ...workspace.body.records.map((record) => ({
              id: record.id,
              translation_id: record.translation_id,
              entity_id: record.entity_id,
              sort_order: record.sort_order,
              values: record.values,
            })),
            {
              client_key: `ui-pol-006-${unique}`,
              entity_id: state.contentEntityID,
              sort_order: Math.max(-1, ...workspace.body.records.map((record) => record.sort_order)) + 1,
              values: { title: originalContentTitle, cover: state.privateMediaID },
            },
          ],
        },
        extraHeaders: { "Idempotency-Key": idempotencyKey(`ui-pol-006-content-${unique}`) },
      },
    );
    expect(createdWorkspace.status, "create isolated Content draft fixture").toBe(200);
    const contentRecord = createdWorkspace.body.records.find((record) => record.values.title === originalContentTitle);
    expect(contentRecord, "isolated Content draft fixture").toBeTruthy();
    const contentPath = `/admin/content/entities/e2e_article/records/${encodeURIComponent(contentRecord!.id)}?locale=en-US`;
    await page.goto(contentPath);
    const contentTitle = page.getByRole("textbox", { name: "Title" });
    const editedContentTitle = `unsaved-${randomUUID()}`;
    await expect(contentTitle).toHaveValue(originalContentTitle);
    // Keep autosave from racing the navigation guard. A failed save must retain
    // the local draft while the server keeps its original value.
    await page.route(/\/api\/admin\/content\/workspace(?:\?|$)/, async (route) => {
      if (route.request().method() === "PUT") {
        await route.fulfill({ status: 503, contentType: "application/json", body: '{"error":"temporarily unavailable"}' });
      } else {
        await route.continue();
      }
    });
    await contentTitle.fill(editedContentTitle);
    await page.getByRole("link", { name: "Заявки", exact: true }).click();
    const contentGuard = page.getByRole("alertdialog", { name: "Есть несохранённые изменения" });
    await expect(contentGuard).toBeVisible();
    await contentGuard.getByRole("button", { name: "Остаться" }).click();
    await expect(contentTitle).toHaveValue(editedContentTitle);
    await page.getByRole("link", { name: "Заявки", exact: true }).click();
    await page.getByRole("alertdialog", { name: "Есть несохранённые изменения" }).getByRole("button", { name: "Покинуть страницу" }).click();
    await expect(page).toHaveURL(/\/admin\/submissions/);
    await page.goto(contentPath);
    await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(editedContentTitle);
    const savedWorkspace = await adminGet<ContentWorkspaceView>(
      context.request,
      headers,
      "/api/admin/content/workspace?locale=en-US",
    );
    expect(savedWorkspace.body.records.find((record) => record.id === contentRecord!.id)?.values.title)
      .toBe(originalContentTitle);

    const siteUnique = randomUUID();
    const created = await adminWrite<{ id: string; latest_snapshot_id: string }>(context.request, headers, "POST", "/api/admin/pages", {
      body: { name: `QA Dirty ${siteUnique}` },
      extraHeaders: { "Idempotency-Key": idempotencyKey(`ui-pol-dirty-${siteUnique}`) },
    });
    expect(created.status).toBe(201);
    const pagePath = `/admin/site/pages/${created.body.id}?${new URLSearchParams({ snapshot: created.body.latest_snapshot_id, page_id: created.body.id })}`;
    await page.goto(pagePath);
    const editedName = `Unsaved ${siteUnique}`;
    await page.getByRole("textbox", { name: "Название страницы" }).fill(editedName);
    await page.getByRole("link", { name: "Заявки", exact: true }).click();
    const siteGuard = page.getByRole("alertdialog", { name: "Есть несохранённые изменения" });
    await expect(siteGuard).toBeVisible();
    await siteGuard.getByRole("button", { name: "Остаться" }).click();
    expect(await page.getByRole("textbox", { name: "Название страницы" }).inputValue()).toBe(editedName);
    await page.getByRole("link", { name: "Заявки", exact: true }).click();
    await page.getByRole("alertdialog", { name: "Есть несохранённые изменения" }).getByRole("button", { name: "Покинуть страницу" }).click();
    await expect(page).toHaveURL(/\/admin\/submissions/);
    await page.goto(pagePath);
    await expect(page.getByRole("textbox", { name: "Название страницы" })).toHaveValue(editedName);
  } finally {
    await context.close();
  }
});

test("UI-POL-007 supports Media grid/list, search, details, upload dialog and Escape", async ({ browser }) => {
  const session = await loginAdmin(browser);
  const { context, page } = session;
  try {
    const media = await uploadPNGFixture(session);
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/admin/media");
    await expect(page.getByRole("button", { name: "Сетка" })).toHaveAttribute("aria-pressed", "true");
    await page.getByRole("button", { name: "Список" }).click();
    await expect(page.getByRole("button", { name: "Список" })).toHaveAttribute("aria-pressed", "true");
    await expect(page).toHaveURL(/view=list/);
    await page.getByRole("button", { name: "Сетка" }).click();
    await expect(page.getByRole("button", { name: "Сетка" })).toHaveAttribute("aria-pressed", "true");
    const search = page.getByRole("searchbox", { name: "Поиск медиа" });
    await search.fill(`missing-${randomUUID()}`);
    await expect(page.getByText("Файлы не найдены")).toBeVisible();
    await page.getByRole("button", { name: "Очистить поиск" }).click();
    await expect(search).toHaveValue("");
    await expect.poll(() => page.evaluate(() => new URL(location.href).searchParams.has("q"))).toBe(false);
    await search.fill(media.name);
    await expect(page.getByRole("button", { name: `Открыть ${media.name}` })).toBeVisible();
    await page.getByRole("button", { name: `Открыть ${media.name}` }).click();
    const detail = page.getByRole("dialog", { name: media.name });
    await expect(detail).toBeVisible();
    await expect(detail.getByRole("textbox", { name: "Имя файла" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(detail).toBeHidden();
    await page.getByRole("button", { name: "Загрузить" }).click();
    const upload = page.getByRole("dialog", { name: "Загрузка медиа" });
    await expect(upload).toBeVisible();
    await upload.getByRole("button", { name: "Закрыть", exact: true }).first().click();
    await expect(upload).toBeHidden();
  } finally {
    await context.close();
  }
});

test("UI-POL-008 opens Site tabs and restores the local draft after reload", async ({ browser }) => {
  const { context, headers, page } = await loginAdmin(browser);
  try {
    const unique = randomUUID();
    const created = await adminWrite<{ id: string; latest_snapshot_id: string }>(context.request, headers, "POST", "/api/admin/pages", {
      body: { name: `QA Draft ${unique}` },
      extraHeaders: { "Idempotency-Key": idempotencyKey(`ui-pol-draft-${unique}`) },
    });
    expect(created.status).toBe(201);
    const pagePath = `/admin/site/pages/${created.body.id}?${new URLSearchParams({ snapshot: created.body.latest_snapshot_id, page_id: created.body.id })}`;
    await page.goto(pagePath);
    const name = `Restored ${unique}`;
    await page.getByRole("textbox", { name: "Название страницы" }).fill(name);
    await page.getByRole("button", { name: "SEO", exact: true }).click();
    const description = `Draft metadata ${unique}`;
    await page.locator("#page-seo-description").fill(description);
    await page.reload();
    await expect(page.getByRole("button", { name: "SEO", exact: true })).toHaveAttribute("aria-current", "page");
    await expect(page.locator("#page-seo-description")).toHaveValue(description);
    await page.getByRole("button", { name: "Фичи", exact: true }).click();
    await expect(page.getByRole("textbox", { name: "Название страницы" })).toHaveValue(name);
  } finally {
    await context.close();
  }
});

test("UI-POL-010 updates Form and key filters in place", async ({ browser }) => {
  const { context, headers, page } = await loginAdmin(browser);
  try {
    const key = `qa_filter_${randomUUID().replaceAll("-", "")}`;
    const created = await adminWrite<{ id: string }>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: { key, expected_revision: 0, fields: { message: { type: "text", required: false, min_length: 0, max_length: 128 } } },
    });
    expect(created.status).toBe(200);
    await page.goto(`/admin/submissions?form=${created.body.id}`);
    const historyLength = await page.evaluate(() => history.length);
    const formFilter = page.getByRole("combobox", { name: "Форма" });
    await expect(formFilter).toHaveValue(created.body.id);
    await formFilter.selectOption({ label: key });
    await page.getByRole("textbox", { name: "Ключ формы" }).fill(key);
    await page.getByRole("combobox", { name: "Статус" }).selectOption("new");
    await expect(page).toHaveURL(new RegExp(`form=${created.body.id}.*key=${key}.*state=new`));
    expect(await page.evaluate(() => history.length)).toBe(historyLength);
    await expect(page.getByText("Заявок пока нет")).toBeVisible();
  } finally {
    await context.close();
  }
});

test("UI-POL-011 localizes Content projection failure and retries without writes", async ({ browser }) => {
  const { context, page } = await loginAdmin(browser);
  let attempts = 0;
  let manualRetry = false;
  const mutations: string[] = [];
  try {
    page.on("request", (request) => {
      if (!["GET", "HEAD", "OPTIONS"].includes(request.method())) mutations.push(`${request.method()} ${request.url()}`);
    });
    await page.route("**/api/admin/content/workspace?**", async (route) => {
      attempts += 1;
      if (!manualRetry) {
        await route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: "temporary_unavailable" }) });
      } else {
        await route.continue();
      }
    });
    await page.goto("/admin/content");
    await expect(page.getByText("Не удалось загрузить контент")).toBeVisible();
    manualRetry = true;
    await page.getByRole("button", { name: "Повторить" }).click();
    await expect(page.getByRole("heading", { name: "Контент", exact: true })).toBeVisible();
    expect(attempts).toBeGreaterThanOrEqual(2);
    expect(mutations).toEqual([]);
  } finally {
    await context.close();
  }
});

test("UI-POL-012 manages direct group levels, separate admin rights, and credential revocation", async ({ browser }) => {
  const { context, headers, page } = await loginAdmin(browser);
  const api = await request.newContext({ baseURL: adminURL, extraHTTPHeaders: { Origin: adminURL } });
  try {
    const groups = await adminGet<Array<{ key: string; active: boolean; level: number }>>(context.request, headers, "/api/admin/access-groups");
    expect(groups.status).toBe(200);
    const writable = groups.body.find((group) => group.key === "content" && group.active && group.level === 2);
    expect(writable, "content must be a writable static group for the Admin operator").toBeTruthy();
    const name = `QA access ${randomUUID()}`;

    await page.goto("/admin/access/users");
    await page.getByRole("button", { name: "Создать", exact: true }).first().click();
    const createDialog = page.getByRole("dialog", { name: "Новая учётная запись" });
    await createDialog.getByPlaceholder("Имя человека или интеграции").fill(name);
    await createDialog.getByLabel("Может управлять учётными записями и ключами").check();
    await createDialog.getByLabel(`Доступ к группе ${writable!.key}`).selectOption("1");
    await createDialog.getByRole("button", { name: "Создать", exact: true }).click();
    const credentialDialog = page.getByRole("dialog", { name: "Ключ доступа создан" });
    await expect(credentialDialog).toBeVisible();
    const issued = (await credentialDialog.locator("code").innerText()).trim();
    expect(issued.length).toBeGreaterThan(32);
    await credentialDialog.getByRole("button", { name: "Готово" }).click();

    const principal = await adminGet<Array<{ id: string; name: string; can_manage_administrators: boolean }>>(context.request, headers, "/api/admin/principals");
    const created = principal.body.find((item) => item.name === name);
    expect(created?.can_manage_administrators).toBe(true);
    const row = page.getByRole("row", { name: new RegExp(name) });
    await row.getByRole("button", { name: "Группы" }).click();
    const groupsDialog = page.getByRole("dialog", { name: "Права по группам" });
    const access = groupsDialog.getByLabel(`Доступ ${name} к группе ${writable!.key}`);
    const groupRow = groupsDialog.getByText(writable!.key, { exact: true }).locator("xpath=..");
    const saveGroupAccess = groupRow.getByRole("button", { name: "Сохранить", exact: true });
    await expect(saveGroupAccess).toHaveCount(1);
    await expect(access).toHaveValue("1");

    const login = await api.post("/api/admin/session", { data: { credential: issued } });
    expect(login.status()).toBe(201);
    const locales = await api.get("/api/admin/content/locales");
    expect(locales.status()).toBe(200);

    await access.selectOption("2");
    await saveGroupAccess.click();
    await expect.poll(async () => {
      const response = await adminGet<{ level: number }>(context.request, headers, `/api/admin/principals/${created!.id}/groups/content`);
      return response.body.level;
    }).toBe(2);
    await access.selectOption("0");
    await saveGroupAccess.click();
    await expect.poll(async () => (await api.get("/api/admin/content/locales")).status()).toBe(403);
    expect((await api.get("/api/admin/principals")).status()).toBe(200);
    await page.keyboard.press("Escape");
    await expect(groupsDialog).toBeHidden();

    await row.getByRole("button", { name: "Ключи", exact: true }).click();
    const keysDialog = page.getByRole("dialog", { name: "Ключи доступа" });
    await keysDialog.getByRole("button", { name: "Отозвать" }).click();
    const confirmDialog = page.getByRole("alertdialog", { name: "Отозвать ключ?" });
    await confirmDialog.getByRole("button", { name: "Отозвать", exact: true }).click();
    await expect(keysDialog.getByText("Отозван", { exact: true })).toBeVisible();
    const revokedLogin = await request.newContext({ baseURL: adminURL, extraHTTPHeaders: { Origin: adminURL } });
    try {
      expect((await revokedLogin.post("/api/admin/session", { data: { credential: issued } })).status()).toBe(401);
    } finally {
      await revokedLogin.dispose();
    }
  } finally {
    await api.dispose();
    await context.close();
  }
});

test("UI-POL-013 opens the authorized notification stream and reconnects after a network cut", async ({ browser }) => {
  const context = await browser.newContext({ baseURL: adminURL, extraHTTPHeaders: { Origin: adminURL } });
  const page = await context.newPage();
  let getCount = 0;
  let headStatus = 0;
  await context.route("**/api/admin/notifications", async (route) => {
    const method = route.request().method();
    if (method === "HEAD") {
      await route.continue();
      return;
    }
    getCount += 1;
    if (getCount === 1) {
      await route.abort("connectionreset");
      return;
    }
    await route.continue();
  });
  try {
    await page.goto("/admin/login");
    await page.locator("#credential").fill(credential);
    const head = page.waitForResponse((response) => response.request().method() === "HEAD" && response.url().endsWith("/api/admin/notifications"));
    const streamResponse = page.waitForResponse((response) => response.request().method() === "GET" && response.url().endsWith("/api/admin/notifications"), { timeout: 20_000 });
    await page.getByRole("button", { name: "Войти" }).click();
    headStatus = (await head).status();
    await expect.poll(() => getCount, { timeout: 15_000 }).toBeGreaterThanOrEqual(2);
    const stream = await streamResponse;
    expect(headStatus).toBe(204);
    expect(stream.status()).toBe(200);
    expect(stream.headers()["content-type"]).toContain("text/event-stream");
    expect(stream.headers()["cache-control"]).toContain("no-store");
    await page.goto("/admin/forms");
    await expect(page.locator("main")).toBeVisible();
    expect(getCount).toBeLessThanOrEqual(3);
  } finally {
    await context.close();
  }
});

test("UI-POL-013 does not poll a provisioning snapshot when notifications are disabled", async ({ browser }) => {
  const context = await browser.newContext({ baseURL: adminURL, extraHTTPHeaders: { Origin: adminURL } });
  const page = await context.newPage();
  const pageID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
  let snapshotReads = 0;
  let notificationStreams = 0;

  await context.route("**/api/admin/notifications", async (route) => {
    if (route.request().method() === "HEAD") {
      await route.fulfill({ status: 404 });
      return;
    }
    notificationStreams += 1;
    await route.fulfill({ status: 404 });
  });
  await context.route("**/api/admin/snapshots**", async (route) => {
    if (route.request().method() !== "GET") {
      await route.continue();
      return;
    }
    snapshotReads += 1;
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        items: [{
          id: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
          page_id: pageID,
          name: "Pending snapshot",
          sequence: 2,
          revision: 1,
          feature_pins: {},
          dependency_lock: [],
          state: "provisioning",
        }],
      }),
    });
  });

  try {
    await page.goto("/admin/login");
    await page.locator("#credential").fill(credential);
    await page.getByRole("button", { name: "Войти" }).click();
    await page.waitForURL((url) => !url.pathname.endsWith("/login"), { timeout: 30_000 });
    await page.goto("/admin/snapshots");
    await expect(page.getByText("Pending snapshot")).toBeVisible();
    await expect.poll(() => snapshotReads).toBe(1);
    await page.waitForTimeout(11_000);

    expect(snapshotReads).toBe(1);
    expect(notificationStreams).toBe(0);
    await expect(page.getByRole("button", { name: "Обновить состояние" })).toBeVisible();
  } finally {
    await context.close();
  }
});

test("UI-POL-013 keeps the empty snapshot state until a delivered notification refreshes it", async ({ browser }) => {
  const context = await browser.newContext({ baseURL: adminURL, extraHTTPHeaders: { Origin: adminURL } });
  const page = await context.newPage();
  let delivered = false;
  let snapshotReads = 0;
  const deliveredSnapshot = {
    id: "dddddddd-dddd-4ddd-8ddd-dddddddddddd",
    page_id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    name: "Delivered event snapshot",
    sequence: 2,
    revision: 1,
    feature_pins: {},
    dependency_lock: [],
    state: "provisioning",
    created_at: "2026-12-04T00:00:00Z",
  };

  await page.addInitScript(() => {
    type TestWindow = Window & {
      __qaNotificationSource?: EventTarget & { readyState: number };
    };
    class ControlledEventSource extends EventTarget {
      readonly url: string;
      readonly withCredentials: boolean;
      readyState = 0;
      onopen: ((this: EventSource, event: Event) => unknown) | null = null;

      constructor(url: string | URL, init?: EventSourceInit) {
        super();
        this.url = String(url);
        this.withCredentials = Boolean(init?.withCredentials);
        (window as TestWindow).__qaNotificationSource = this;
        queueMicrotask(() => {
          if (this.readyState !== 0) return;
          this.readyState = 1;
          const event = new Event("open");
          this.dispatchEvent(event);
          this.onopen?.call(this as unknown as EventSource, event);
        });
      }

      close() {
        this.readyState = 2;
      }
    }

    Object.defineProperty(window, "EventSource", { configurable: true, value: ControlledEventSource });
  });
  await context.route("**/api/admin/snapshots**", async (route) => {
    const url = new URL(route.request().url());
    if (route.request().method() !== "GET" || url.pathname !== "/api/admin/snapshots") {
      await route.continue();
      return;
    }
    snapshotReads += 1;
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ items: delivered ? [deliveredSnapshot] : [], next_cursor: null }),
    });
  });

  try {
    await page.goto("/admin/login");
    await page.locator("#credential").fill(credential);
    await page.getByRole("button", { name: "Войти" }).click();
    await page.waitForURL((url) => !url.pathname.endsWith("/login"), { timeout: 30_000 });
    await expect.poll(() => page.evaluate(() =>
      (window as Window & { __qaNotificationSource?: EventTarget & { readyState: number } })
        .__qaNotificationSource?.readyState === 1,
    )).toBe(true);

    await page.goto("/admin/snapshots");
    const emptyState = page.getByText("Снапшотов нет. Создайте страницу, чтобы получить корневой снапшот.", { exact: true });
    await expect(emptyState).toBeVisible();
    await expect.poll(() => snapshotReads).toBeGreaterThan(0);
    const initialReadCount = snapshotReads;

    delivered = true;
    const eventDispatched = await page.evaluate(() =>
      (window as Window & { __qaNotificationSource?: EventTarget })
        .__qaNotificationSource?.dispatchEvent(new Event("snapshot.state_changed")) ?? false,
    );
    expect(eventDispatched).toBe(true);
    await expect(page.getByText("Delivered event snapshot", { exact: false })).toBeVisible();
    await expect(emptyState).toBeHidden();
    await expect.poll(() => snapshotReads).toBeGreaterThan(initialReadCount);
  } finally {
    await context.close();
  }
});
