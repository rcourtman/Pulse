const { chromium } = require('playwright');
const fs = require('fs');
const assert = require('node:assert/strict');
const [dir, label, mode] = process.argv.slice(2);
const scenario = require('node:path').basename(dir);
const [url, user, password] = JSON.parse(fs.readFileSync(0, 'utf8'));
const evidence = {};
async function main() {
  const browser = await chromium.launch({
    headless: true,
    args: ['--disable-dev-shm-usage', '--disable-background-networking'],
  });
  const context = await browser.newContext({
    baseURL: url,
    viewport: { width: 1366, height: 900 },
    reducedMotion: 'reduce',
    locale: 'en-GB',
  });
  const page = await context.newPage();
  await context.route('**/*', (route) =>
    new URL(route.request().url()).origin === url ? route.continue() : route.abort(),
  );
  const activity = page.locator('#notification-delivery-activity');
  const health = page
    .getByRole('alert')
    .filter({ hasText: 'Notification delivery needs attention' });
  const record = async (stage, target) => {
    if (target)
      await target.evaluate((el) => el.scrollIntoView({ block: 'center', behavior: 'instant' }));
    await page.evaluate(() => document.fonts.ready);
    await page.waitForTimeout(200);
    const { width } = page.viewportSize();
    const name = label + '-' + width + '-' + stage;
    const text = await page.locator('body').innerText();
    fs.writeFileSync(dir + '/' + name + '.txt', text);
    await page.screenshot({ path: dir + '/' + name + '.png', animations: 'disabled' });
    const dimensions = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: innerWidth,
      focus:
        document.activeElement.id ||
        document.activeElement.getAttribute('aria-label') ||
        document.activeElement.tagName,
      rows: [...document.querySelectorAll('#notification-delivery-activity li')].map(
        (el) => el.innerText,
      ),
      overflow: [...document.querySelectorAll('#notification-delivery-activity *')]
        .filter(
          (el) =>
            el.clientWidth > 0 &&
            el.scrollWidth - el.clientWidth > 2 &&
            getComputedStyle(el).overflowX === 'visible',
        )
        .map((el) => [
          el.tagName,
          el.className,
          el.scrollWidth - el.clientWidth,
          el.innerText.slice(0, 42),
        ])
        .slice(0, 15),
    }));
    evidence[name] = dimensions;
    if (stage === 'activity' || stage === 'problems' || stage === 'group') {
      assert.equal(dimensions.scrollWidth, width, 'document wider than the viewport');
      assert.deepEqual(dimensions.overflow, [], 'clipped activity');
      checkReadback(stage, dimensions.rows);
    }
    assert(!text.includes('fixture-private-no-echo'));
    // Admin destination settings show the URL entered in the test. The
    // diagnostic surfaces and overview must never repeat its credentials.
    const diagnostics = page.locator(
      '#notification-delivery-activity,[data-testid=delivery-health-failure-breakdown]',
    );
    assert(!(await diagnostics.allInnerTexts()).join(' ').includes('fixture-only'));
    if (stage === 'overview') assert(!text.includes('fixture-only'));
  };
  async function mixedWarning(stage, checks) {
    await health.waitFor();
    const lead = health.getByText(/1 failed delivery retained for 30 days/);
    assert.match(
      await lead.innerText(),
      /Pulse has stopped retrying this delivery\. It is retrying 1 other notification\./,
    );
    await record(stage, lead);
    await checks.checkDismissal(stage);
  }
  page.on('pageerror', (error) => console.log('PAGEERROR', error.message.slice(0, 300)));
  page.setDefaultTimeout(15000);
  async function open() {
    await page.goto('/alerts/notifications');
    await activity.waitFor({ state: 'visible' });
    await page.waitForFunction(
      () =>
        document.querySelector('#notification-delivery-activity li') ||
        /no alert deliveries|no delivery|no recent|no notifications|no recorded/i.test(
          document.querySelector('#notification-delivery-activity')?.innerText || '',
        ),
    );
  }
  try {
    await page.goto('/login');
    await page.locator('[name=username]').fill(user);
    await page.locator('[name=password]').fill(password);
    const logged = page.waitForResponse(
      (r) => new URL(r.url()).pathname === '/api/login' && r.request().method() === 'POST',
    );
    await page.locator('button[type=submit]').click();
    const result = await logged;
    assert(result.ok(), 'login ' + result.status());
    await page.waitForURL((u) => !u.pathname.includes('login'));
    await open();
    const full = mode === 'detail';
    const checks = require('./operator.cjs')({ page, activity, record, label, url, open });
    if (label === 'try-saved') {
      await checks.testSaved();
      return;
    }
    if (label === 'retry-action' || label === 'dismiss-action') {
      await checks.submit();
      return;
    }
    for (const [width, height] of full || label === 'warning'
      ? [
          [1366, 900],
          [820, 950],
          [375, 812],
          [320, 740],
        ]
      : [[1366, 900]]) {
      await page.setViewportSize({ width, height });
      if (label === 'empty') {
        await checks.empty();
        continue;
      }
      if (label === 'warning') await mixedWarning('delivery-warning', checks);
      if (label === 'warning-cleared') assert.equal(await health.count(), 0);
      if (label === 'fifteen-minutes') {
        await health.waitFor();
        const pending = health.getByText(/deliveries have failed repeatedly/);
        assert.match(await pending.innerText(), /Pulse is still trying\./);
        assert.doesNotMatch(await health.innerText(), /stopped retrying|retained|dismiss/i);
        assert.match(await pending.innerText(), /check the error beside each destination/);
        assert.equal(await health.getByRole('button', { name: /retained/ }).count(), 0);
        await record('still-retrying', pending);
      }
      const breakdown = page.getByTestId('delivery-health-failure-breakdown');
      if (await breakdown.count()) await record('guidance', breakdown);
      await record('activity', activity.getByRole('heading').first());
      const problems = activity.getByRole('button', { name: /^Failures & retries/ });
      if (await problems.count()) {
        await problems.hover();
        await problems.focus();
        await problems.press('Enter');
        await record('problems', activity.locator('li').first());
        await checks.problems();
        const byCause = activity.getByTestId('delivery-log-cause-filters').getByRole('button');
        if ((await byCause.count()) > 1) {
          await byCause.nth(1).click();
          await record('cause', byCause.first());
          if (label === 'repaired') {
            assert.equal(
              await activity.getByTestId('delivery-log-cause-guidance').count(),
              0,
              'a repaired destination still asks for a settings change',
            );
          }
          await byCause.first().click();
        }
        const destination = activity
          .getByTestId('delivery-log-destination-filters')
          .getByRole('button', { name: /Local generic/ });
        if (await destination.count()) {
          await destination.click();
          await record('filtered', activity.locator('li').first());
          await destination.click();
        }
        await activity
          .getByRole('button', { name: /^All \(/ })
          .first()
          .click();
      }
      const batch = activity.locator('li button[aria-expanded]').first();
      if (await batch.count()) {
        await batch.focus();
        await batch.press('Enter');
        await record('group', batch);
        await batch.press('Space');
      }
      if (full) {
        if (label === 'causes') await checks.inspect();
        const jump = activity.getByTestId('delivery-log-jump-destination');
        for (const target of ['Local generic', 'Email', 'Apprise']) {
          const dest = jump
            .and(page.getByRole('button', { name: 'Open settings for ' + target, exact: true }))
            .first();
          if (target === 'Apprise' && label === 'apprise-failure') await dest.waitFor();
          if (await dest.count()) {
            await dest.focus();
            await dest.press('Enter');
            if (target === 'Apprise') {
              await page.waitForFunction(
                () => document.activeElement.id === 'apprise-notifications',
              );
            }
            await record('jump-' + target.replace(' ', '-'));
          }
        }
        await page.reload();
        await activity.waitFor();
        await activity.locator('li').first().waitFor();
      }
    }
    if (
      ['quiet', 'still-quiet', 'released', 'pause-after-restart', 'after-pause'].includes(label)
    ) {
      const list = activity.locator('ul[tabindex="0"]');
      await list.focus();
      const paused = list.getByText(/because this alert changed state several times/).first();
      const held = list.getByText(/Pulse checks whether the alert is still active/).first();
      await paused.waitFor();
      await held.waitFor();
      assert.doesNotMatch(await list.innerText(), /the queue replays it/);
      const sizes =
        label === 'quiet'
          ? [
              [1366, 900],
              [820, 950],
              [375, 812],
              [320, 740],
            ]
          : [[1366, 900]];
      for (const [width, height] of sizes) {
        await page.setViewportSize({ width, height });
        await record('paused-history', paused);
        await record('deferred-history', held);
      }
      await page.setViewportSize({ width: 1366, height: 900 });
    }
    await page.goto('/alerts/overview');
    await page
      .getByRole('main')
      .first()
      .waitFor({ timeout: 5000 })
      .catch(() => {});
    await page.waitForTimeout(650);
    await record('overview');
    if (label === 'warning-cleared') assert.equal(await health.count(), 0);
    if (label === 'pause-after-restart') {
      const pause = page.getByText(/^Flapping: notifications paused until \d/);
      await pause.waitFor({ timeout: 8000 });
      assert.equal(await pause.count(), 1);
      await page.setViewportSize({ width: 320, height: 740 });
      await record('flapping', pause);
    }
    if (label === 'quiet' || label === 'still-quiet') {
      const held = page.getByText('held-ongoing', { exact: true }).first();
      await held.waitFor();
      const lines = page.getByText(/^Quiet hours until \d/);
      const reason = lines.first();
      await reason.waitFor({ timeout: 8000 });
      assert.equal(await lines.count(), label === 'quiet' ? 2 : 1);
      await reason.hover();
      assert.match(await reason.getAttribute('title'), /Pulse will check again/);
      const cycling = page.getByText(/^Flapping: notifications paused/);
      assert.equal(await cycling.count(), label === 'quiet' ? 1 : 0);
      for (const [width, height] of [
        [1366, 900],
        [820, 950],
        [375, 812],
        [320, 740],
      ]) {
        await page.setViewportSize({ width, height });
        await record('quiet-hours', reason);
        if (label === 'quiet') await record('flapping', cycling);
      }
    }
    const warning = page
      .getByText(/Open Alerts, Notifications and check Recent delivery activity/)
      .first();
    if (await warning.count()) await record('standing-warning', warning);
    if (label === 'warning' || label === 'causes') {
      for (const [width, height] of [
        [1366, 900],
        [820, 950],
        [375, 812],
        [320, 740],
      ]) {
        await page.setViewportSize({ width, height });
        await warning.waitFor();
        if (label === 'warning') await mixedWarning('overview-warning', checks);
        const message = await warning.innerText();
        assert.match(message, /Pulse stopped trying to send \d+ notification/);
        if (label === 'warning') {
          assert.match(message, /1 notification\. It is retrying 1 other notification\./);
        }
        await record('standing-warning', warning);
      }
    }
    if (label === 'warning') await checks.dismissWhileRetrying(health);
    if (label === 'causes') await checks.overview();
    console.log(
      Object.entries(evidence).map(([file, r]) => [file, r.rows.length, r.overflow.length]),
    );
  } catch (e) {
    console.error(e);
    await record('interrupted').catch(() => {});
    process.exitCode = 1;
  } finally {
    fs.writeFileSync(dir + '/' + label + '-ui.json', JSON.stringify(evidence, null, 2));
    await browser.close();
  }
}
// Verify the language at the point a person reads it. The receiver counts
// and the API assertions are separate and cannot substitute for this check.
function checkReadback(stage, rows) {
  const text = rows.join('\n');
  if (stage === 'activity') {
    assert(rows.length > 0, 'empty recent activity');
    if (label === 'quiet') {
      assert.match(text, /quiet hours/i);
      assert.match(text, /^Flapping$/m);
    }
    if (['normal', 'awkward', 'group', 'quick-recovery'].includes(label)) {
      assert.match(text, /Resolved/);
      assert.match(text, /Sent/);
    }
    if (label === 'result') {
      const causes = {
        400: 'Rejected by destination',
        401: 'Authentication failure',
        403: 'Authentication failure',
        429: 'Rate limited',
        dns: 'Connectivity failure',
        timeout: 'Connectivity failure',
        tls: 'TLS failure',
      };
      assert(
        text.includes(causes[scenario] || 'Destination server error'),
        'missing failure cause',
      );
      if (['400', '401', '403', 'tls'].includes(scenario)) {
        assert.match(text, /Failed, retries stopped/);
        assert.match(text, /Open settings/);
      } else {
        assert.match(text, /Sent later/);
      }
    }
  }
  if (stage !== 'problems') return;
  assert(rows.length > 0, 'missing failed attempts');
  if (label === 'apprise-failure') {
    assert.match(text, /^Retrying\nApprise\n/m);
    assert.match(
      text,
      scenario === 'apprise-cli' ? /Connectivity failure/ : /Destination server error/,
    );
  }
  if (label === 'apprise-repaired') {
    assert.match(text, /^Sent later\nApprise\n/m);
    assert.doesNotMatch(text, /Open settings|\bRetrying\b/);
  }
  for (const row of rows) {
    assert.match(row, /\n(Local \w+|Email|Apprise)\n/, 'unidentified destination');
    if (/^(Sent later|Cancelled later|Earlier attempt|Retry queued)\n/.test(row)) {
      assert.doesNotMatch(row, /Open settings|Not retried|\bRetrying\b/, 'stale correction');
    } else {
      assert.match(row, /Check |Wait for /, 'missing first step');
      assert.match(row, /Open settings/, 'missing settings link');
      const apprise = /\nApprise\n/.test(row);
      const guidance = [
        ['Authentication failure', /login, token and permissions/],
        [
          'Connectivity failure',
          apprise
            ? /Apprise server or local command.*timeout.*look for the message before retrying/
            : /address and port.*look for the message before retrying/,
        ],
        ['TLS failure', /certificate/],
        ['Rate limited', /limit to reset/],
        ['Rejected by destination', /size limit/],
        [
          'Destination server error',
          apprise
            ? /Apprise service and its targets.*already have the message/
            : /service is running/,
        ],
        ['Unclassified failure', /before retrying/],
      ];
      // The retry badge and cause can occupy the same line. Chromium
      // leaves out the CSS gap in innerText.
      const match = guidance.find(([cause]) =>
        row.split('\n').some((line) => line.endsWith(cause)),
      );
      assert(match, 'missing explanation for the failure');
      assert.match(row, match[1], 'advice does not address the cause');
    }
  }
}
main().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
