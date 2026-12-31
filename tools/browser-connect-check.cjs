// Development-only probe of connecting a computer (TestBrowserConnectLiveFixture):
// the page creates one command, follows the computer without a reload and ends
// with its page. The computer is played by this script, its storage is synthetic.
const fs = require('node:fs');
const https = require('node:https');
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
    const context = await browser.newContext({ clientCertificates: [{ origin: 'https://unused.invalid', certPath, keyPath }], viewport: { width: 1440, height: 900 }, locale: 'de-DE', reducedMotion: 'reduce', permissions: ['clipboard-read', 'clipboard-write'] });
    const page = await context.newPage();
    const problems = [];
    page.on('console', message => { if (message.type() === 'error' && !message.text().includes('status of 422')) problems.push(message.text()); });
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
    const ask = (code, request) => new Promise((resolve, reject) => {
      const call = https.request(fixture.url + '/pair/computer', { method: 'POST', headers: { Authorization: 'Bearer ' + code, 'Content-Type': 'application/json' } }, answer => {
        let text = '';
        answer.on('data', part => { text += part; });
        answer.on('end', () => resolve(JSON.parse(text)));
      });
      call.on('error', reject);
      call.end(JSON.stringify({ format: 1, request }));
    });
    const codeOf = text => /^code=([a-z2-7]{26})$/m.exec(text)[1];
    await page.goto(fixture.url + '/admin/login');
    await page.getByLabel('Benutzername').fill('admin');
    await page.getByLabel('Passwort', { exact: true }).fill('s3cret-test');
    await page.getByRole('button', { name: 'Verwaltung öffnen' }).click();
    await page.waitForURL('**/admin/overview');
    // Every way leads to the one page.
    await page.goto(fixture.url + '/admin/sources');
    await page.locator('header').getByRole('link', { name: 'Rechner anbinden' }).first().click();
    await page.waitForURL('**/admin/agents/setup');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Rechner anbinden');
    await expect(page.getByLabel('Agentenzertifikat (PEM)')).toBeHidden();
    await expect(page.getByLabel('Anfragedatei', { exact: true })).toBeHidden();
    await look('form', [1440, 768, 360]);
    // Half of the free space is offered, and the free space stands next to it.
    await expect(page.getByLabel('Speicherlimit', { exact: true })).toHaveValue('5');
    await expect(page.getByLabel('Einheit')).toHaveValue('TB');
    await expect(page.getByText('Frei im Speicherpool: 10,9 TB')).toBeVisible();
    // A wrong field keeps what was typed.
    await page.getByLabel('Name des Rechners').fill('laptop');
    await page.getByLabel('Zu sicherndes Verzeichnis').fill('/home/data');
    await page.getByLabel('Speicherlimit', { exact: true }).fill('');
    await page.getByRole('button', { name: 'Befehl erzeugen' }).click();
    await expect(page.locator('[aria-invalid=true]')).toHaveAttribute('name', 'quota');
    await page.getByLabel('Speicherlimit', { exact: true }).fill('20');
    await page.getByRole('button', { name: 'Befehl erzeugen' }).click();
    await expect(page.getByText('Das Limit liegt über dem freien Platz')).toBeVisible();
    await expect(page.getByLabel('Speicherlimit', { exact: true })).toHaveValue('20');
    await look('limit', [1440, 768, 360]);
    await page.getByRole('button', { name: 'Befehl erzeugen' }).click();
    const command = page.getByLabel('Im Terminal des Rechners einfügen');
    const card = page.locator('section[data-computer=laptop]');
    await expect(command).toBeVisible();
    await expect(card).toContainText('Wartet auf den Rechner');
    await page.evaluate(() => { window.sameDocument = true; });
    await page.getByRole('button', { name: 'Kopieren' }).click();
    await expect(page.getByRole('button', { name: 'Kopiert' })).toBeVisible();
    assert.equal(await page.evaluate(() => navigator.clipboard.readText()), await command.inputValue());
    await look('command', [1440, 768, 360]);
    fs.writeFileSync(path.join(output, 'command.sh'), await command.inputValue());
    // Too late: the page says so and gives a new command for the same values.
    fs.writeFileSync(manifestPath + '.expire', '');
    await expect(card).toContainText('Befehl abgelaufen', { timeout: 15000 });
    await expect(command).toHaveCount(0);
    await look('expired', [1440, 360]);
    await card.getByRole('button', { name: 'Neuen Befehl erzeugen' }).click();
    await expect(command).toBeVisible();
    await page.evaluate(() => { window.sameDocument = true; });
    const code = codeOf(await command.inputValue());
    const other = await context.newPage();
    await other.goto(fixture.url + '/admin/activity');
    await expect(other.locator('main')).toContainText('Wartet auf den Rechner');
    // Half a form for the next computer stays while the page moves on.
    await page.bringToFront();
    await page.getByLabel('Name des Rechners').fill('naechst');
    assert.equal((await ask(code, '')).source_path, '/home/data');
    assert.equal((await ask(code, fixture.request)).state, 'working');
    await expect(card.getByRole('button', { name: 'Rettungsbündel herunterladen' })).toBeVisible({ timeout: 20000 });
    await expect(command).toHaveCount(0);
    await expect(card).toContainText('127.0.0.1');
    await expect(page.getByLabel('Name des Rechners')).toHaveValue('naechst');
    assert.equal((await ask(code, fixture.request)).state, 'rescue');
    await look('rescue', [1440, 768, 360]);
    const [download] = await Promise.all([page.waitForEvent('download'), card.getByRole('button', { name: 'Rettungsbündel herunterladen' }).click()]);
    assert.equal(download.suggestedFilename(), 'laptop-rescue.age');
    await expect(card).toContainText('Rechner verbindet sich', { timeout: 15000 });
    const ready = await ask(code, fixture.request);
    assert.equal(ready.state, 'ready');
    assert.equal(ready.setup.agent_id, 'agent-laptop');
    fs.writeFileSync(manifestPath + '.enroll', '');
    await expect(card.getByRole('link', { name: 'Rechner öffnen' })).toBeVisible({ timeout: 20000 });
    assert.equal((await ask(code, fixture.request)).state, 'connected');
    assert(await page.evaluate(() => window.sameDocument), 'the page was reloaded');
    await expect(page.getByRole('heading', { name: 'Angebundene Rechner' })).toBeVisible();
    await look('connected', [1440, 768, 360]);
    // The collapsed parts.
    for (const name of ['Ohne direkte Verbindung', 'Erweitert']) await page.locator('summary', { hasText: name }).click();
    await expect(page.getByLabel('Anfragedatei', { exact: true })).toBeVisible();
    await expect(page.getByLabel('Agentenzertifikat (PEM)')).toBeVisible();
    await look('expert', [1440, 768, 360]);
    await card.getByRole('link', { name: 'Rechner öffnen' }).click();
    await page.waitForURL('**/admin/sources/detail?id=laptop');
    // Signed out, and nothing typed: the choices without a preset count for
    // nothing, and the page leads to the sign-in.
    await page.goto(fixture.url + '/admin/agents/setup');
    assert(await page.locator('main select').evaluateAll(all => all.some(one => ![...one.options].some(option => option.defaultSelected))), 'no choice without a preset');
    await context.clearCookies();
    await page.waitForURL('**/admin/login', { timeout: 45000 });
    problems.splice(0, problems.length, ...problems.filter(text => !/status of 401/.test(text)));
    assert.deepEqual(problems, [], 'browser console');
    console.log('connect: one page, command, expiry, computer followed without reload, connected; three widths, eight colour sets');
  } finally {
    await browser.close();
  }
}
main().catch(error => { console.error(error); process.exit(1); });
