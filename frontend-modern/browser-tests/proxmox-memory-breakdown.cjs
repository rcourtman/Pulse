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
    metrics: { memory: memory(6, 8) },
    proxmox: {
      vmid,
      instance: 'lab',
      nodeName: 'node-a',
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
    ...(mode === 'multiple'
      ? [ct(131, 'long-container-name-for-wrapping-verification', 7.25 * gb)]
      : []),
    {
      ...common,
      id: 'vm-262',
      parentId: 'node-b',
      type: 'vm',
      status: 'running',
      name: 'validation',
      metrics: {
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
      page.setDefaultTimeout(18000);
      let mode = 'current';
      await page.routeWebSocket(/\/ws(\?|$)/, () => {});
      await page.route('**/*', (route) => {
        const url = new URL(route.request().url());
        if (url.origin !== origin) return route.abort();
        if (!url.pathname.startsWith('/api/')) return route.continue();
        if (route.request().method() !== 'GET') return route.abort();
        return route.fulfill({
          json:
            url.pathname === '/api/resources'
              ? { data: observations(mode) }
              : {
                  data: [],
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
        await page.goto(origin + '/' + entry);
        const row = page.locator('[data-memory-breakdown="node-a"]');
        const vm = page.locator('[data-memory-breakdown="node-b"]');
        const quiet = page.locator('[data-memory-breakdown="node-c"]');
        const host = page.locator('[data-proxmox-host-row="node-a"]');
        const toggle = row.getByRole('button');
        const activate = async () => (mobile ? toggle.tap() : toggle.press('Enter'));
        const refresh = async (next) => {
          mode = next;
          await page.evaluate(() => window.refreshReadings());
        };
        await toggle.waitFor();
        await page.evaluate(() => document.fonts.ready);
        assert.equal(await row.count(), 1);
        assert.equal(await row.getAttribute('data-memory-breakdown'), 'node-a');
        assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
        assert.match(await toggle.innerText(), /Swap nearly full/);
        assert.match(await vm.innerText(), /validation.*11.1 GB/s);
        assert.match(await quiet.innerText(), /media.*3.0 GB/s);
        assert.doesNotMatch(await quiet.innerText(), /Swap/);
        await screenshot('closed');
        await page
          .locator('table')
          .first()
          .screenshot({ path: path.join(output, width + '-table.png') });
        await vm.getByRole('button').click();
        await vm.getByText(/Usage inside the VM/).waitFor();
        await vm.getByText(/680 MB inside VM/).waitFor();
        await screenshot('vm');
        await page
          .locator('table')
          .first()
          .screenshot({ path: path.join(output, width + '-comparison.png') });
        await vm.getByRole('button').click();
        if (!mobile) {
          await toggle.hover();
          await toggle.focus();
        }
        await activate();
        await row.getByText(/3 out-of-memory kills/).waitFor();
        await row.getByText(/photos · LXC/).waitFor();
        assert.equal(await host.getAttribute('data-summary-row-active'), null);
        await screenshot('open');
        if (mobile) await toggle.tap();
        else {
          await toggle.press('Escape');
          assert(await toggle.evaluate((el) => el === document.activeElement));
        }
        assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
        await host.getByRole('button', { name: /Show guests/ }).click();
        assert.equal(await host.getAttribute('data-summary-row-active'), 'true');
        await host.getByRole('button', { name: /Show guests|Show all/ }).click();
        await refresh('multiple');
        await toggle.getByText('+1 more').waitFor();
        await activate();
        const vmid = row.getByText('· LXC 131');
        await vmid.waitFor();
        // Solid emits multiple inline fragments. Count distinct lines, not fragments.
        const lines = await vmid.evaluate(
          (el) => new Set(Array.from(el.getClientRects(), (rect) => rect.top)).size,
        );
        assert.equal(lines, 1);
        await row.getByText(/Guest readings exceed/).waitFor();
        assert(
          await row.evaluate((el) => {
            const r = el.querySelector('button').getBoundingClientRect();
            return (
              r.left >= 0 &&
              r.right <= innerWidth + 1 &&
              el.querySelector('button').scrollWidth <= r.width + 1
            );
          }),
        );
        await screenshot('multiple');
        await activate();
        for (const state of ['healthy', 'stale', 'missing']) {
          await refresh(state);
          await row.getByText('Swap nearly full').waitFor({ state: 'detached' });
          if (state === 'healthy') assert.match(await toggle.innerText(), /studio.*5.0 GB/s);
          else assert.doesNotMatch(await toggle.innerText(), /studio/);
          await activate();
          if (state !== 'healthy') await row.getByText('Host reading unavailable').waitFor();
          if (state === 'missing') {
            await vm.getByText('Guest usage unavailable').waitFor();
            assert.doesNotMatch(await vm.innerText(), /680 MB/);
          }
          await screenshot(state);
          await activate();
          assert.equal(await page.locator('[data-proxmox-host-row]').count(), 3);
          await refresh('current');
          await row.getByText('Swap nearly full').waitFor();
          assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
        }
        await activate();
        await page.reload();
        await toggle.waitFor();
        assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
        assert.deepEqual(errors, []);
        console.log(width, height, colorScheme, 'passed');
      } catch (error) {
        await screenshot('failure');
        console.error((await page.locator('body').innerText()).slice(0, 800));
        throw error;
      } finally {
        await page.close();
      }
    }
  } finally {
    await browser?.close();
    await server.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
