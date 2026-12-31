// Development-only probe of signing in (TestBrowserLoginLiveFixture): password,
// then the code, the way back after the session ended by itself, the setting.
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
    // The console asks for no certificate. One for an unused address makes
    // Playwright verify the server against the synthetic CA.
    const [certPath, keyPath] = fixture.certificates.admin;
    const context = await browser.newContext({ clientCertificates: [{ origin: 'https://unused.invalid', certPath, keyPath }], viewport: { width: 1440, height: 900 }, locale: 'de-DE', reducedMotion: 'reduce' });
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
    const password = async () => {
      await page.getByLabel('Benutzername').fill('chef');
      await page.getByLabel('Passwort', { exact: true }).fill('ein eigenes passwort');
      await page.getByRole('button', { name: 'Verwaltung öffnen' }).click();
      await page.waitForURL('**/admin/login/code');
    };
    const code = page.getByLabel('Code aus der Authenticator-App');
    const codes = () => JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
    const enter = page.getByRole('button', { name: 'Anmelden' });
    await page.goto(fixture.url + '/admin/jobs?q=alpha');
    await page.waitForURL('**/admin/login?next=*');
    await expect(code).toHaveCount(0);
    await expect(page.getByText('Sitzung beendet')).toHaveCount(0);
    await look('password', [1440, 360]);
    await password();
    await expect(code).toBeFocused();
    await expect(page.locator('nav.areas')).toHaveCount(0);
    await look('code', [1440, 360]);
    await code.fill('000000');
    await enter.click();
    await expect(page.getByRole('alert')).toContainText('Code abgelehnt');
    await code.fill(codes().code);
    await enter.click();
    await page.waitForURL('**/admin/jobs?q=alpha');

    await page.goto(fixture.url + '/admin/users');
    const form = page.locator('.session-limit');
    const limit = form.getByLabel('Nach Inaktivität'), own = form.getByLabel('Minuten', { exact: true }), save = form.getByRole('button', { name: 'Speichern' });
    await expect(limit).toHaveValue('30');
    await expect(own).toBeHidden();
    await limit.selectOption('Eigene Zahl');
    await own.fill('45');
    await look('setting', [1440, 360]);
    await save.click();
    await expect(page.locator('#session-own')).toHaveJSProperty('defaultValue', '45');
    await limit.selectOption('Aus');
    await save.click();
    await expect(form.locator('option[selected]')).toHaveText('Aus');

    // The session ends by itself: the open page leads to the sign-in and back.
    await page.goto(fixture.url + '/admin/activity');
    fs.writeFileSync(manifestPath + '.expire', '');
    await page.waitForURL('**/admin/login?next=%2Fadmin%2Factivity', { timeout: 40000 });
    await expect(page.getByText('Sitzung beendet')).toBeVisible();
    await look('ended', [1440, 360]);
    fs.writeFileSync(manifestPath + '.renew', '');
    while (fs.existsSync(manifestPath + '.renew')) await page.waitForTimeout(100);
    await password();
    await code.fill(codes().later);
    await enter.click();
    await page.waitForURL('**/admin/activity');
    assert.deepEqual(problems.filter(p => !/401/.test(p)), [], 'console');
    console.log('login: password, code, way back, setting, ended by itself; two widths, eight colour sets');
  } finally { await browser.close(); }
}
main().catch(error => { console.error(error); process.exit(1); });
