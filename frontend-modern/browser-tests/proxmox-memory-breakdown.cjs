// Production Proxmox table and resource mapper, served against synthetic GETs.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { chromium } = require('playwright');
const root = path.resolve(__dirname, '..');
const output = process.argv[2];
const entry = 'browser-tests/proxmox-memory-breakdown.html';
const gb = 1024 ** 3;
const memory = (used, total) => ({
  used: used * gb,
  total: total * gb,
  percent: (100 * used) / total,
});
function observations(mode) {
  const now = Date.now();
  const lastSeen = new Date(now).toISOString();
  const common = {
    lastSeen,
    sources: ['proxmox'],
    sourceStatus: { proxmox: { status: 'online', lastSeen } },
  };
  const node = (name, used, cpu, disk) => ({
    ...common,
    id: name,
    name,
    type: 'agent',
    platformType: 'proxmox-pve',
    status: 'online',
    uptime: 761000,
    metrics: { memory: memory(used, 15.3), cpu: { percent: cpu }, disk: memory(disk, 100) },
    proxmox: {
      instance: 'lab',
      nodeName: name,
      clusterName: 'lab',
      pveVersion: '9.2.21',
      temperature: 59,
    },
  });
  const ct = (vmid, name, usedBytes) => ({
    ...common,
    id: 'ct-' + vmid,
    parentId: vmid === 132 ? 'node-c' : 'node-a',
    type: 'system-container',
    status: 'running',
    name,
    platformType: 'proxmox-pve',
    uptime: 761000,
    metrics: {
      memory: memory(usedBytes / gb, 8),
      cpu: { percent: vmid === 133 ? 4 : 1 },
      disk: memory(vmid === 133 ? 12 : 3, 16),
    },
    proxmox: {
      vmid,
      instance: 'lab',
      nodeName: vmid === 132 ? 'node-c' : 'node-a',
      runtimeStatus: 'running',
      lxcMemory:
        mode === 'missing' && vmid === 130
          ? undefined
          : {
              observedAt: new Date(now - 30000).toISOString(),
              expiresAt: new Date(
                now + (mode === 'stale' && vmid === 130 ? -1000 : 90000),
              ).toISOString(),
              usedBytes,
              limitBytes: 8 * gb,
              swapBytes: gb - 1024,
              swapLimitBytes: gb,
              oomKills: 3,
            },
    },
  });
  return [
    node('node-a', 13, 8.6, 75),
    node('node-b', 13.2, 1, 10),
    node('node-c', 6.6, 33, 71),
    ct(130, 'studio', mode === 'healthy' ? 5 * gb : 7.5 * gb),
    ct(132, 'media', 3 * gb),
    ct(133, 'camera', 1.25 * gb),
    ct(134, 'photos', 0.5 * gb),
    ct(135, 'metrics', 0.25 * gb),
    ct(136, 'messaging', 0.125 * gb),
    ct(137, 'proxy', 0.0625 * gb),
    ...(mode === 'multiple'
      ? [ct(131, 'long-container-name-for-wrapping-verification', 7.25 * gb)]
      : []),
    {
      ...common,
      id: 'vm-262',
      parentId: 'node-b',
      type: 'vm',
      platformType: 'proxmox-pve',
      uptime: 1740000,
      status: 'running',
      name: 'validation',
      metrics: {
        cpu: { percent: 1 },
        disk: memory(1, 100),
        memory: {
          ...memory(680 / 1024, 11),
          observation: { state: 'current', source: 'agent', observedAt: lastSeen },
        },
      },
      proxmox: {
        vmid: 262,
        runtimeStatus: 'running',
        nodeName: 'node-b',
        instance: 'lab',
        hostMemory:
          mode === 'missing'
            ? undefined
            : {
                usedBytes: Math.round(11.1 * gb),
                observedAt: lastSeen,
                expiresAt: new Date(now + 90000).toISOString(),
              },
      },
    },
  ];
}
(async () => {
  assert(output, 'Pass an output directory for inspection images');
  fs.mkdirSync(output, { recursive: true });
  process.chdir(root);
  const { createServer } = await import('vite');
  const server = await createServer({
    root,
    optimizeDeps: { entries: [entry] },
    server: { host: '127.0.0.1', port: 5378, strictPort: true },
  });
  let browser;
  try {
    await server.listen();
    const origin = 'http://127.0.0.1:5378';
    browser = await chromium.launch({
      executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH,
    });
    const failures = [];
    for (const [width, height, colorScheme] of [
      [1440, 900, 'dark'],
      [820, 900, 'light'],
      [390, 844, 'dark'],
    ]) {
      const mobile = width < 500;
      const page = await browser.newPage({
        viewport: { width, height },
        isMobile: mobile,
        hasTouch: mobile,
        colorScheme,
      });
      const errors = [];
      page.on('pageerror', (e) => {
        errors.push(e.message);
        console.error(e.message);
      });
      page.on('console', (m) => {
        if (['error', 'warning'].includes(m.type())) console.log(m.text().slice(0, 600));
      });
      page.setDefaultTimeout(45000);
      let mode = 'current';
      await page.routeWebSocket(/\/ws(\?|$)/, () => {});
      await page.route('**/*', (route) => {
        const url = new URL(route.request().url());
        if (url.origin !== origin) return route.abort();
        if (!url.pathname.startsWith('/api/')) return route.continue();
        if (route.request().method() !== 'GET') return route.abort();
        if (url.pathname === '/api/resources' && mode === 'error')
          return route.fulfill({ status: 403, json: { error: 'Access denied' } });
        if (url.pathname === '/api/resources' && mode === 'empty')
          return route.fulfill({ json: { data: [], facets: { byType: {} } } });
        return route.fulfill({
          json:
            url.pathname === '/api/resources'
              ? {
                  data: observations(mode),
                  facets: { byType: { agent: 3, storage: 1, vm: 1, 'system-container': 7 } },
                }
              : ['/api/replication/jobs', '/api/alerts/active'].includes(url.pathname)
                ? []
                : {
                    data: [],
                    sources: [],
                    enabled: false,
                    alerts: {},
                    capabilities: [],
                    relationships: [],
                    facets: [],
                  },
        });
      });
      const screenshot = async (label) =>
        page.screenshot({ path: path.join(output, width + '-' + label + '.png'), fullPage: true });
      try {
        await page.goto(origin + '/' + entry, { waitUntil: 'domcontentloaded' });
        await page.locator('[data-proxmox-host-row]').first().waitFor();
        await page.locator('[data-guest-id]').first().waitFor();
        await page.evaluate(() => document.fonts.ready);
        await page.waitForTimeout(450);
        await screenshot('overview');
        page.setDefaultTimeout(6500);
        const bar = (id) => page.locator('[data-host-memory="' + id + '"]');
        const detail = (id) => page.locator('[data-memory-breakdown="' + id + '"]');
        const guest = (id) => page.locator('[data-guest-id="' + id + '"]');
        const host = (id) => page.locator('[data-proxmox-host-row="' + id + '"]');
        const click = async (target) => (mobile ? target.tap() : target.click());
        const reload = async (state) => {
          mode = state;
          await page.reload({ waitUntil: 'domcontentloaded', timeout: 45000 });
          if (state !== 'empty' && state !== 'error')
            await guest('ct-130').waitFor({ timeout: 30000 });
        };
        const log = (step) => console.log(width, step);
        const warning = detail('node-a').getByRole('button').first();
        assert.equal(await page.locator('[data-memory-breakdown]').count(), 1);
        assert.match(await warning.innerText(), /Swap nearly full/);
        const vm = guest('vm-262').locator('[data-host-share]');
        assert.equal(await vm.getAttribute('data-host-share'), String(Math.round(11.1 * gb)));
        assert.equal(
          await page.locator('[data-guest-id]').first().getAttribute('data-guest-id'),
          'ct-130',
        );
        const fills = await page
          .locator('[data-host-memory] [data-memory-segment]:first-child')
          .evaluateAll((els) => els.map((el) => getComputedStyle(el).backgroundColor));
        assert.deepEqual(fills, [
          'rgba(234, 179, 8, 0.6)',
          'rgba(239, 68, 68, 0.6)',
          'rgba(34, 197, 94, 0.6)',
        ]);
        const track = await bar('node-b').boundingBox(),
          share = await vm.boundingBox();
        log(JSON.stringify({ track, share }));
        if (Math.abs(share.width - track.width) >= 3 || Math.abs(share.x - track.x) >= 3) {
          console.log(
            await page.locator('table').evaluateAll((tables) =>
              tables.map((t) => [
                t.className,
                Array.from(t.querySelectorAll('col,th'))
                  .map((c) =>
                    [c.dataset.workloadCol, c.style.width, c.getBoundingClientRect().width].join(
                      ':',
                    ),
                  )
                  .join(' '),
              ]),
            ),
          );
          failures.push(width + ' memory alignment');
        }
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1));
        if (!mobile) {
          await guest('ct-133').hover();
          await host('node-a').locator('[data-memory-segment="ct-130"].opacity-30').waitFor();
          await screenshot('highlight');
          await warning.focus();
          await warning.press('Enter');
        } else await warning.tap();
        await detail('node-a')
          .getByText(/3 out-of-memory kills/)
          .waitFor();
        await screenshot('pressure');
        if (mobile) await warning.tap();
        else {
          await warning.press('Escape');
          assert(await warning.evaluate((el) => el === document.activeElement));
        }
        assert.equal(await warning.getAttribute('aria-expanded'), 'false');
        await click(bar('node-b'));
        await detail('node-b')
          .getByText(/680 MB inside VM/)
          .waitFor();
        assert.equal(await host('node-b').getAttribute('data-summary-row-active'), null);
        await screenshot('vm');
        await click(bar('node-b'));
        await click(bar('node-c'));
        await detail('node-c').getByText(/media/).waitFor();
        await click(bar('node-c'));
        log('disclosures');
        await click(host('node-b').getByRole('button', { name: /Show guests/ }));
        await page.getByRole('button', { name: 'Show all nodes' }).waitFor();
        assert.equal(await page.locator('[data-guest-id]').count(), 1);
        await screenshot('scoped');
        await click(page.getByRole('button', { name: 'Show all nodes' }));
        await guest('ct-130').waitFor();
        const sort = page.locator('th[data-workload-col="memory"]');
        await click(sort);
        assert.equal(
          await page.locator('[data-guest-id]').first().getAttribute('data-guest-id'),
          'ct-137',
        );
        await click(sort);
        if (!mobile) {
          await guest('ct-130').getByRole('button', { name: 'Expand studio' }).click();
          await guest('ct-130').getByRole('button', { name: 'Collapse studio' }).waitFor();
          await screenshot('guest');
          await guest('ct-130').getByRole('button', { name: 'Collapse studio' }).click();
        }
        log('filter and sort');
        const search = page.getByPlaceholder('Search guests');
        await search.fill('validation');
        await guest('ct-130').waitFor({ state: 'detached' });
        await guest('vm-262').waitFor();
        await search.fill('');
        await search.press('Escape');
        await guest('ct-130').waitFor();
        const view = page.getByRole('button', { name: 'View', exact: true });
        const openView = async () => {
          if (!(await view.isVisible()))
            await click(page.getByRole('button', { name: /Filters/i }).first());
          await click(view);
        };
        await openView();
        const panel = page.getByRole('region', { name: 'View preferences' });
        const basis = panel.getByRole('group', { name: 'Memory percentage basis' });
        await click(basis.getByRole('button', { name: 'Guest', exact: true }));
        await vm.waitFor({ state: 'detached' });
        await screenshot('guest-basis');
        await basis.getByRole('button', { name: 'Guest', exact: true }).press('Escape');
        await panel.waitFor({ state: 'detached' });
        await view.and(page.locator(':focus')).waitFor();
        await reload('current');
        assert.equal(await vm.count(), 0);
        await openView();
        await click(basis.getByRole('button', { name: 'Host', exact: true }));
        await vm.waitFor();
        await click(view);
        log('view');
        for (const state of ['multiple', 'healthy', 'stale', 'missing']) {
          await reload(state);
          await click(bar('node-a'));
          if (state === 'multiple') {
            await detail('node-a')
              .getByText(/Guest readings exceed/)
              .waitFor();
            await warning.getByText('+1 more').waitFor();
            assert.equal(await host('node-a').locator('[data-memory-segment]').count(), 0);
          } else {
            assert.equal(await warning.count(), 0);
            if (state !== 'healthy')
              await detail('node-a').getByText('Host reading unavailable').waitFor();
          }
          if (state === 'missing') assert.equal(await vm.count(), 0);
          await screenshot(state);
        }
        if (!mobile) {
          await reload('empty');
          await page.getByText('No Proxmox resources', { exact: true }).waitFor();
          await screenshot('empty');
          await reload('error');
          await page.getByText('Could not load Proxmox resources', { exact: true }).waitFor();
          await screenshot('error');
        }
        await reload('current');
        await warning.waitFor();
        assert.equal(await warning.getAttribute('aria-expanded'), 'false');
        assert.deepEqual(errors, []);
        console.log(width, height, colorScheme, 'passed');
      } catch (error) {
        await screenshot('failure');
        console.error((await page.locator('body').innerText()).slice(0, 800));
        console.error(error);
        failures.push(width + ' ' + error.message.slice(0, 230));
      } finally {
        await page.close();
      }
    }
    assert.deepEqual(failures, []);
  } finally {
    await browser?.close();
    await server.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
