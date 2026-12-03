import { expect, test } from "@playwright/test";
import { uploadPNGFixture } from "../helpers/files";
import { loginAdmin, publicURL } from "../helpers/target";

test("E2E-ROUTER-006 requires a file disposition and serves the explicit mode", async ({ browser, request }) => {
  const session = await loginAdmin(browser);
  const { context, page } = session;
  try {
    const file = await uploadPNGFixture(session);
    const firstHost = `router-${file.id}.example.test`;
    const secondHost = `other-${file.id}.example.test`;
    const path = `/qa/${file.name}`;
    await page.goto("/admin/router/routes");
    await page.getByRole("button", { name: "Новый маршрут" }).click();
    const editor = page.getByRole("dialog", { name: "Новый публичный маршрут" });
    await expect(editor.getByRole("textbox", { name: "Host", exact: true })).toHaveCount(0);
    await editor.getByRole("textbox", { name: "Путь", exact: true }).fill(path);
    await editor.getByRole("button", { name: "Файл Core" }).click();
    await editor.getByRole("button", { name: "Выбрать файл из Core" }).click();
    const picker = page.getByRole("dialog", { name: "Выбрать файл для маршрута" });
    await picker.getByRole("textbox", { name: "Поиск медиа" }).fill(file.name);
    await picker.getByRole("button", { name: new RegExp(file.name, "u") }).click();
    await picker.getByRole("button", { name: "Выбрать", exact: true }).click();
    const disposition = editor.locator("#router-file-disposition");
    await expect(disposition).toHaveValue("");
    await expect(editor.getByRole("button", { name: "Создать маршрут" })).toBeDisabled();
    await disposition.selectOption("inline");

    const created = page.waitForResponse((response) => response.request().method() === "POST" &&
      response.url().endsWith("/api/admin/router/routes"));
    await editor.getByRole("button", { name: "Создать маршрут" }).click();
    await page.getByRole("button", { name: "Сделать доступным" }).click();
    const accepted = await created;
    expect(accepted.status()).toBe(201);
    expect(accepted.request().postDataJSON()).not.toHaveProperty("host");
    expect(accepted.request().postDataJSON().target.disposition).toBe("inline");
    expect((await accepted.json()).target.disposition).toBe("inline");
    const inline = await request.get(`${publicURL}${path}`, { headers: { Host: firstHost, "X-Forwarded-Host": "attacker.example.test" } });
    expect(inline.status()).toBe(200);
    expect(inline.headers()["content-disposition"]).toMatch(/^inline\b/);
    expect(await inline.body()).toEqual(file.bytes);
    const otherHost = await request.get(`${publicURL}${path}`, { headers: { Host: secondHost } });
    expect(otherHost.status()).toBe(200);
    expect(otherHost.headers()["content-disposition"]).toMatch(/^inline\b/);
    expect((await request.get(`${publicURL}${path}/other`, { headers: { Host: firstHost } })).status()).toBe(404);

    const routeListResponse = page.waitForResponse((response) => {
      const url = new URL(response.url());
      return response.request().method() === "GET" && url.pathname === "/api/admin/router/routes";
    });
    await page.goto("/admin/router/routes");
    const browserListResponse = await routeListResponse;
    expect(browserListResponse.status()).toBe(200);
    const browserRoutePage = await browserListResponse.json() as { items: Array<{
      path: string;
      target: { kind: string; default_locale?: string; locale_targets?: Array<{ locale: string }> };
    }> };
    expect(browserRoutePage.items.some((item) => item.path === path), JSON.stringify(browserRoutePage.items)).toBe(true);
    const artifactRoute = browserRoutePage.items.find((item) => item.target.kind === "static-site-artifact");
    expect(artifactRoute?.target.locale_targets?.length).toBeGreaterThan(0);
    const route = page.locator("article").filter({ has: page.getByRole("heading", { name: path, exact: true }) });
    await expect(route.getByRole("heading", { name: path, exact: true })).toBeVisible();
    const artifactCard = page.locator("article").filter({ has: page.getByRole("heading", { name: artifactRoute?.path ?? "", exact: true }) });
    await expect(artifactCard).toContainText(`Локали: ${artifactRoute?.target.locale_targets?.map((item) => item.locale).join(" · ")}`);
    await route.getByRole("button", { name: "Изменить цель" }).click();
    const edit = page.getByRole("dialog", { name: "Изменить цель маршрута" });
    await expect(edit.locator("#router-file-disposition")).toHaveValue("inline");
    await edit.locator("#router-file-disposition").selectOption("attachment");
    const replaced = page.waitForResponse((response) =>
      response.request().method() === "PUT" && response.url().includes("/api/admin/router/routes/"));
    await edit.getByRole("button", { name: "Сохранить цель" }).click();
    await page.getByRole("button", { name: "Сделать доступным" }).click();
    const updated = await replaced;
    expect(updated.status()).toBe(200);
    expect(updated.request().postDataJSON().target.disposition).toBe("attachment");
    expect((await updated.json()).target.disposition).toBe("attachment");
    const attachment = await request.head(`${publicURL}${path}`, { headers: { Host: secondHost } });
    expect(attachment.status()).toBe(200);
    expect(attachment.headers()["content-disposition"]).toMatch(/^attachment\b/);
    expect(await attachment.body()).toHaveLength(0);

    await page.goto("/admin/site/pages");
    await expect(page.getByRole("heading", { name: "Страницы", exact: true })).toBeVisible();
    await expect(page.locator("#router-file-disposition")).toHaveCount(0);
  } finally {
    await context.close();
  }
});
