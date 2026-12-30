// Development-only probe of the pool layout step with synthetic disks. Start
// TestBrowserPoolLayoutLiveFixture and trust ONLY its public test CA.
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');
const axe = require(process.env.URBACKUPOS_AXE || 'axe-core');

const TB = 1e12;
const name = i => { let s = ''; for (i += 1; i > 0; i = Math.floor((i - 1) / 26)) s = String.fromCharCode(97 + (i - 1) % 26) + s; return 'sd' + s; };
const disk = (i, size, extra = {}) => ({ name: name(i), type: 'disk', size, serial: 'LAB' + String(1000 + i * 37).padStart(5, '0'), ro: false, rm: false, mountpoints: [], ...extra });
const system = disk(0, 0.5 * TB, { serial: 'SYSTEM0001', children: [{ name: 'sda1', type: 'part', mountpoints: ['/'] }] });
const many = (n, size) => Array.from({ length: n }, (_, i) => disk(i + 1, size(i)));
const sets = {
  3: many(3, () => 4 * TB),
  8: many(8, () => 16 * TB),
  24: many(24, () => 18 * TB),
  120: many(120, i => (i < 24 ? 20 : 16) * TB)
};

async function main() {
  const [manifest, output] = process.argv.slice(2);
  assert(path.isAbsolute(manifest) && path.isAbsolute(output));
  const fixture = JSON.parse(fs.readFileSync(manifest, 'utf8'));
  assert.equal(process.env.NODE_EXTRA_CA_CERTS, fixture.ca, 'explicit synthetic CA trust required');
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const browser = await chromium.launch({ headless: true });
  const problems = [];
  const open = async (options = {}) => {
    const pair = fixture.certificates.admin;
    const context = await browser.newContext({ clientCertificates: [{ origin: fixture.url, certPath: pair[0], keyPath: pair[1] }], viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 2, locale: 'de-DE', reducedMotion: 'reduce', ...options });
    context.setDefaultTimeout(10000);
    const page = await context.newPage();
    page.on('console', m => { if (m.type() === 'error') problems.push(m.text()); });
    page.on('pageerror', e => problems.push(String(e)));
    page.on('request', r => { if (new URL(r.url()).origin !== fixture.url) problems.push('external request'); });
    await page.goto(fixture.url + '/admin/login');
    await page.locator('main button[type=submit]').click();
    await page.waitForURL('**/admin/overview');
    return { context, page };
  };
  const theme = (context, value) => context.addCookies([{ name: '__Host-urbackupos-theme', value, url: fixture.url, secure: true, sameSite: 'Strict' }]);
  const load = async (page, n) => {
    fs.writeFileSync(manifest + '.disks', JSON.stringify({ blockdevices: [system, ...sets[n]] }));
    await page.goto(fixture.url + '/admin/storage/pool');
  };
  const settled = page => expect(page.locator('[data-figures][aria-busy]')).toHaveCount(0);
  const summary = page => page.locator('#layout-summary');
  const shoot = async (page, file) => {
    // After a form was sent the new document may be there before its styles.
    await page.waitForLoadState('load');
    await page.evaluate(() => document.fonts.ready.then(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)))));
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    const over = wide > 0 && await page.evaluate(() => [...document.querySelectorAll('body *')].filter(e => e.getBoundingClientRect().right > document.documentElement.clientWidth + 1).slice(0, 5).map(e => e.outerHTML.slice(0, 90)));
    assert(wide <= 0, file + ' scrolls sideways by ' + wide + ': ' + over);
    await page.screenshot({ path: path.join(output, file + '.png') });
  };
  const accessible = async (page, what) => {
    await page.evaluate(axe.source);
    const result = await page.evaluate(() => window.axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] } }));
    assert.deepEqual(result.violations.map(v => v.id + ' ' + v.nodes.slice(0, 3).map(n => n.target.join(' ')).join(', ')), [], 'accessibility ' + what);
  };
  try {
    const wide = await open();
    const narrow = await open({ viewport: { width: 390, height: 844 } });
    const expected = { 3: 'EC:1 · 2+1 8,0 TB nutzbar', 8: 'EC:2 · 6+2 96,0 TB nutzbar', 24: 'EC:3 · 9+3 324,0 TB nutzbar', 120: 'EC:4 · 11+4 1,4 PB nutzbar' };
    for (const n of [3, 8, 24, 120]) {
      for (const [kind, view] of [['breit', wide], ['schmal', narrow]]) {
        const { page, context } = view;
        await theme(context, n === 24 ? 'light' : 'dark');
        await load(page, n);
        await expect(page.locator('#layout-choice')).toContainText('Mindestens drei Platten wählen.');
        await page.locator('.section-heading [data-pick-all]').click();
        await settled(page);
        await expect(summary(page)).toHaveText(`${n} von ${n} Platten gewählt ${expected[n]}`);
        await expect(page.locator('[data-search]')).toHaveCount(0);
        await shoot(page, `${n}-${kind}`);
        await page.locator('#layout-level').scrollIntoViewIfNeeded();
        await page.locator('#layout-level').evaluate(e => e.scrollIntoView({ block: 'start' }));
        if (kind === 'schmal') await shoot(page, `${n}-${kind}-ec`);
        await accessible(page, `${n} ${kind}`);
        await page.getByRole('button', { name: 'Plan erstellen' }).click();
        await page.waitForURL('**/admin/storage/pool/plan#layout-plan');
        await expect(page.locator('#layout-plan')).toBeVisible();
        await expect(page.locator('.plan-groups > details')).toHaveCount(n === 24 ? 2 : n === 120 ? 8 : 1);
        await page.locator('#layout-plan').evaluate(e => e.scrollIntoView({ block: 'start' }));
        await shoot(page, `${n}-${kind}-plan`);
      }
    }

    // Keyboard, level, width and search with 120 disks.
    const { page } = wide;
    await load(page, 120);
    const search = page.getByLabel('Seriennummer oder Gerät suchen');
    // A plan and the button to carry it out belong to one selection only.
    await page.locator('.section-heading [data-pick-all]').click();
    await settled(page);
    await page.getByRole('button', { name: 'Plan erstellen' }).click();
    await page.waitForURL('**/admin/storage/pool/plan#layout-plan');
    await expect(page.getByRole('button', { name: 'Datenträger formatieren und Pool anlegen' })).toBeVisible();
    await page.locator('#level-3').check();
    await expect(page.getByRole('button', { name: 'Datenträger formatieren und Pool anlegen' })).toHaveCount(0);
    await settled(page);
    await load(page, 120);
    await search.fill('lab01037');
    await expect(page.locator('.disks label:visible')).toHaveCount(1);
    await search.press('Enter'); // must not send the form
    await page.locator('.section-heading [data-pick-all]').click();
    await settled(page);
    await expect(summary(page)).toHaveText('1 von 120 Platten gewählt');
    await search.fill('nichts');
    await expect(page.getByText('Keine Platte gefunden')).toBeVisible();
    await search.fill('');
    await page.locator('.disk-size [data-pick-all]').nth(1).click();
    await settled(page);
    await expect(summary(page)).toContainText('97 von 120');
    await page.locator('.section-heading [data-pick-all]').click();
    await settled(page);
    await page.locator('#level-4').focus();
    await page.keyboard.press('ArrowUp');
    await settled(page);
    await expect(page.locator('#level-3')).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('ArrowUp');
    await settled(page);
    await expect(page.locator('#level-1')).toBeFocused();
    await expect(summary(page)).toContainText('EC:1 · 14+1');
    await page.locator('#layout-width').selectOption('10');
    await settled(page);
    await expect(summary(page)).toContainText('EC:1 · 9+1');
    await page.locator('#level-2').check();
    await settled(page);
    await expect(summary(page)).toContainText('EC:2 · 8+2');
    await shoot(page, '120-breit-gruppen-zu-10');
    // Tabbing never puts the focused disk under the bar.
    await page.locator('#layout-search').focus();
    for (let i = 0; i < 60; i++) await page.keyboard.press('Tab');
    const [box, bar] = await page.evaluate(() => [document.activeElement.getBoundingClientRect().bottom, document.querySelector('.layout-bar').getBoundingClientRect().top]);
    assert(box <= bar, 'focus under the bar');
    // On a low screen every level stays reachable beside the disks.
    await page.setViewportSize({ width: 1366, height: 640 });
    await page.evaluate(() => window.scrollTo(0, 900));
    await page.locator('#layout-width').scrollIntoViewIfNeeded();
    await expect(page.locator('#layout-width')).toBeInViewport({ ratio: 1 });
    await shoot(page, '120-niedrig');
    await page.setViewportSize({ width: 1440, height: 1000 });
    // A failed answer leaves no old figure behind.
    await page.route('**/admin/storage/pool/layout', route => route.abort());
    await page.locator('#level-3').check();
    await expect(summary(page)).toHaveText(/gerade nicht abrufbar/);
    await page.unroute('**/admin/storage/pool/layout');
    problems.splice(0, problems.length, ...problems.filter(p => !p.includes('ERR_FAILED')));

    // English, and the same step without any script.
    const english = await open({ locale: 'en-GB' });
    await load(english.page, 24);
    await english.page.locator('.section-heading [data-pick-all]').click();
    await settled(english.page);
    await expect(summary(english.page)).toHaveText('24 of 24 disks chosen EC:3 · 9+3 324.0 TB usable');
    await shoot(english.page, '24-breit-englisch');
    const state = await english.context.storageState();
    const pair = fixture.certificates.admin;
    const plain = await browser.newContext({ clientCertificates: [{ origin: fixture.url, certPath: pair[0], keyPath: pair[1] }], javaScriptEnabled: false, storageState: state, locale: 'de-DE' });
    const bare = await plain.newPage();
    await load(bare, 8);
    await expect(bare.locator('[data-pick-all]:visible')).toHaveCount(0);
    for (const box of await bare.locator('input[name=serial]').all()) await box.check();
    await bare.getByRole('button', { name: 'Plan erstellen' }).click();
    await expect(summary(bare)).toContainText('96,0 TB nutzbar');
    await bare.locator('#level-3').check();
    await bare.getByRole('button', { name: 'Plan erstellen' }).click();
    await expect(bare.locator('#layout-plan')).toContainText('80,0 TB');
    await expect(bare.locator('section[aria-labelledby=pool-create] input[name=parity]')).toHaveValue('3');
    assert.deepEqual(problems, []);
    console.log('pool layout: ok');
  } finally {
    await browser.close();
  }
}
main().catch(e => { console.error(e); process.exit(1); });
