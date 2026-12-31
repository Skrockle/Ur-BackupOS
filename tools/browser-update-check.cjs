// Development-only probe of an update (TestBrowserUpdateLiveFixture): search,
// download, stop, check, prepare and restart are followed without a reload.
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');
const axe = require(process.env.URBACKUPOS_AXE || 'axe-core');

async function main() {
  const [, , manifestPath, output] = process.argv;
  assert(path.isAbsolute(manifestPath) && path.isAbsolute(output));
  const fixture = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
  assert.equal(process.env.NODE_EXTRA_CA_CERTS, fixture.ca, 'explicit synthetic CA trust required');
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const browser = await chromium.launch({ headless: true });
  try {
    const [certPath, keyPath] = fixture.certificates.admin;
    const context = await browser.newContext({ clientCertificates: [{ origin: fixture.url, certPath, keyPath }], viewport: { width: 1440, height: 900 }, locale: 'de-DE', reducedMotion: 'reduce' });
    const page = await context.newPage();
    const problems = [];
    page.on('console', message => { if (message.type() === 'error') problems.push(message.text()); });
    page.on('pageerror', error => problems.push(String(error)));
    const look = async (name, widths) => {
      await page.evaluate(axe.source);
      for (const width of widths) for (const theme of ['light', 'dark']) for (const palette of ['kobalt', 'tanne', 'pflaume', 'graphit']) {
        await page.setViewportSize({ width, height: 900 });
        await page.evaluate(([t, p]) => { document.documentElement.dataset.theme = t; document.documentElement.dataset.palette = p; }, [theme, palette]);
        const found = await page.evaluate(async () => ({
          axe: (await window.axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] } })).violations.map(v => v.id + ' ' + v.nodes[0].target),
          over: document.documentElement.scrollWidth - innerWidth,
          low: [...document.querySelectorAll('main a.button,main button:not(.info),main summary,main input:not([type=hidden])')].filter(e => { const r = (e.closest('label') || e).getBoundingClientRect(); return r.height && r.height < 43.5; }).map(e => e.outerHTML.slice(0, 90)),
        }));
        assert.deepEqual(found, { axe: [], over: 0, low: [] }, [name, width, theme, palette].join(' '));
        if (palette === 'kobalt') await page.screenshot({ path: path.join(output, name + '-' + width + '-' + theme + '.png'), fullPage: true });
      }
      await page.setViewportSize({ width: 1440, height: 900 });
    };
    await page.goto(fixture.url + '/admin/login');
    await page.getByRole('button', { name: 'Verwaltung öffnen' }).click();
    await page.waitForURL('**/admin/overview');
    const button = name => page.locator('main').getByRole('button', { name, exact: true });
    await page.goto(fixture.url + '/admin/system/updates');
    // The channel: a change that waits for its answer, and a choice that the
    // page keeps while its state goes on.
    await expect(button('Einstellung speichern')).toHaveCount(0);
    await page.getByLabel('Dev', { exact: true }).check();
    await button('Kanal speichern').click();
    await page.waitForLoadState();
    const channel = page.locator('main [data-live="update-channel"]');
    await expect(channel).toContainText('Der Kanal wird gewechselt.');
    await page.evaluate(() => { window.sameDocument = true; });
    await page.getByLabel('Neue Dev-Stände von selbst einspielen').check();
    await expect(channel).toContainText(/Aktueller Kanal\s*Dev/, { timeout: 20000 });
    await expect(channel).not.toContainText('Der Kanal wird gewechselt.');
    await expect(page.getByLabel('Neue Dev-Stände von selbst einspielen')).toBeChecked();
    assert(await page.evaluate(() => window.sameDocument), 'the page was reloaded for the channel');
    await look('channel', [1440, 360]);
    await page.getByLabel('Stable', { exact: true }).check();
    await button('Kanal speichern').click();
    await page.waitForLoadState();
    await expect(channel).toContainText(/Aktueller Kanal\s*Stable/, { timeout: 20000 });
    await page.reload();
    await button('Jetzt suchen').click();
    await expect(page.locator('main [aria-current=step]')).toHaveText(/Die Suche läuft/);
    await expect(button('Jetzt suchen')).toHaveCount(0);
    await page.evaluate(() => { window.sameDocument = true; });
    await page.screenshot({ path: path.join(output, 'search-1440-light.png'), fullPage: true });
    await page.getByLabel('Adresse').fill('https://example.org/halb');
    await expect(page.locator('main .transfer')).toContainText('Wird von selbst heruntergeladen', { timeout: 20000 });
    await button('Abbrechen').click();
    await page.waitForLoadState();
    await expect(page.locator('main')).toContainText('Das Herunterladen ist angehalten.', { timeout: 10000 });
    await expect(page.locator('main')).toContainText('Kleines Paket, 600 B');
    await look('stopped', [1440, 360]);
    await button('Weiter herunterladen').click();
    await page.evaluate(() => { window.sameDocument = true; });
    await page.getByLabel('Adresse').fill('https://example.org/halb');
    await expect(page.locator('main .transfer')).toContainText(/[1-9][0-9] %/, { timeout: 20000 });
    await page.screenshot({ path: path.join(output, 'download-1440-light.png'), fullPage: true });
    const other = await context.newPage();
    await other.goto(fixture.url + '/admin/activity');
    await expect(other.locator('main .activities').first()).toContainText(/Update herunterladen 1\.0\.2.*[0-9]+ %/);
    await other.screenshot({ path: path.join(output, 'activity-download-1440.png'), fullPage: true });
    await other.close();
    await expect(page.locator('main [aria-current=step]')).toContainText('Paket und Signatur prüfen', { timeout: 30000 });
    await expect(button('Vorbereiten')).toBeVisible({ timeout: 20000 });
    assert(await page.evaluate(() => window.sameDocument), 'the page was reloaded');
    await button('Vorbereiten').click();
    await expect(page.locator('main [aria-current=step]')).toContainText('Neue Version vorbereiten');
    await look('prepare', [1440, 360]);
    await expect(button('Jetzt starten')).toBeVisible({ timeout: 20000 });
    await button('Jetzt starten').click();
    await expect(page.locator('main [aria-current=step]')).toContainText('Neu starten und prüfen', { timeout: 20000 });
    await context.setOffline(true);
    await expect(page.getByText('Keine Antwort von der Appliance')).toBeVisible({ timeout: 20000 });
    await page.screenshot({ path: path.join(output, 'restart-1440-light.png'), fullPage: true });
    await context.clearCookies();
    problems.length = 0;
    await context.setOffline(false);
    await page.waitForURL('**/admin/login*', { timeout: 20000 });
    problems.length = 0;
    assert.deepEqual(problems, [], 'browser console');
    console.log('update: channel, search, automatic download, stop, go on, check, prepare, restart, sign in again; eight colour sets');
  } finally {
    await browser.close();
  }
}
main().catch(error => { console.error(error); process.exit(1); });
