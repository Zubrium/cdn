import { mkdir, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { expect, test } from "@playwright/test";
import * as chromeLauncher from "chrome-launcher";
import lighthouse from "lighthouse";
import { adminURL, loadProviderRunState, loginAdmin, publicURL, runId } from "../helpers/target";

interface SnapshotView {
  payload: { config: {
    tree: { placements: Array<{ feature: { key: string; version: string; digest: string } }> };
    dependency_lock: Array<{ key: string; version: string; digest: string; api_version: string }>;
  } };
}

interface BootstrapView {
  placements: Array<{ context: { featureKey: string; libraryModules?: Record<string, { exports: string[] }> } }>;
}

test("E2E-FEATURE-PROVIDER-001 publishes and hydrates two pages through one shared UI-kit", async ({ browser }) => {
  const state = await loadProviderRunState();
  const reportPath = process.env.E2E_FEATURE_PROVIDER_LIGHTHOUSE_OUTPUT_FILE;
  if (!reportPath) throw new Error("E2E_FEATURE_PROVIDER_LIGHTHOUSE_OUTPUT_FILE is required for evidence");
  const { context: adminContext } = await loginAdmin(browser);
  const serverContext = await browser.newContext({ javaScriptEnabled: false });
  const lighthouseReports: Array<Record<string, unknown>> = [];
  const persistLighthouseReports = async () => {
    const output = resolve(reportPath);
    await mkdir(dirname(output), { recursive: true });
    await writeFile(output, `${JSON.stringify({ runId, reports: lighthouseReports }, null, 2)}\n`, { mode: 0o600 });
  };
  let chrome: Awaited<ReturnType<typeof chromeLauncher.launch>> | undefined;
  try {
    let sharedProviderDigest: string | undefined;
    for (const pageState of state.providerPages) {
      const snapshotResponse = await adminContext.request.get(
        `${adminURL}/api/admin/snapshots/${encodeURIComponent(pageState.snapshotID)}`,
      );
      expect(snapshotResponse.status(), `snapshot API status for ${pageState.path}`).toBe(200);
      const snapshot = await snapshotResponse.json() as SnapshotView;
      const config = snapshot.payload.config;
      expect(config.tree.placements.map((p) => p.feature.key)).toEqual([
        "qa-provider-document", "qa-primary-button", "qa-secondary-button",
      ]);
      expect(config.dependency_lock).toHaveLength(1);
      expect(config.dependency_lock[0]).toMatchObject({ key: "qa-ui-kit", version: "1.0.0", api_version: "v1" });
      const providerDigest = config.dependency_lock[0]?.digest;
      expect(providerDigest).toMatch(/^[a-f0-9]{64}$/);
      if (sharedProviderDigest === undefined) sharedProviderDigest = providerDigest;
      else expect(providerDigest, "both snapshots pin the same immutable provider package").toBe(sharedProviderDigest);

      const noJavaScript = await serverContext.newPage();
      const response = await noJavaScript.goto(publicURL + pageState.path);
      expect(response?.status(), `server-rendered route ${pageState.path}`).toBe(200);
      const roots = noJavaScript.locator("main [data-feature-placement]");
      await expect(roots).toHaveCount(2);
      await expect(roots.locator("button")).toHaveCount(2);
      await expect(roots.nth(0).getByRole("button")).toHaveText(pageState.placements[0]!.label);
      await expect(roots.nth(1).getByRole("button")).toHaveText(pageState.placements[1]!.label);
      const renderedInstanceIDs = await roots.locator("button").evaluateAll((buttons) =>
        buttons.map((button) => (button as HTMLButtonElement).dataset.sharedUiKitInstance),
      );
      expect(renderedInstanceIDs[0]).toBeTruthy();
      expect(renderedInstanceIDs[0], `one provider instance rendered both placements on ${pageState.path}`).toBe(renderedInstanceIDs[1]);

      const bootstrap = JSON.parse(
        (await noJavaScript.locator("#website-bootstrap").textContent())!,
      ) as BootstrapView;
      expect(bootstrap.placements.map((p) => p.context.featureKey)).toEqual([
        "qa-provider-document", ...pageState.placements.map((p) => p.featureKey),
      ]);
      for (const placement of bootstrap.placements.slice(1)) {
        expect(placement.context.libraryModules?.["qa-ui-kit"]?.exports).toEqual(["mountButton", "hydrateButton"]);
      }
      await noJavaScript.close();

      const hydrated = await browser.newPage();
      const pageErrors: string[] = [];
      hydrated.on("pageerror", (error) => pageErrors.push(error.message));
      const hydratedResponse = await hydrated.goto(publicURL + pageState.path);
      expect(hydratedResponse?.status(), `hydrated route ${pageState.path}`).toBe(200);
      for (const placement of pageState.placements) {
        const root = hydrated.locator(`[data-feature-placement="${placement.id}"]`);
        const button = root.getByRole("button", { name: placement.label, exact: true });
        await expect(button).toHaveAttribute("data-shared-ui-kit-hydrated", /^qa-ui-kit-\d+$/);
        await button.click();
        await expect(root).toHaveAttribute("data-activated-by", placement.id);
      }
      expect(pageErrors, `browser lifecycle errors on ${pageState.path}`).toEqual([]);
      await hydrated.close();
    }

    chrome = await chromeLauncher.launch({
      chromePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH || browser.browserType().executablePath(),
      chromeFlags: ["--headless"],
    });
    const lighthouseThresholdFailures: string[] = [];
    for (const pageState of state.providerPages) {
      const url = `${publicURL}${pageState.path}`;
      const result = await lighthouse(url, {
        logLevel: "error",
        output: "json",
        onlyCategories: ["performance", "accessibility", "best-practices", "seo"],
        port: chrome.port,
        throttlingMethod: "provided",
      });
      if (!result) throw new Error(`Lighthouse returned no report for ${pageState.path}`);
      const categories = result.lhr.categories;
      const scores = {
        performance: categories.performance?.score ?? null,
        accessibility: categories.accessibility?.score ?? null,
        bestPractices: categories["best-practices"]?.score ?? null,
        seo: categories.seo?.score ?? null,
      };
      if (!Object.values(scores).every((score) => typeof score === "number")) {
        throw new Error(`Lighthouse omitted one or more category scores for ${pageState.path}: ${JSON.stringify(scores)}`);
      }
      const failedAudits = Object.fromEntries(
        ["performance", "accessibility", "best-practices", "seo"].map((categoryID) => {
          const category = categories[categoryID];
          const failures = (category?.auditRefs ?? [])
            .map(({ id }) => result.lhr.audits[id])
            .filter((audit) => audit && audit.score !== null && audit.score !== 1)
            .map((audit) => ({
              id: audit.id,
              score: audit.score,
              title: audit.title,
              displayValue: audit.displayValue ?? "",
              details: audit.details && "items" in audit.details && Array.isArray(audit.details.items)
                ? audit.details.items.slice(0, 20)
                : [],
            }));
          return [categoryID, failures];
        }),
      );
      const displayedPath = new URL(result.lhr.finalDisplayedUrl).pathname;
      lighthouseReports.push({
        path: displayedPath,
        lighthouseVersion: result.lhr.lighthouseVersion,
        scores,
        failedAudits,
      });
      await persistLighthouseReports();
      if (scores.performance! < 0.8 || scores.accessibility !== 1 ||
          scores.bestPractices! < 0.9 || scores.seo! < 0.9 || displayedPath !== pageState.path) {
        lighthouseThresholdFailures.push(`${pageState.path}: ${JSON.stringify({ displayedPath, scores, failedAudits })}`);
      }
    }
    expect(lighthouseThresholdFailures, JSON.stringify(lighthouseReports, null, 2)).toEqual([]);
  } finally {
    await chrome?.kill();
    await serverContext.close();
    await adminContext.close();
  }
});
