// Development-only probe of the overview with a synthetic month of backups
// (TestBrowserNightsLiveFixture): widths, colours, keyboard and accessibility.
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
  const checks = [];
  try {
    const [certPath, keyPath] = fixture.certificates.admin;
    const context = await browser.newContext({ clientCertificates: [{ origin: fixture.url, certPath, keyPath }], viewport: { width: 1440, height: 1000 }, locale: 'de-DE', reducedMotion: 'reduce' });
    const page = await context.newPage();
    const problems = [];
    page.on('console', message => { if (message.type() === 'error') problems.push(message.text()); });
    page.on('pageerror', error => problems.push(String(error)));
    await page.goto(fixture.url + '/admin/login');
    await page.getByRole('button', { name: 'Verwaltung öffnen' }).click();
    await page.waitForURL('**/admin/overview');
    const accessibility = async name => {
      await page.evaluate(axe.source);
      const result = await page.evaluate(async () => window.axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] } }));
      assert.deepEqual(result.violations.map(v => v.id + ' ' + v.nodes.slice(0, 3).map(n => n.target.join(' ') + ' ' + (n.failureSummary || '')).join(' | ')), [], 'accessibility ' + name);
    };
    const noReserve = page.locator('.point[data-state=failed]', { hasText: 'Keine Reserve mehr, ein weiterer Ausfall stoppt den Speicher' });
    await expect(noReserve).toHaveCount(1);
    await expect(page.locator('.point-list li', { has: noReserve }).getByRole('link')).toHaveAttribute('href', '/admin/storage');
    const row = name => page.locator('.nights-row', { has: page.getByRole('link', { name, exact: true }) });
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(/^\d+ von 9 Rechnern sind gesichert$/);
    const failed = row('erp-buchhaltung').locator('.night:has([data-state=failed])');
    await expect(failed).toHaveCount(3);
    await expect(failed.last()).toHaveAttribute('aria-label', /erp-buchhaltung, .*: Fehlgeschlagen/);
    await expect(row('web-01').locator('.night:has([data-state=""])')).toHaveCount(30);
    await expect(row('file-01').locator('.night').last()).toHaveAttribute('aria-label', /Läuft/);
    checks.push('headline, failures, gaps and the running backup are named');

    for (const [width, nights] of [[1440, 30], [1200, 30], [1080, 21], [760, 21], [759, 10], [390, 10], [360, 10]]) {
      await page.setViewportSize({ width, height: 900 });
      assert.equal(await row('db-01').locator('.night:visible').count(), nights, 'nights at ' + width);
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'overflow at ' + width);
      const low = await page.evaluate(() => [...document.querySelectorAll('main a,main button,.stage a,.stage button:not(.info)')].filter(e => e.offsetParent && !e.closest('.point-list li>div') && e.getBoundingClientRect().height < 43.5).map(e => e.outerHTML.slice(0, 90)));
      assert.deepEqual(low, [], 'control height at ' + width);
      await page.screenshot({ path: path.join(output, 'nights-' + width + '.png'), fullPage: true });
    }
    checks.push('30, 21 and 10 nights from 1440 to 360 px without overflow, controls 44 px high');

    await page.setViewportSize({ width: 1440, height: 1000 });
    for (const theme of ['dark', 'light']) for (const palette of ['kobalt', 'tanne', 'pflaume', 'graphit']) {
      await page.evaluate(([t, p]) => { document.documentElement.dataset.theme = t; document.documentElement.dataset.palette = p; }, [theme, palette]);
      await accessibility(theme + ' ' + palette);
      await page.screenshot({ path: path.join(output, 'nights-' + theme + '-' + palette + '.png') });
    }
    checks.push('four colours in dark and light: no A/AA violations');

    await page.reload();
    assert.equal(await page.locator('.night[tabindex="0"]').count(), 1);
    await page.locator('.night[tabindex="0"]').focus();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowLeft');
    const focused = await page.locator(':focus').getAttribute('aria-label');
    await expect(page.locator('[data-night-text]')).toHaveText(focused);
    await failed.last().focus();
    await page.keyboard.press('Enter');
    await page.waitForURL('**/admin/jobs/detail?id=erp-buchhaltung-00');
    await page.goBack();
    await row('web-01').locator('.night').last().click();
    await page.waitForURL('**/admin/sources/detail?id=web-01');
    checks.push('arrow keys, one tab stop, readout; a cell opens its job or its computer');

    const steady = async (url, name) => {
      await page.goto(fixture.url + url);
      for (const width of [1440, 1080, 760, 759, 390, 360]) {
        await page.setViewportSize({ width, height: 900 });
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), name + ' overflow at ' + width);
        const low = await page.evaluate(() => [...document.querySelectorAll('main button:not(.info),main .button,main .list-tabs a,.stage a,.stage button:not(.info)')].filter(e => e.offsetParent && e.getBoundingClientRect().height < 43.5).map(e => e.outerHTML.slice(0, 90)));
        assert.deepEqual(low, [], name + ' control height at ' + width);
        if ([1440, 760, 360].includes(width)) await page.screenshot({ path: path.join(output, name + '-' + width + '.png'), fullPage: true });
      }
      await page.setViewportSize({ width: 1440, height: 1000 });
      for (const theme of ['dark', 'light']) for (const palette of ['kobalt', 'tanne', 'pflaume', 'graphit']) {
        await page.evaluate(([t, p]) => { document.documentElement.dataset.theme = t; document.documentElement.dataset.palette = p; }, [theme, palette]);
        await accessibility(name + ' ' + theme + ' ' + palette);
        if (theme === 'light' && palette === 'tanne') await page.screenshot({ path: path.join(output, name + '-light-tanne.png'), fullPage: true });
      }
    };
    await steady('/admin/sources', 'machines');
    await page.getByRole('link', { name: /^Handlungsbedarf/ }).click();
    await expect(page.locator('[data-machine]')).toHaveCount(3);
    await page.getByRole('link', { name: 'Letztes Backup' }).click();
    await expect(page.locator('th[aria-sort=ascending]')).toHaveText(/Letztes Backup/);
    await expect(page.locator('[data-machine]')).toHaveCount(3);
    await expect(page.locator('[data-machine]').first()).toHaveAttribute('data-machine', 'web-01');
    await page.locator('[data-machine=erp-buchhaltung] a').click();
    await expect(page.getByRole('heading', { level: 1, name: 'erp-buchhaltung' })).toBeVisible();
    await steady('/admin/sources/detail?id=erp-buchhaltung', 'machine');
    await page.locator('.night').nth(20).click();
    await expect(page.locator('.night[aria-current=true]')).toHaveCount(1);
    await expect(page.locator('main .job-state').first()).toHaveText('Abgeschlossen');
    await page.getByRole('link', { name: /^Verlauf/ }).click();
    await expect(page.locator('tbody tr')).toHaveCount(25);
    await page.getByRole('link', { name: 'Nächste Seite' }).click();
    await expect(page.locator('tbody tr')).toHaveCount(3);
    await steady('/admin/sources/detail?id=web-01', 'machine-empty');
    // Pages follow by themselves: the answer to their own question replaces what
    // differs, but not what somebody uses.
    await page.setViewportSize({ width: 1440, height: 900 });
    let change = text => text;
    const live = request => request.headers()['x-ubos-live'] === '1';
    await page.route('**/admin/**', async route => {
      if (!live(route.request())) return route.continue();
      const answer = await route.fetch();
      return route.fulfill({ response: answer, body: change(await answer.text()) });
    });
    const follows = async (url, from, to) => {
      change = text => text;
      await page.goto(fixture.url + url);
      await expect(page.locator('main')).not.toContainText(to);
      change = text => text.replaceAll(from, to);
      await expect(page.locator('main')).toContainText(to, { timeout: 15000 });
    };
    await follows('/admin/overview', 'Handlungsbedarf', 'Bedarf neu');
    await page.locator('.night[tabindex="0"]').focus();
    await page.keyboard.press('ArrowLeft');
    await expect(page.locator('[data-night-text]')).not.toBeEmpty();
    await page.unroute('**/admin/**');
    await page.goto(fixture.url + '/admin/sources');
    await page.locator('#q').fill('db');
    const asked = page.waitForResponse(answer => live(answer.request()), { timeout: 35000 });
    await asked;
    await page.waitForTimeout(200);
    await expect(page.locator('#q')).toHaveValue('db');
    await expect(page.locator('#q')).toBeFocused();
    checks.push('pages follow by themselves and leave what is in use');
    await steady('/admin/activity', 'activity');
    await expect(page.locator('.activities').first().locator('li')).toHaveCount(1);
    await expect(page.locator('header .activity b')).toHaveText('1');
    await steady('/admin/restores/new', 'restore-missing');
    await expect(page.locator('main')).toContainText('Entsteht beim Einrichten eines Rechners');
    await expect(page.locator('main form')).toHaveCount(0);
    checks.push('computers: filter, sort, detail, night selection, history, 360 to 1440 px, four colours');

    await steady('/admin/storage', 'storage');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('11,9 TB von 24,0 TB frei');
    await expect(page.locator('.bay a')).toHaveCount(8);
    await expect(noReserve).toHaveCount(1);
    await expect(page.locator('main')).toContainText('LAB0002, nicht gefunden');
    await expect(page.locator('main')).toContainText('LAB0006, angeschlossen, aber nicht geöffnet');
    await page.locator('.bay a').nth(2).click();
    await expect(page.locator('tr:target')).toContainText('Fehlend');
    await expect(page.getByRole('region', { name: 'Plattenersatz' })).toContainText('slot 3 offline');
    await expect(page.locator('main form')).toHaveCount(0);
    await steady('/admin/storage/pool', 'pool');
    await page.goto(fixture.url + '/admin/storage/pool');
    for (let i = 0; i < 8; i++) await page.getByRole('checkbox', { name: 'FREE000' + i }).check();
    await page.getByRole('button', { name: 'Plan erstellen' }).click();
    await expect(page.getByRole('region', { name: 'Plan', exact: true }).first()).toContainText('FREE0007');
    await expect(page.getByRole('button', { name: 'Datenträger formatieren und Pool anlegen' })).toBeVisible();
    await expect(page.getByLabel(/Zur Bestätigung eintippen/)).toHaveValue('');
    for (const width of [1440, 760, 360]) {
      await page.setViewportSize({ width, height: 900 });
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'pool plan overflow at ' + width);
      await page.screenshot({ path: path.join(output, 'pool-plan-' + width + '.png'), fullPage: true });
    }
    await accessibility('pool plan');
    await page.setViewportSize({ width: 1440, height: 1000 });
    checks.push('storage: disks as columns, table with sums, usage, replacement, 360 to 1440 px, four colours');

    await page.goto(fixture.url + '/admin/overview');
    const search = page.getByRole('combobox', { name: 'Rechner und Seiten suchen' });
    const hits = page.getByRole('option');
    await page.keyboard.press('Control+k');
    await expect(search).toBeFocused();
    await expect(hits).toHaveCount(12);
    await search.fill('erp');
    await expect(hits).toHaveCount(1);
    await accessibility('search');
    await page.screenshot({ path: path.join(output, 'search-1440.png') });
    await search.fill('zzz');
    await expect(page.getByText('Nichts gefunden')).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(search).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(search).not.toBeVisible();
    await page.keyboard.press('Control+k');
    await expect(search).toHaveValue('');
    await search.fill('system');
    await page.keyboard.press('ArrowDown');
    await expect(hits.nth(1)).toHaveAttribute('aria-selected', 'true');
    await search.fill('firewall');
    await page.keyboard.press('Enter');
    await page.waitForURL('**/admin/setup/firewall');
    for (const width of [1080, 390, 360]) {
      await page.setViewportSize({ width, height: 800 });
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'search overflow at ' + width);
      await page.getByRole('button', { name: 'Rechner und Seiten suchen', exact: true }).click();
      await search.fill('db');
      await page.screenshot({ path: path.join(output, 'search-' + width + '.png') });
      const box = await hits.first().boundingBox();
      assert(box.height >= 43.5 && box.x >= 0 && box.x + box.width <= width, 'hit size at ' + width);
      if (width > 360) await page.keyboard.press('Escape');
    }
    await hits.first().click();
    await page.waitForURL('**/admin/sources/detail?id=db-01');
    await page.setViewportSize({ width: 1440, height: 1000 });
    checks.push('search: Ctrl+K, filter, arrow keys, Enter, Escape, click, 360 to 1440 px');
    assert.deepEqual(problems, []);
    console.log(JSON.stringify({ result: 'passed', checks: checks.length, browser: browser.version() }));
  } finally {
    await browser.close();
  }
}
main().catch(error => { console.error(error); process.exit(1); });
