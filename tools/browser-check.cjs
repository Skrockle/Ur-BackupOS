// Development-only integration probe. Never use real certificates or data.
// Start TestBrowserLiveFixture explicitly and trust ONLY its public test CA in
// this Node process using NODE_EXTRA_CA_CERTS. TLS verification stays enabled.
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');
const axe = require(process.env.URBACKUPOS_AXE || 'axe-core');

async function main() {
  const manifestPath = process.argv[2];
  const output = process.argv[3];
  assert(path.isAbsolute(manifestPath) && path.isAbsolute(output));
  const fixture = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
  assert.equal(process.env.NODE_EXTRA_CA_CERTS, fixture.ca, 'explicit synthetic CA trust required');
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const browser = await chromium.launch({ headless: true });
  const checks = [];
  const foreign = [];
  const contexts = [];
  const make = async (name, locale = 'de-DE') => {
    const pair = fixture.certificates[name];
    const context = await browser.newContext({
      clientCertificates: [{ origin: fixture.url, certPath: pair[0], keyPath: pair[1] }],
      viewport: { width: 1440, height: 1000 }, locale, reducedMotion: 'reduce'
    });
    contexts.push(context);
    context.setDefaultTimeout(10000);
    context.setDefaultNavigationTimeout(10000);
    const page = await context.newPage();
    page.on('request', request => {
      if (new URL(request.url()).origin !== fixture.url) foreign.push('unexpected external request');
    });
    await page.goto(fixture.url + '/admin/login');
    assert(await page.getByRole('heading', { name: locale.startsWith('en') ? 'Open administration' : 'Verwaltung öffnen', exact: true }).isVisible(), 'mTLS login page unavailable');
    await page.getByRole('button', { name: locale.startsWith('en') ? 'Open administration' : 'Verwaltung öffnen' }).focus();
    const loginReply = page.waitForResponse(res => res.request().method() === 'POST' && new URL(res.url()).pathname === '/admin/login');
    await page.keyboard.press('Enter');
    const login = await loginReply;
    assert.equal(login.status(), 303, 'login status ' + login.status() + ', Origin=' + login.request().headers().origin);
    await page.waitForURL('**/admin/overview');
    return { page, context };
  };
  const accessibility = async (page, name) => {
    await page.evaluate(axe.source);
    const result = await page.evaluate(async () => window.axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] } }));
    const failures = result.violations.map(v => ({ id: v.id, impact: v.impact, count: v.nodes.length }));
    assert.deepEqual(failures, [], 'accessibility ' + name + ': ' + JSON.stringify(failures));
    checks.push('axe ' + name + ': no A/AA violations');
  };
  try {
    const { page, context } = await make('admin');
    assert(await page.getByText('Keine Backupfreigabe', { exact: true }).isVisible());
    const response = await page.goto(fixture.url + '/admin/overview');
    assert.equal(response.headers()['cache-control'], 'no-store');
    assert(response.headers()['content-security-policy'].includes("frame-ancestors 'none'"));
    assert.equal(response.headers()['referrer-policy'], 'strict-origin');
    await page.keyboard.press('Tab');
    assert.equal(await page.locator(':focus').textContent(), 'Zum Inhalt');
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).backgroundColor), 'rgb(13, 24, 34)');
    await accessibility(page, 'overview desktop');
    await page.getByRole('heading', { name: 'Betriebsübersicht', exact: true }).click();
    await page.screenshot({ path: path.join(output, 'overview-desktop.png'), fullPage: true });
    checks.push('keyboard login and skip link; security headers; runtime colors');

    await page.getByRole('button', { name: 'English', exact: true }).click();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.getByRole('heading', { name: 'Operations overview', exact: true })).toBeVisible();
    await accessibility(page, 'English dark overview');
    await page.screenshot({ path: path.join(output, 'overview-english-dark.png'), fullPage: true });
    for (const route of ['jobs', 'vault', 'identities', 'audit', 'identity-audit']) {
      await page.goto(fixture.url + '/admin/' + route);
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');
      assert(!(await page.locator('main').textContent()).includes('Zurücksetzen'));
      await accessibility(page, 'English dark ' + route);
    }
    await page.goto(fixture.url + '/admin/identities/revoke?id=auditor');
    await expect(page.getByRole('button', { name: 'Permanently revoke' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Cancel', exact: true })).toBeFocused();
    await page.locator('#confirmation').fill('incorrect');
    await page.getByRole('button', { name: 'Permanently revoke' }).click();
    await expect(page.getByRole('alert')).toContainText('must match the identity ID exactly');
    await accessibility(page, 'English dark confirmation error');
    await page.getByRole('link', { name: 'Cancel', exact: true }).click();
    await page.goto(fixture.url + '/admin/jobs?q=alpha&page=2');
    await page.getByRole('button', { name: 'Light', exact: true }).click();
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).backgroundColor), 'rgb(244, 247, 250)');
    await page.reload();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    assert.equal(new URL(page.url()).searchParams.get('page'), '2');
    await accessibility(page, 'English light jobs');
    await page.goto(fixture.url + '/admin/overview');
    await accessibility(page, 'English light overview');
    await page.screenshot({ path: path.join(output, 'overview-english-light.png'), fullPage: true });
    await page.getByRole('button', { name: 'System', exact: true }).click();
    await page.emulateMedia({ colorScheme: 'light' });
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).backgroundColor), 'rgb(244, 247, 250)');
    await page.emulateMedia({ colorScheme: 'dark' });
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).backgroundColor), 'rgb(13, 24, 34)');
    await page.getByRole('button', { name: 'Dark', exact: true }).click();
    await page.setViewportSize({ width: 390, height: 844 });
    await accessibility(page, 'English dark narrow');
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await page.setViewportSize({ width: 1440, height: 1000 });
    await page.getByRole('button', { name: 'Deutsch', exact: true }).click();
    await expect(page.locator('html')).toHaveAttribute('lang', 'de');
    checks.push('German/English shared routes and validation; dark/light/system preference persistence; narrow English and contrast');

    await page.getByRole('link', { name: 'Aufträge', exact: true }).click();
    await page.locator('#q').fill('alpha');
    await page.getByRole('button', { name: 'Suchen', exact: true }).click();
    assert.equal(new URL(page.url()).searchParams.get('q'), 'alpha');
    await expect(page.locator('tbody tr')).toHaveCount(25);
    await page.getByRole('link', { name: 'Nächste Seite' }).click();
    await expect(page.locator('tbody tr')).toHaveCount(2);
    assert.equal(new URL(page.url()).searchParams.get('page'), '2');
    await page.locator('#q').fill('missing');
    await page.getByRole('button', { name: 'Suchen', exact: true }).click();
    assert(await page.getByRole('heading', { name: 'Keine passenden Einträge' }).isVisible());
    await accessibility(page, 'empty filtered jobs');
    await page.getByRole('button', { name: 'Zurücksetzen', exact: true }).click();
    await expect(page.locator('tbody tr')).toHaveCount(25);
    await page.goBack();
    assert.equal(new URL(page.url()).searchParams.get('q'), 'missing');
    checks.push('25-row pagination, search, no results, reset and browser Back');

    const operator = await make('operator');
    assert.equal(await operator.page.locator('[data-queued]').getAttribute('data-queued'), '27');
    assert.equal(await operator.page.locator('[data-energy]').count(), 0);
    await operator.page.goto(fixture.url + '/admin/jobs');
    await expect(operator.page.locator('tbody tr')).toHaveCount(25);
    await operator.page.goto(fixture.url + '/admin/jobs?q=hidden');
    assert(await operator.page.getByRole('heading', { name: 'Keine passenden Einträge' }).isVisible());
    assert(!(await operator.page.locator('main').textContent()).includes('>hidden<'));
    const denied = await operator.page.goto(fixture.url + '/admin/identities');
    assert.equal(denied.status(), 403);
    await accessibility(operator.page, 'permission error');
    await operator.page.goto(fixture.url + '/admin/vault');
    assert(await operator.page.getByRole('heading', { name: 'Noch keine sichtbaren Einträge' }).isVisible());
    checks.push('operator scope isolation, direct 403, empty metadata');

    const englishOperator = await make('operator', 'en-US');
    await expect(englishOperator.page.locator('html')).toHaveAttribute('lang', 'en');
    const englishDenied = await englishOperator.page.goto(fixture.url + '/admin/identities');
    assert.equal(englishDenied.status(), 403);
    await expect(englishOperator.page.getByRole('alert')).toContainText('requires administrator privileges');
    await englishOperator.page.getByRole('button', { name: 'Light', exact: true }).click();
    await accessibility(englishOperator.page, 'English light permission error');
    await englishOperator.page.goto(fixture.url + '/admin/overview');
    await englishOperator.page.setViewportSize({ width: 360, height: 780 });
    assert(await englishOperator.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await accessibility(englishOperator.page, 'English light 360px');
    checks.push('English browser negotiation, translated 403, 360px light operator overview');
    const auditor = await make('auditor');
    await auditor.page.goto(fixture.url + '/admin/jobs');
    await page.goto(fixture.url + '/admin/identities');
    await page.locator('tr', { hasText: 'auditor' }).getByRole('link', { name: 'Widerruf prüfen' }).click();
    assert.equal(await page.locator(':focus').textContent(), 'Abbrechen');
    await page.locator('#confirmation').fill('wrong');
    await page.getByRole('button', { name: 'Dauerhaft widerrufen' }).click();
    assert(await page.getByRole('alert').isVisible());
    assert.equal(await page.locator('#confirmation').getAttribute('aria-invalid'), 'true');
    await accessibility(page, 'confirmation validation');
    await page.locator('#confirmation').fill('auditor');
    await page.getByRole('button', { name: 'Dauerhaft widerrufen' }).click();
    await page.waitForURL('**/admin/identities');
    assert((await page.locator('tr', { hasText: 'auditor' }).textContent()).includes('revoked'));
    const revoked = await auditor.page.reload();
    assert.equal(revoked.status(), 401);
    checks.push('safe confirmation focus, invalid confirmation, durable revoke and live session rejection');

    await page.goto(fixture.url + '/admin/overview');
    await page.setViewportSize({ width: 390, height: 844 });
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await accessibility(page, 'overview narrow');
    await page.screenshot({ path: path.join(output, 'overview-narrow.png'), fullPage: true });
    await page.goto(fixture.url + '/admin/jobs');
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    const scrollbar = await page.locator('.table-wrap').evaluate(el => ({ style: getComputedStyle(el).scrollbarColor, overflow: el.scrollWidth > el.clientWidth }));
    assert.notEqual(scrollbar.style, 'auto');
    assert(scrollbar.overflow);
    checks.push('390px reflow, all table columns retained, visible themed horizontal scrollbar');

    await page.getByRole('button', { name: 'Abmelden', exact: true }).click();
    await page.waitForURL('**/admin/login');
    await page.goto(fixture.url + '/admin/jobs');
    await page.waitForURL('**/admin/login');
    assert.equal((await context.cookies()).filter(c => ['__Host-urbackupos-session', '__Host-urbackupos-csrf'].includes(c.name)).length, 0);
    assert.deepEqual(foreign, []);
    checks.push('logout clears both cookies, stale navigation requires login; zero external requests');
    fs.writeFileSync(path.join(output, 'browser-result.json'), JSON.stringify({ browser: browser.version(), axe: axe.version, tlsVerification: 'enabled, explicit synthetic CA', checks }, null, 2), { mode: 0o600 });
    console.log(JSON.stringify({ checks: checks.length, browser: browser.version(), result: 'passed' }));
  } finally {
    for (const context of contexts) await context.close();
    await browser.close();
    fs.writeFileSync(manifestPath + '.stop', '', { mode: 0o600 });
  }
}
main().catch(error => { console.error(error.message); process.exitCode = 1; });
