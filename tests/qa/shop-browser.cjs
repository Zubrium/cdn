// Opt-in browser checks for the disposable Shop QA server.
// See tests/qa/evidence/20261217-shop-engine.md for the run and its limits.
const { chromium } = require('../e2e/node_modules/playwright');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const assert = require('node:assert/strict');

const dir = process.env.SHOP_QA_DIR;
const url = process.env.SHOP_QA_ADMIN_URL;
const phase = process.env.SHOP_QA_BROWSER_PHASE;
if (!dir || !/^\/tmp\/shop-qa-[a-zA-Z0-9-]+$/.test(dir) ||
    !url || !/^http:\/\/127\.0\.0\.1:[0-9]+$/.test(url) ||
    !['initial', 'review', 'apply', 'conflict-view'].includes(phase)) {
  throw new Error('Declare a disposable QA directory, loopback URL and browser phase');
}
if (phase !== 'conflict-view' && process.env.SHOP_QA_BROWSER_WRITES !== '1') {
  throw new Error('Set SHOP_QA_BROWSER_WRITES=1 only for a disposable QA server');
}

async function main() {
  const health = await fetch(url + '/healthz');
  assert.equal(health.status, 204);
  const browser = await chromium.launch({ headless: true });
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    await page.goto(url + '/admin/login');
    await page.getByLabel('Учётный ключ').fill(readFileSync(join(dir, 'bootstrap'), 'utf8').trim());
    await page.getByRole('button', { name: 'Войти', exact: true }).click();
    await page.getByRole('heading', { name: 'Войти в Zubrium' }).waitFor({ state: 'hidden' });
    await page.goto(url + '/admin/shop');
    await page.getByRole('heading', { name: 'Магазин фич' }).waitFor();

    if (phase === 'initial') {
      await page.getByLabel('Владелец GitHub').fill('docup1');
      await page.getByLabel('Репозиторий', { exact: true }).fill('test');
      await page.getByRole('button', { name: 'Добавить источник' }).click();
      const source = page.locator('article').filter({ hasText: 'docup1/test' });
      await source.getByRole('button', { name: 'Проверить' }).click();
      await source.getByRole('button', { name: 'Каталог' }).click();
      const release = page.getByRole('heading', { name: 'shop-v1', exact: true }).locator('..');
      for (const feature of ['qa-button · 1.0.0', 'qa-article · 1.1.0']) {
        await release.getByText(feature, { exact: true }).locator('..')
          .getByRole('button', { name: 'Импортировать' }).click();
        await page.getByText('Запрос выполнен').waitFor();
      }
      await page.getByRole('button', { name: 'Импорты' }).click();
      await page.getByText(/qa-button · 1.0.0 · ready/).waitFor({ timeout: 120000 });
      await page.getByText(/qa-article · 1.1.0 · ready/).waitFor({ timeout: 120000 });
      await page.getByRole('button', { name: 'Автообновление' }).click();
      await page.getByLabel('Ключ фичи').fill('qa-button');
      await page.getByLabel('Минимальная версия').fill('1.0.0');
      await page.getByLabel('Автоимпорт').check();
      await page.getByRole('button', { name: 'Сохранить политику' }).click();
      await page.getByText(/qa-button · включено/).waitFor();
      await page.setViewportSize({ width: 390, height: 844 });
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 390);
    } else {
      await page.getByRole('button', { name: 'Предложения' }).click();
      if (phase === 'review') {
        const base = page.locator('article').filter({ hasText: 'Shop QA Base' }).first();
        await base.getByRole('button', { name: 'Посмотреть и исправить' }).click();
        await page.getByRole('heading', { name: 'Предпросмотр конфигурации' }).waitFor();
        await base.locator('fieldset').first().locator('select').first().selectOption({ label: '1.0.0' });
        let dialog = page.waitForEvent('dialog');
        let click = base.getByRole('button', { name: 'Закрыть' }).click();
        await (await dialog).dismiss();
        await click;
        dialog = page.waitForEvent('dialog');
        click = base.getByRole('button', { name: 'Закрыть' }).click();
        await (await dialog).accept();
        await click;
        await base.getByRole('button', { name: 'Посмотреть и исправить' }).click();
        await base.getByRole('button', { name: 'Проверить конфигурацию' }).click();
        await page.getByRole('heading', { name: 'Предпросмотр конфигурации' }).waitFor({ state: 'hidden' });
      } else if (phase === 'apply') {
        await page.locator('article').filter({ hasText: 'Shop QA Child' }).getByRole('checkbox').check();
        await page.locator('article').filter({ hasText: 'Shop QA Base' }).getByRole('checkbox').check();
        page.once('dialog', d => d.accept());
        await page.getByRole('button', { name: 'Применить выбранные' }).click();
        for (const name of ['Shop QA Base', 'Shop QA Child']) {
          await page.locator('article').filter({ hasText: name }).getByText(/· saved/).waitFor({ timeout: 180000 });
        }
      } else {
        await page.locator('article').filter({ hasText: 'snapshot_changed' }).waitFor();
        await page.locator('article').filter({ hasText: 'parent_not_saved' }).waitFor();
      }
    }
    assert.deepEqual(errors, []);
    console.log('PASS Shop browser ' + phase);
  } finally {
    await browser.close();
  }
}
main().catch(error => { console.error(error.message); process.exitCode = 1; });
