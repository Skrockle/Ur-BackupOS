// Real Chromium UI probe over a synthetic projection; native qualification is
// independently exercised by internal/nativelab's browser-catalog restore.
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');
const axe = require(process.env.URBACKUPOS_AXE || 'axe-core');
async function main() {
  const [manifest, output, mode = 'available'] = process.argv.slice(2);
  assert(path.isAbsolute(manifest) && path.isAbsolute(output));
  assert(['available', 'queued', 'expired'].includes(mode));
  const fixture = JSON.parse(fs.readFileSync(manifest, 'utf8'));
  assert.equal(process.env.NODE_EXTRA_CA_CERTS, fixture.ca);
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const browser = await chromium.launch({ headless: true });
  const contexts = [], checks = [], foreign = [], commands = [];
  const audit = async page => {
    await page.evaluate(axe.source);
    const result = await page.evaluate(() => axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'] } }));
    assert.deepEqual(result.violations.map(v => ({ id: v.id, count: v.nodes.length })), []);
  };
  try {
    for (const language of ['en', 'de']) {
      const en = language === 'en', pair = fixture.certificates.operator;
      const context = await browser.newContext({ clientCertificates: [{ origin: fixture.url, certPath: pair[0], keyPath: pair[1] }], locale: en ? 'en-US' : 'de-DE', viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
      contexts.push(context);
      const page = await context.newPage(); page.setDefaultTimeout(10000);
      page.on('request', request => {
        if (new URL(request.url()).origin !== fixture.url) foreign.push('external');
        if (request.url().includes('/catalog/') && request.method() === 'POST') {
          assert.equal(new URL(request.url()).search, '');
          const body = new URLSearchParams(request.postData());
          for (const name of ['add', 'open', 'page', 'remove', 'use']) if (body.has(name)) {
            assert.equal(body.getAll(name).length, 1);
            commands.push(name); // Never record path values, cookies or tokens.
          }
        }
      });
      await page.goto(fixture.url + '/admin/login');
      await page.getByRole('button', { name: en ? 'Open administration' : 'Verwaltung öffnen', exact: true }).click();
      await page.waitForURL('**/admin/overview');
      await page.goto(fixture.url + '/admin/restores/new');
      const id = await page.locator('input[name=id]').inputValue();
      await page.locator('#field-point').focus(); await page.keyboard.press('Alt+ArrowDown'); await page.keyboard.press('Escape');
      await page.locator('#field-point').selectOption('alpha');
      await page.locator('#field-destination').selectOption('restore-volume');
      await page.getByRole('button', { name: en ? 'Load file catalog' : 'Dateikatalog laden', exact: true }).click();
      await expect(page.locator('[data-catalog-status]')).toHaveAttribute('data-catalog-status', mode);
      await expect(page.locator('input[name=id]')).toHaveValue(id);
      await page.getByText(en ? 'Backup point and catalog details' : 'Sicherungspunkt und Katalogdetails', { exact: true }).focus();
      await page.keyboard.press('Enter');
      await expect(page.locator('.form-facts')).toHaveAttribute('open', '');
      await page.keyboard.press('Enter');
      const refresh = () => page.getByRole('button', { name: en ? 'Refresh view' : 'Ansicht aktualisieren', exact: true }).click();
      for (const theme of ['dark', 'light', 'system']) {
        await context.addCookies([{ name: '__Host-urbackupos-theme', value: theme, url: fixture.url, secure: true, sameSite: 'Strict' }]);
        await refresh(); await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
        await audit(page);
        if (theme !== 'system') await page.screenshot({ path: path.join(output, `catalog-${mode}-${language}-${theme}.png`), fullPage: true });
      }
      if (mode !== 'available') {
        await expect(page.locator('button[name=add],button[name=open],button[name=use]')).toHaveCount(0);
        await expect(page.locator('.catalog-table')).toHaveCount(0);
        await expect(page.getByText(en ? (mode === 'queued' ? 'The file catalog is being loaded as a separate metadata job. Refresh the view as needed.' : 'The file catalog has expired. Open a new restore preparation to request a new catalog.') : (mode === 'queued' ? 'Der Dateikatalog wird als eigener Metadatenauftrag geladen. Ansicht bei Bedarf aktualisieren.' : 'Der Dateikatalog ist abgelaufen. Für einen neuen Katalog eine neue Restorevorbereitung öffnen.'), { exact: true })).toBeVisible();
        await page.setViewportSize({ width: 390, height: 844 });
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
        await audit(page);
        checks.push(`${language}/${mode}: honest state, no selection controls, manual refresh retains ID, dark/light/system, narrow and axe`);
        continue;
      }
      const command = async (name, value) => {
        // Match the exact submitter, not an index into a previous document.
        const button = page.locator(`button[name="${name}"][value=${JSON.stringify(value)}]`);
        await expect(button).toBeEnabled();
        await page.waitForLoadState('domcontentloaded');
        // Catalog POSTs can replace the document without changing the URL or ID.
        const [response] = await Promise.all([
          page.waitForResponse(response => {
            const request = response.request();
            return response.url() === fixture.url + '/admin/restores/catalog/browse' &&
              request.isNavigationRequest() && request.method() === 'POST' &&
              new URLSearchParams(request.postData()).get(name) === value;
          }),
          page.waitForEvent('domcontentloaded'),
          button.press('Enter'),
        ]);
        assert.equal(response.status(), 200, 'catalog command must succeed');
        await expect(page.locator('input[name=id]')).toHaveValue(id);
        assert.equal(new URL(page.url()).search, '');
      };
      for (const width of [1440, 1080, 760, 759, 390, 360]) {
        await page.setViewportSize({ width, height: 900 });
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'overflow at ' + width);
        const low = await page.evaluate(() => [...document.querySelectorAll('main button:not(.info),main .button,main select,.stage a,.stage button:not(.info),.stage select')].filter(e => e.offsetParent && e.getBoundingClientRect().height < 43.5).map(e => e.outerHTML.slice(0, 90)));
        assert.deepEqual(low, [], 'control height at ' + width);
        if (width === 360 || width === 1440) await page.screenshot({ path: path.join(output, `catalog-wide-${language}-${width}.png`), fullPage: true });
      }
      await page.setViewportSize({ width: 1440, height: 1000 });
      for (const theme of ['dark', 'light']) for (const palette of ['kobalt', 'tanne', 'pflaume', 'graphit']) {
        await page.evaluate(([t, p]) => { document.documentElement.dataset.theme = t; document.documentElement.dataset.palette = p; }, [theme, palette]);
        await audit(page);
      }
      await expect(page.locator('.catalog-table tbody tr')).toHaveCount(25);
      assert(!(await page.locator('button[name=add]').evaluateAll(els => els.map(el => el.value))).includes('bad\\name'));
      assert(!(await page.locator('button[name=open]').evaluateAll(els => els.map(el => el.value))).includes('link'));
      await command('add', 'docs');
      await expect(page.locator('.catalog-selection code')).toHaveText(['docs']);
      await command('open', 'docs');
      await command('add', 'docs/report.txt'); // Ancestor remains the minimal selection.
      await expect(page.locator('.catalog-selection code')).toHaveText(['docs']);
      await command('remove', 'docs');
      await expect(page.locator('.catalog-selection code')).toHaveCount(0);
      await expect(page.locator('button[name=use]')).toHaveCount(0);
      await command('add', 'docs/report.txt');
      await command('open', '.');
      await command('page', '25');
      await expect(page.locator('.catalog-table tbody tr')).toHaveCount(3);
      await command('add', '<unsafe>.txt');
      await expect(page.locator('.catalog-selection code')).toHaveText(['<unsafe>.txt', 'docs/report.txt']);
      await audit(page);
      await page.setViewportSize({ width: 390, height: 844 });
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      assert(await page.locator('.catalog-table').evaluate(el => el.scrollWidth > el.clientWidth));
      await page.screenshot({ path: path.join(output, `catalog-selected-${language}-narrow.png`), fullPage: true });
      await command('page', '0'); await command('open', 'empty');
      await expect(page.getByText(en ? 'This directory is empty.' : 'Dieses Verzeichnis ist leer.', { exact: true })).toBeVisible();
      await audit(page);
      await command('open', '.');
      await page.getByRole('link', { name: en ? 'Cancel' : 'Abbrechen', exact: true }).click();
      await expect(page.locator('[data-unsaved-dialog]')).toBeVisible();
      // Chrome restores focus synchronously on close, but the app's close
      // handler focuses the trigger again in a later task. Without waiting for
      // it, that second focus can land between the next submitter's focus and
      // Enter, which then activates the Cancel link and reopens the dialog.
      await page.evaluate(() => {
        window.catalogDialogClosed = false;
        document.querySelector('[data-unsaved-dialog]').addEventListener('close', () => setTimeout(() => { window.catalogDialogClosed = true; }, 0), { once: true });
      });
      await page.keyboard.press('Escape');
      await page.waitForFunction(() => window.catalogDialogClosed === true);
      await expect(page.locator('[data-unsaved-dialog]')).not.toBeVisible();
      await command('use', '1');
      await expect(page.locator('#field-paths')).toHaveValue('<unsafe>.txt\ndocs/report.txt');
      await expect(page.locator('input[name=id]')).toHaveValue(id);
      await page.getByRole('button', { name: en ? 'Review preview' : 'Vorschau prüfen', exact: true }).click();
      await expect(page.locator('input[name=paths]')).toHaveValue('<unsafe>.txt\ndocs/report.txt');
      await audit(page);
      await page.getByRole('button', { name: en ? 'Create restore job' : 'Restoreauftrag anlegen', exact: true }).click();
      await page.waitForURL('**/admin/jobs/detail?id=' + id);
      await expect(page.locator('.object-detail code')).toHaveText(['<unsafe>.txt', 'docs/report.txt']);
      assert(await page.evaluate(() => localStorage.length === 0 && sessionStorage.length === 0));
      checks.push(`${language}: keyboard named-command serialization, 25-row pagination, directory/empty/symlink and unsupported name, minimal selection, remove, escaped literal names, narrow/scrollbar, unsaved Escape, stable ID -> preview -> persisted detail, dark/light/system, axe and no path storage`);
    }
    assert.deepEqual(foreign, []);
    if (mode === 'available') for (const name of ['open', 'add', 'remove', 'page', 'use']) assert(commands.includes(name));
    fs.writeFileSync(path.join(output, 'catalog-browser-result.json'), JSON.stringify({ browser: browser.version(), axe: axe.version, tlsVerification: 'enabled, synthetic CA', evidence: 'synthetic State/UI only', mode, checks }, null, 2), { mode: 0o600 });
    console.log(JSON.stringify({ result: 'passed', checks: checks.length, mode, browser: browser.version() }));
  } finally {
    for (const context of contexts) await context.close();
    await browser.close(); fs.writeFileSync(manifest + '.stop', '', { mode: 0o600 });
  }
}
main().catch(error => { console.error(error.stack); process.exitCode = 1; });
