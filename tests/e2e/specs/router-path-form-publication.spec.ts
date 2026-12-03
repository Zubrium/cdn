import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { adminWrite } from "../helpers/api";
import { loginAdmin } from "../helpers/target";

interface FormSchema {
  id: string;
  key: string;
  version: number;
}

test("E2E-ROUTER-PATH-005 publishes Forms routes by relative path in Admin", async ({ browser }) => {
  const { context, page, headers } = await loginAdmin(browser);
  try {
    await page.setViewportSize({ width: 390, height: 844 });
    const suffix = randomUUID().replaceAll("-", "");
    const key = `qa-${suffix}`;
    const created = await adminWrite<FormSchema>(context.request, headers, "PUT", "/api/admin/forms/schemas", {
      body: {
        key,
        fields: { message: { type: "text", required: true, min_length: 1, max_length: 100 } },
        expected_revision: 0,
      },
    });
    expect(created.status, JSON.stringify(created.body)).toBe(200);

    await page.goto(`/admin/forms/${created.body.id}`);
    const openPublish = page.getByRole("button", { name: "Опубликовать форму" });
    await openPublish.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Опубликовать форму" });
    await expect(dialog.getByRole("textbox", { name: "Базовый путь" })).toHaveValue(`/forms/${key}`);
    await expect(dialog.getByText("Host", { exact: true })).toHaveCount(0);
    await dialog.getByRole("textbox", { name: "Базовый путь" }).fill(`/qa/forms/${key}`);

    const beforeCancel = await context.request.get("/api/admin/router/routes?limit=100", { headers });
    expect(beforeCancel.status()).toBe(200);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    const afterCancel = await context.request.get("/api/admin/router/routes?limit=100", { headers });
    expect(await afterCancel.json()).toEqual(await beforeCancel.json());

    await openPublish.click();
    await expect(dialog.getByRole("textbox", { name: "Базовый путь" })).toHaveValue(`/forms/${key}`);
    await dialog.getByRole("textbox", { name: "Базовый путь" }).fill(`/qa/forms/${key}`);

    const createdRoutes: Array<{ response: import("@playwright/test").Response; requestBody: Record<string, unknown> }> = [];
    page.on("response", (response) => {
      if (response.request().method() !== "POST" || !response.url().endsWith("/api/admin/router/routes")) return;
      createdRoutes.push({ response, requestBody: response.request().postDataJSON() as Record<string, unknown> });
    });
    const publish = dialog.getByRole("button", { name: "Опубликовать", exact: true });
    await publish.focus();
    await page.keyboard.press("Enter");
    await expect.poll(() => createdRoutes.length).toBe(2);
    await expect(dialog).toBeHidden();

    const routeRequests = createdRoutes.map(({ requestBody }) => requestBody);
    expect(routeRequests.map((body) => body.path).sort()).toEqual([`/qa/forms/${key}`, `/qa/forms/${key}/submit`].sort());
    for (const body of routeRequests) {
      expect(body).not.toHaveProperty("host");
      expect(body.match).toBe("exact");
      expect(body.target).toMatchObject({ kind: "registered-operation" });
    }

    const savedRoutes = await Promise.all(createdRoutes.map(async ({ response, requestBody }) => {
      expect(response.status()).toBe(201);
      const body = await response.json() as { id: string; path: string };
      expect(body.path).toBe(requestBody.path);
      return body;
    }));
    const expectedPaths = [`/qa/forms/${key}`, `/qa/forms/${key}/submit`].sort();
    await expect.poll(async () => {
      const routes = await Promise.all(savedRoutes.map(async (createdRoute) => {
        const response = await context.request.get(`/api/admin/router/routes/${encodeURIComponent(createdRoute.id)}`, { headers });
        if (!response.ok()) return "";
        return ((await response.json()) as { path: string }).path;
      }));
      return routes.sort();
    }).toEqual(expectedPaths);

    const routeListResponse = page.waitForResponse((response) =>
      response.request().method() === "GET" && new URL(response.url()).pathname === "/api/admin/router/routes",
    );
    await page.goto("/admin/router/routes");
    const firstRoutePage = await routeListResponse;
    expect(firstRoutePage.status()).toBe(200);
    let nextCursor = ((await firstRoutePage.json()) as { next_cursor?: string | null }).next_cursor ?? undefined;
    const routeHeadings = expectedPaths.map((path) => page.getByRole("heading", { name: path, exact: true }));
    const loadMore = page.getByRole("button", { name: "Загрузить ещё маршруты", exact: true });
    const allRoutesVisible = async () =>
      (await Promise.all(routeHeadings.map((heading) => heading.count()))).every((count) => count === 1);
    await expect.poll(async () => (await allRoutesVisible()) || (await loadMore.isVisible())).toBe(true);
    for (let pageIndex = 0; pageIndex < 100; pageIndex += 1) {
      if (await allRoutesVisible()) break;
      if (!nextCursor) break;
      await expect(loadMore).toBeVisible();
      const requestedCursor = nextCursor;
      const nextRoutePageResponse = page.waitForResponse((response) => {
        const url = new URL(response.url());
        return response.request().method() === "GET" && url.pathname === "/api/admin/router/routes" &&
          url.searchParams.get("cursor") === requestedCursor;
      });
      await loadMore.click();
      const nextRoutePage = await nextRoutePageResponse;
      expect(nextRoutePage.status()).toBe(200);
      nextCursor = ((await nextRoutePage.json()) as { next_cursor?: string | null }).next_cursor ?? undefined;
      if (nextCursor) await expect(loadMore).toBeEnabled();
      else await expect(loadMore).toBeHidden();
    }
    for (const heading of routeHeadings) await expect(heading).toHaveCount(1);
    await expect(page.getByRole("textbox", { name: "Host", exact: true })).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  } finally {
    await context.close();
  }
});
