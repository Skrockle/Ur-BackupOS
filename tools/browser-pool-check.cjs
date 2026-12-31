// Development-only probe of creating a pool (TestBrowserPoolLiveFixture): the
// page follows the synthetic helper without a reload and ends with the pool.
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
    await page.goto(fixture.url + '/admin/storage/pool');
    for (let i = 0; i < 8; i++) await page.getByRole('checkbox', { name: 'FREE000' + i }).check();
    // The figures are dimmed while the server still counts.
    await expect(page.locator('#layout-summary')).toContainText('8 von 8');
    await expect(page.locator('[data-figures][aria-busy]')).toHaveCount(0);
    await look('choose', [1440, 360]);
    await page.getByRole('button', { name: 'Plan erstellen' }).click();
    await page.getByLabel(/Zur Bestätigung eintippen/).fill((await page.locator('label[for=create-confirm] code').textContent()).trim());
    await page.getByRole('button', { name: 'Datenträger formatieren und Pool anlegen' }).click();
    await page.waitForURL('**/admin/storage/pool');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Pool wird angelegt');
    await page.evaluate(() => { window.sameDocument = true; });
    await expect(page.locator('main form')).toHaveCount(0);
    await expect(page.locator('main meter')).toHaveAttribute('value', '1', { timeout: 30000 });
    await look('running', [1440, 768, 360]);
    const other = await context.newPage();
    await other.goto(fixture.url + '/admin/activity');
    await expect(other.locator('header .activity b')).toHaveText('1');
    await expect(other.locator('main .activities').first()).toContainText('Pool wird angelegt');
    await other.screenshot({ path: path.join(output, 'activity-pool-1440.png'), fullPage: true });
    await expect(page.locator('main meter')).toHaveAttribute('value', '7', { timeout: 60000 });
    await expect(page.getByRole('heading', { name: 'Pool ist bereit' })).toBeVisible({ timeout: 60000 });
    assert(await page.evaluate(() => window.sameDocument), 'the page was reloaded');
    await expect(page.locator('main .disks li')).toHaveCount(8);
    await expect(page.locator('main').getByRole('link', { name: /Rechner anbinden|Speicher ansehen/ })).toHaveCount(1);
    await look('done', [1440, 768, 360]);
    await other.bringToFront();
    await expect(other.locator('header .activity b')).toHaveText('0', { timeout: 40000 });
    await expect(other.locator('main .activities').last()).toContainText('Pool anlegen');
    await other.close();
    assert.deepEqual(problems, [], 'browser console');
    console.log('pool: chosen, created, followed without reload, ready; three widths, eight colour sets');
  } finally {
    await browser.close();
  }
}
main().catch(error => { console.error(error); process.exit(1); });
