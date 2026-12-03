import { expect, test } from "@playwright/test";
import { uploadPNGFixture } from "../helpers/files";
import { adminURL, loginAdmin, publicURL } from "../helpers/target";

test("E2E-ROUTER-PATH-003 previews, clears, and recreates the path-only route set", async ({ browser, request }) => {
  const session = await loginAdmin(browser);
  const { context, page, headers } = session;
  try {
    const file = await uploadPNGFixture(session);
    const before = await context.request.get(`${adminURL}/api/admin/router/routes?limit=100`, { headers });
    expect(before.status()).toBe(200);
    expect((await before.json()).items.length).toBeGreaterThan(0);

    await page.goto("/admin/router/routes");
    const previewResponse = page.waitForResponse((response) =>
      response.request().method() === "GET" && response.url().endsWith("/api/admin/router/routes/clear-preview"));
    await page.getByRole("button", { name: "Очистить все маршруты" }).click();
    const dialog = page.getByRole("dialog", { name: "Очистить все маршруты Router?" });
    await expect(dialog).toBeVisible();
    const previewHTTP = await previewResponse;
    expect(previewHTTP.status()).toBe(200);
    const preview = await previewHTTP.json() as {
      token: string;
      route_count: number;
      idempotency_receipt_count: number;
      can_clear: boolean;
    };
    expect(preview.token).toMatch(/^[a-f0-9]{64}$/u);
    expect(preview.route_count).toBeGreaterThan(0);
    expect(preview.idempotency_receipt_count).toBeGreaterThan(0);
    expect(preview.can_clear).toBe(true);
    const clearButton = dialog.getByRole("button", { name: "Очистить набор" });
    await expect(clearButton).toBeDisabled();
    await dialog.getByRole("textbox", { name: /Для подтверждения/u }).fill("CLEAR ALL ROUTER ROUTES");
    const clearResponse = page.waitForResponse(async (response) => {
      if (response.request().method() !== "POST" || !response.url().endsWith("/api/admin/router/routes/clear") || !response.ok()) return false;
      return (await response.json()).complete === true;
    });
    await clearButton.click();
    const clearedHTTP = await clearResponse;
    expect(clearedHTTP.status()).toBe(200);
    await expect(dialog).toBeHidden();

    const after = await context.request.get(`${adminURL}/api/admin/router/routes?limit=100`, { headers });
    expect(after.status()).toBe(200);
    expect((await after.json()).items).toHaveLength(0);

    const routePath = `/qa/recreated/${file.name}`;
    await page.getByRole("button", { name: "Новый маршрут" }).click();
    const editor = page.getByRole("dialog", { name: "Новый публичный маршрут" });
    await editor.getByRole("textbox", { name: "Путь", exact: true }).fill(routePath);
    await editor.getByRole("button", { name: "Выбрать файл из Core" }).click();
    const picker = page.getByRole("dialog", { name: "Выбрать файл для маршрута" });
    await picker.getByRole("textbox", { name: "Поиск медиа" }).fill(file.name);
    await picker.getByRole("button", { name: new RegExp(file.name, "u") }).click();
    await picker.getByRole("button", { name: "Выбрать", exact: true }).click();
    await editor.locator("#router-file-disposition").selectOption("inline");
    const createResponse = page.waitForResponse((response) => response.request().method() === "POST" &&
      response.url().endsWith("/api/admin/router/routes"));
    await editor.getByRole("button", { name: "Создать маршрут" }).click();
    await page.getByRole("button", { name: "Сделать доступным" }).click();
    const createdHTTP = await createResponse;
    expect(createdHTTP.status()).toBe(201);
    expect(createdHTTP.request().postDataJSON()).not.toHaveProperty("host");
    const created = await createdHTTP.json() as { path: string; target: { disposition?: string } };
    expect(created.path).toBe(routePath);
    expect(created.target.disposition).toBe("inline");

    const throughFirstHost = await request.get(`${publicURL}${routePath}`, {
      headers: { Host: "one.external.example", "X-Forwarded-Host": "spoofed.example" },
    });
    const throughSecondHost = await request.get(`${publicURL}${routePath}`, { headers: { Host: "two.external.example" } });
    expect(throughFirstHost.status()).toBe(200);
    expect(throughSecondHost.status()).toBe(200);
    expect(await throughFirstHost.body()).toEqual(file.bytes);
    expect(await throughSecondHost.body()).toEqual(file.bytes);
  } finally {
    await context.close();
  }
});
