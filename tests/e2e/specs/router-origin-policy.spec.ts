import { expect, test } from "@playwright/test";
import { adminURL, loginAdmin } from "../helpers/target";

test("E2E-ROUTER-PATH-006 rejects cookie writes without exact Origin and CSRF", async ({ browser, playwright }) => {
  const { context, headers } = await loginAdmin(browser);
  const writeClient = await playwright.request.newContext({ baseURL: adminURL });
  try {
    const cookies = await context.cookies();
    const sessionCookie = cookies.find((cookie) => cookie.name === "zubrium_admin_session");
    const csrfCookie = cookies.find((cookie) => cookie.name === "zubrium_admin_csrf");
    expect(sessionCookie?.value).toBeTruthy();
    expect(csrfCookie?.value).toBeTruthy();
    const cookieHeader = `zubrium_admin_session=${sessionCookie!.value}; zubrium_admin_csrf=${csrfCookie!.value}`;
    const previewPath = "/api/admin/router/routes/clear-preview";
    const clearPath = "/api/admin/router/routes/clear";
    const initial = await writeClient.get(`${adminURL}${previewPath}`, { headers: { Cookie: cookieHeader } });
    expect(initial.status()).toBe(200);
    const before = await initial.json() as { token: string; route_count: number; idempotency_receipt_count: number };
    expect(before.route_count).toBeGreaterThan(0);
    const body = { expected_inventory: before.token, confirmation: "CLEAR ALL ROUTER ROUTES" };

    const wrongOrigin = await writeClient.post(`${adminURL}${clearPath}`, {
      headers: {
        Cookie: cookieHeader,
        Origin: "https://attacker.invalid",
        "X-CSRF-Token": headers["X-CSRF-Token"]!,
      },
      data: body,
    });
    expect(wrongOrigin.status()).toBe(403);

    const missingCSRF = await writeClient.post(`${adminURL}${clearPath}`, {
      headers: { Cookie: cookieHeader, Origin: adminURL },
      data: body,
    });
    expect(missingCSRF.status()).toBe(403);

    const final = await writeClient.get(`${adminURL}${previewPath}`, { headers: { Cookie: cookieHeader } });
    expect(final.status()).toBe(200);
    const after = await final.json() as typeof before;
    expect(after.token).toBe(before.token);
    expect(after.route_count).toBe(before.route_count);
    expect(after.idempotency_receipt_count).toBe(before.idempotency_receipt_count);
  } finally {
    await writeClient.dispose();
    await context.close();
  }
});
