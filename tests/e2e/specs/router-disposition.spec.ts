import { expect, test } from "@playwright/test";
import { uploadPNGFixture } from "../helpers/files";
import { loginAdmin, publicURL } from "../helpers/target";

test("E2E-ROUTER-006 requires a file disposition and serves the explicit mode", async ({ browser, request }) => {
  const session = await loginAdmin(browser);
  const { context, page } = session;
  try {
    const file = await uploadPNGFixture(session);
    const host = "router-disposition.example.test";
    const path = `/qa/${file.name}`;
    await page.goto("/admin/router/routes");
    await page.getByRole("button", { name: "Новый маршрут" }).click();
    const editor = page.getByRole("dialog", { name: "Новый публичный маршрут" });
    await editor.getByRole("textbox", { name: "Host", exact: true }).fill(host);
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
    expect(accepted.request().postDataJSON().target.disposition).toBe("inline");
    expect((await accepted.json()).target.disposition).toBe("inline");
    const inline = await request.get(`${publicURL}${path}`, { headers: { Host: host } });
    expect(inline.status()).toBe(200);
    expect(inline.headers()["content-disposition"]).toMatch(/^inline\b/);
    expect(await inline.body()).toEqual(file.bytes);
    expect((await request.get(`${publicURL}${path}/other`, { headers: { Host: host } })).status()).toBe(404);

    const route = page.locator("article").filter({ has: page.getByRole("heading", { name: host + path, exact: true }) });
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
    const attachment = await request.head(`${publicURL}${path}`, { headers: { Host: host } });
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
