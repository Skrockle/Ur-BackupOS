// Synthetic browser-state probe; no native backup/restore qualification.
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');
const axe = require(process.env.URBACKUPOS_AXE || 'axe-core');
async function main() {
  const manifest = process.argv[2], output = process.argv[3];
  assert(path.isAbsolute(manifest) && path.isAbsolute(output));
  const fixture = JSON.parse(fs.readFileSync(manifest, 'utf8'));
  assert.equal(process.env.NODE_EXTRA_CA_CERTS, fixture.ca);
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const browser = await chromium.launch({ headless: true });
  const checks = [], contexts = [], foreign = [];
  const audit = async page => {
    await page.evaluate(axe.source);
    const result = await page.evaluate(() => axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'] } }));
    assert.deepEqual(result.violations.map(v => ({ id: v.id, count: v.nodes.length })), []);
  };
  try {
    for (const language of ['en', 'de']) {
      const pair = fixture.certificates.operator;
      const context = await browser.newContext({ clientCertificates: [{ origin: fixture.url, certPath: pair[0], keyPath: pair[1] }], locale: language === 'en' ? 'en-US' : 'de-DE', viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
      contexts.push(context);
      const page = await context.newPage();
      page.setDefaultTimeout(10000);
      page.on('request', request => { if (new URL(request.url()).origin !== fixture.url) foreign.push('external'); });
      await page.goto(fixture.url + '/admin/login');
      await page.getByRole('button', { name: language === 'en' ? 'Open administration' : 'Verwaltung öffnen', exact: true }).click();
      await page.waitForURL('**/admin/overview');
      await page.goto(fixture.url + '/admin/jobs');
      await page.getByRole('link', { name: language === 'en' ? 'Prepare restore' : 'Wiederherstellung vorbereiten', exact: true }).click();
      await expect(page.locator('#field-point option[value="hidden"]')).toHaveCount(0);
      const id = await page.locator('input[name=id]').inputValue();
      for (const theme of ['dark', 'light']) {
        await context.addCookies([{ name: '__Host-urbackupos-theme', value: theme, url: fixture.url, secure: true, sameSite: 'Strict' }]);
        await page.reload();
        await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
        await audit(page);
        await page.screenshot({ path: path.join(output, `restore-${language}-${theme}.png`), fullPage: true });
      }
      for (const width of [1440, 1080, 760, 759, 390, 360]) {
        await page.setViewportSize({ width, height: 900 });
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'overflow at ' + width);
        const low = await page.evaluate(() => [...document.querySelectorAll('main button:not(.info),main .button,main select,.stage a,.stage button:not(.info),.stage select')].filter(e => e.offsetParent && e.getBoundingClientRect().height < 43.5).map(e => e.outerHTML.slice(0, 90)));
        assert.deepEqual(low, [], 'control height at ' + width);
        if (width === 360 || width === 1440) await page.screenshot({ path: path.join(output, `restore-wide-${language}-${width}.png`), fullPage: true });
      }
      await page.setViewportSize({ width: 1440, height: 1000 });
      for (const theme of ['dark', 'light']) for (const palette of ['kobalt', 'tanne', 'pflaume', 'graphit']) {
        await page.evaluate(([t, p]) => { document.documentElement.dataset.theme = t; document.documentElement.dataset.palette = p; }, [theme, palette]);
        await audit(page);
      }
      // GET reloads create a fresh draft; preserve the current one through POST.
      const currentID = await page.locator('input[name=id]').inputValue();
      assert.notEqual(currentID, id);
      await page.locator('#field-point').focus();
      await page.keyboard.press('Alt+ArrowDown');
      await page.keyboard.press('Escape');
      await page.locator('#field-point').selectOption('alpha');
      await page.locator('#field-destination').selectOption('restore-volume');
      await page.locator('label[for=field-paths]').click();
      await expect(page.locator('#field-paths')).toBeFocused();
      await page.locator('#field-paths').fill(Array.from({ length: 32 }, (_, i) => String(i) + '-'.repeat(120)).join('\n'));
      assert(await page.locator('#field-paths').evaluate(el => el.scrollHeight > el.clientHeight && el.clientHeight <= parseFloat(getComputedStyle(el).maxHeight)));
      await page.locator('#field-paths').fill('../escape');
      await page.getByRole('button', { name: language === 'en' ? 'Review preview' : 'Vorschau prüfen', exact: true }).click();
      await expect(page.locator('#field-paths')).toBeFocused();
      await expect(page.locator('#field-paths')).toHaveAttribute('aria-invalid', 'true');
      await expect(page.locator('#field-paths')).toHaveValue('../escape');
      await page.locator('#field-paths').fill('docs/file\ndocs');
      await page.getByRole('link', { name: language === 'en' ? 'Cancel' : 'Abbrechen', exact: true }).click();
      await expect(page.locator('[data-unsaved-dialog]')).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(page.locator('[data-unsaved-dialog]')).not.toBeVisible();
      await expect(page.locator('#field-paths')).toHaveValue('docs/file\ndocs');
      await page.getByRole('button', { name: language === 'en' ? 'Review preview' : 'Vorschau prüfen', exact: true }).click();
      await expect(page.getByRole('heading', { name: language === 'en' ? 'Restore preview' : 'Restorevorschau', exact: true })).toBeVisible();
      await expect(page.locator('input[name=paths]')).toHaveValue('docs');
      await expect(page.locator('input[name=id]')).toHaveValue(currentID);
      await audit(page);
      await page.setViewportSize({ width: 390, height: 844 });
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await page.screenshot({ path: path.join(output, `restore-preview-${language}-narrow.png`), fullPage: true });
      await context.addCookies([{ name: '__Host-urbackupos-theme', value: 'dark', url: fixture.url, secure: true, sameSite: 'Strict' }]);
      await page.getByRole('button', { name: language === 'en' ? 'Change selection' : 'Auswahl ändern', exact: true }).click();
      // The unsaved-input guard is registered by the deferred app.js. The
      // field assertions below pass as soon as the new document is parsed, so
      // without waiting for load the Cancel click can reach the link before
      // the guard exists and navigate away instead of opening the dialog.
      await page.waitForLoadState('load');
      await expect(page.locator('#field-paths')).toHaveValue('docs');
      await expect(page.locator('input[name=id]')).toHaveValue(currentID);
      await page.getByRole('link', { name: language === 'en' ? 'Cancel' : 'Abbrechen', exact: true }).click();
      await expect(page.locator('[data-unsaved-dialog]')).toBeVisible();
      await page.keyboard.press('Escape');
      await page.getByRole('button', { name: language === 'en' ? 'Review preview' : 'Vorschau prüfen', exact: true }).click();
      await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await audit(page);
      await page.screenshot({ path: path.join(output, `restore-preview-${language}-dark-narrow.png`), fullPage: true });
      await page.getByRole('button', { name: language === 'en' ? 'Create restore job' : 'Restoreauftrag anlegen', exact: true }).click();
      await page.waitForURL('**/admin/jobs/detail?id=' + currentID);
      await expect(page.getByRole('heading', { name: currentID, exact: true, level: 1 })).toBeVisible();
      await expect(page.getByRole('heading', { name: language === 'en' ? 'Selected paths' : 'Ausgewählte Pfade', exact: true })).toBeVisible();
      await expect(page.locator('.object-detail code')).toHaveText('docs');
      await expect(page.getByText('restore-volume', { exact: true })).toBeVisible();
      await audit(page);
      checks.push(`${language}: dark/light, scoped options, native select keyboard, textarea/invalid focus, unsaved Escape, canonical preview, edit preserves ID/paths, 390px, persisted create detail and axe`);
    }
    assert.deepEqual(foreign, []);
    fs.writeFileSync(path.join(output, 'restore-browser-result.json'), JSON.stringify({ browser: browser.version(), axe: axe.version, tlsVerification: 'enabled, synthetic CA', evidence: 'synthetic State/UI only', checks }, null, 2), { mode: 0o600 });
    console.log(JSON.stringify({ result: 'passed', checks: checks.length, browser: browser.version() }));
  } finally {
    for (const context of contexts) await context.close();
    await browser.close();
    fs.writeFileSync(manifest + '.stop', '', { mode: 0o600 });
  }
}
main().catch(error => { console.error(error.stack); process.exitCode = 1; });
