// Development-only probe of what a page says after a form was sent
// (TestBrowserFeedbackLiveFixture): it follows the synthetic helper without a
// reload and ends with the result, good or bad.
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
    const same = async () => assert(await page.evaluate(() => window.sameDocument), 'the page was reloaded');
    const mark = () => page.evaluate(() => { window.sameDocument = true; });
    const state = page.locator('main [data-live=fw-state]');
    const apply = page.getByRole('button', { name: 'Übernehmen' });
    await page.goto(fixture.url + '/admin/setup/firewall');
    await page.locator('input[name=web][value=networks]').check();
    await page.locator('#fw-web').fill('127.0.0.0/8');
    await page.locator('input[name=agents][value=all]').check();
    await apply.click();
    await page.waitForURL('**/admin/setup/firewall');
    await expect(state).toContainText('Wird übernommen');
    await mark();
    await expect(page.locator('#fw-web')).toHaveValue('127.0.0.0/8');
    await look('working', [1440, 360]);
    await expect(state).toContainText('Übernommen:', { timeout: 30000 });
    await expect(state).toContainText('Eingeschränkt');
    await expect(page.locator('[data-live-say]')).toHaveText('Eingeschränkt');
    await same();
    await look('applied', [1440, 768, 360]);
    await page.locator('#fw-web').fill('127.0.0.0/8\n10.0.0.0/8');
    await apply.click();
    await page.waitForURL('**/admin/setup/firewall');
    await expect(state).toContainText('Wird übernommen');
    await mark();
    await expect(state.getByRole('alert')).toContainText('nicht übernommen', { timeout: 30000 });
    await expect(page.locator('#fw-web')).toHaveValue('10.0.0.0/8\n127.0.0.0/8');
    await same();
    await look('refused', [1440, 360]);
    await page.goto(fixture.url + '/admin/system/config');
    await page.getByRole('button', { name: 'Sicherung erstellen' }).click();
    await page.waitForURL('**/admin/system/config');
    await expect(page.locator('main [data-live=config-file]')).toContainText('Die Sicherung wird erstellt.');
    await mark();
    await expect(page.locator('main [data-live=message]').getByRole('alert')).toContainText('unvollständig', { timeout: 30000 });
    await expect(page.getByRole('button', { name: 'Sicherung erstellen' })).toBeVisible();
    await same();
    await look('failed', [1440, 768, 360]);
    assert.deepEqual(problems, [], 'browser console');
    console.log('feedback: applied, refused and failed results arrive without reload; three widths, eight colour sets');
  } finally {
    await browser.close();
  }
}
main().catch(error => { console.error(error); process.exit(1); });
