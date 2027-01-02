const fs = require('fs');
const assert = require('node:assert/strict');

// Read the HTML that passed through SMTP, with scripting and requests disabled.
// Checking only the page width misses text clipped inside an email container.
async function checkEmailBodies(browser, messages, sizes, scenario) {
  assert.equal(messages.length, 2, 'expected an alert email and its recovery');
  const context = await browser.newContext({ javaScriptEnabled: false });
  try {
    await context.route('**/*', (route) => route.abort());
    const reader = await context.newPage();
    for (const [index, html] of messages.entries()) {
      await reader.setContent(html);
      const contents = await reader.locator('body').innerText();
      const expected = scenario === 'group' ? 4 : 1;
      const reading = index === 0 ? '96.0%' : '12.0%';
      assert.equal(contents.split(reading).length - 1, expected);
      assert.equal(contents.split('CPU').length - 1, expected);
      assert.equal(contents.split('80%').length - 1, expected);
      if (scenario === 'awkward') {
        assert.match(contents, /Contact <Ops> & confirm/);
      }
      if (index === 1) {
        const links = reader.locator('a[href*="/alerts/history?alert="]');
        assert.match(contents, /Resolved/);
        assert.equal(await links.count(), expected);
        for (const link of await links.all()) {
          const href = new URL(await link.getAttribute('href'));
          const resource = (await link.innerText()).split(' ')[0];
          const id = scenario === 'group' ? resource.slice(0, 'batch-000'.length) : resource;
          assert.equal(href.searchParams.get('alert'), 'agent:' + id + '::metric-threshold:cpu');
        }
        assert.doesNotMatch(contents, /https?:\/\//);
      }
      if (index === 0 && (await reader.locator('.alerts-table').count())) {
        assert.match(contents, /Alert at 80%/);
      }
      for (const [width, height] of [...sizes, [601, 900]]) {
        await reader.setViewportSize({ width, height });
        const clipped = await reader.evaluate(() =>
          [document.documentElement, ...document.body.querySelectorAll('*')]
            .filter((el) => el.clientWidth > 0 && el.scrollWidth > el.clientWidth + 1)
            .map((el) => el.className || el.tagName),
        );
        assert.deepEqual(clipped, [], 'email ' + (index + 1) + ' clipped at ' + width + 'px');
        // A long resource can leave the other columns a letter wide
        // without overflowing. Measure the rendered words and readings.
        const table = reader.locator('.alerts-table');
        const labels = table.locator('th, td:nth-child(2) div, td:nth-child(3) div');
        const split = await labels.evaluateAll((cells) =>
          cells
            .filter((cell) => {
              const range = document.createRange();
              range.selectNodeContents(cell);
              return range.getClientRects().length > 1;
            })
            .map((cell) => cell.innerText),
        );
        assert.deepEqual(split, [], 'grouped email split a label or reading at ' + width + 'px');
      }
    }
  } finally {
    await context.close();
  }
}

async function main() {
  const { chromium } = require('playwright');
  const [dir, label, mode] = process.argv.slice(2);
  const scenario = require('node:path').basename(dir);
  const [url, user, password, emailBodies] = JSON.parse(fs.readFileSync(0, 'utf8'));
  const evidence = {};
  const browser = await chromium.launch({
    headless: true,
    args: ['--disable-dev-shm-usage', '--disable-background-networking'],
  });
  const context = await browser.newContext({
    baseURL: url,
    viewport: { width: 1366, height: 900 },
    reducedMotion: 'reduce',
    locale: 'en-GB',
    timezoneId: 'UTC',
  });
  const page = await context.newPage();
  // Only intercept requests that must be blocked. Page handlers own local
  // requests and can hold a response while we check the pending state.
  const offServer = (target) => target.origin !== url;
  await context.route(offServer, (route) => route.abort());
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
      steps: [...document.querySelectorAll('#notification-delivery-activity li')].map((row) => {
        const step = row.querySelector('[data-testid=delivery-log-next-step]');
        return (
          step && { text: step.textContent.trim(), insideDetails: Boolean(step.closest('details')) }
        );
      }),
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
    const reviewing = stage === 'opening-activity' || stage === 'from-overview';
    if (reviewing || ['activity', 'problems', 'group', 'problems-after-dismiss'].includes(stage)) {
      assert.equal(dimensions.scrollWidth, width, 'document wider than the viewport');
      assert.deepEqual(dimensions.overflow, [], 'clipped activity');
      checkReadback(stage, dimensions.rows, dimensions.steps, label, scenario);
      if (reviewing) {
        await checkFirstFix(activity.locator('li').first().getByTestId('delivery-log-next-step'));
      }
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
  // The list clips ink beyond its scrollport, including keyboard focus rings.
  async function focusInActivity(control, ring) {
    await control.focus();
    const space = await control.evaluate((el) => {
      if (document.activeElement !== el) return -1;
      const list = el.closest('ul');
      const left = list.getBoundingClientRect().left + list.clientLeft;
      const rect = el.getBoundingClientRect();
      return Math.min(rect.left - left, left + list.clientWidth - rect.right);
    });
    assert(space >= ring, 'activity list clipped the focus ring');
  }

  async function checkFirstFix(step) {
    const readable = await step.evaluate((el) => {
      const rect = el.getBoundingClientRect();
      const x = rect.left + rect.width / 2;
      return [rect.top + 1, rect.bottom - 1].every((y) =>
        el.contains(document.elementFromPoint(x, y)),
      );
    });
    assert(readable, 'the first fix should be visible above the navigation without scrolling');
  }
  // The compact row has a named disclosure. Only its controlled panel
  // counts as the visible explanation, never the bell's screen reader text.
  function alertRow(name) {
    const toggle = page.getByRole('button', { name });
    const row = page.locator('div[id^="alert-"]').filter({ has: toggle }).last();
    const panel = row.locator('div[id$="-more"]');
    return {
      row,
      panel,
      async expand() {
        await toggle.hover();
        assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
        await toggle.press('Enter');
        await panel.waitFor();
        assert.equal(await toggle.getAttribute('aria-expanded'), 'true');
        assert.equal(await toggle.getAttribute('aria-controls'), await panel.getAttribute('id'));
      },
      async collapse() {
        await toggle.press('Space');
        await panel.waitFor({ state: 'detached' });
        assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
        assert(await toggle.evaluate((el) => el === document.activeElement));
      },
    };
  }

  async function checkHolds() {
    const history = {
      quiet: 'flapping',
      'still-quiet': 'still-quiet',
      'pause-after-restart': 'after-restart',
    }[label];
    const held = page.getByRole('button', { name: /^More: held-(ongoing|clears), / });
    const paused = page.locator('span[title^="Flapping: notifications paused until "]');
    if (!history) {
      const text = label === 'released' ? 'outside-window' : 'No active alerts';
      await page.getByText(text, { exact: true }).first().waitFor();
      assert.equal(await held.count(), 0);
      assert.equal(await paused.count(), 0);
      return;
    }

    const { diagnoses } = JSON.parse(fs.readFileSync(dir + '/' + history + '.json', 'utf8'));
    const quiet = label !== 'pause-after-restart';
    const flapping = label !== 'still-quiet';
    if (quiet) await held.first().waitFor();
    if (flapping) await paused.waitFor();
    assert.equal(await held.count(), label === 'quiet' ? 2 : Number(quiet));
    assert.equal(await paused.count(), Number(flapping));

    async function checkRow(resource, stage) {
      const alert = alertRow(new RegExp('^(More|Less): ' + resource + ', '));
      const name = alert.row.getByRole('link', { name: resource, exact: true });
      const diagnosis = diagnoses.find((d) => d.resourceId === 'agent:' + resource);
      const cycling = stage === 'flapping';
      // A scheduled hold is only shown inside the row. An unexpected
      // flapping pause also marks the compact row with a crossed-out bell.
      if (cycling) await alert.row.locator(paused).hover();
      await alert.expand();
      const reason = alert.panel.getByText(cycling ? /^Flapping:/ : /^Quiet hours until /);
      await reason.hover();
      if (cycling) {
        assert.equal(await paused.getAttribute('title'), await reason.innerText());
        assert.equal(await paused.innerText(), await reason.innerText());
      } else {
        assert.match(await reason.getAttribute('title'), /Pulse will check again/);
      }
      for (const [width, height] of overviewSizes) {
        await page.setViewportSize({ width, height });
        await record(stage, reason);
        const fits = await name.evaluate(
          (el) =>
            el.clientWidth > 0 &&
            el.scrollWidth <= el.clientWidth + 1 &&
            el.scrollHeight <= el.clientHeight + 1,
        );
        assert(fits, 'the open alert truncates the affected resource name');
        checkHold(stage, diagnosis, await reason.innerText(), await reason.boundingBox());
      }
      await alert.collapse();
    }

    if (flapping) await checkRow('cycling-node', 'flapping');
    if (quiet) await checkRow('held-ongoing', 'quiet-hours');
    if (label === 'quiet') await checkRow('held-clears', 'quiet-clears');
  }
  const overviewSizes = [
    [1366, 900],
    [820, 950],
    [375, 812],
    [320, 740],
  ];
  async function checkRestartAttempts() {
    const filter = activity.getByRole('combobox', {
      name: 'Filter delivery attempts by destination',
    });
    const list = activity.locator('ul[tabindex="0"]');
    const rows = list.locator('li');
    const interrupted = scenario !== 'graceful';
    const first = rows.filter({ hasText: 'restart-target', hasNotText: 'Resolved' });
    const original = first.filter({ hasText: 'Local slack' });
    const slack = original.filter({ hasNotText: 'Possible duplicate' });
    const check = async (filtered) =>
      checkRestartRows(await rows.allInnerTexts(), scenario, filtered);
    for (const [width, height] of overviewSizes) {
      await page.setViewportSize({ width, height });
      await list.focus();
      await record('attempts', slack);
      await check(false);
      await filter.hover();
      await filter.focus();
      await filter.press('Escape');
      await filter.selectOption({ label: interrupted ? 'Local slack (4)' : 'Local slack (3)' });
      await record('attempts-filtered', slack);
      await check(true);
      if (interrupted) {
        const earlier = original.filter({ hasText: 'Possible duplicate' });
        const summary = earlier.locator('summary');
        await summary.hover();
        await focusInActivity(summary, 2);
        await summary.press('Enter');
        const why = earlier.locator('details p');
        assert.equal(await why.innerText(), 'Pulse restarted before it could confirm delivery.');
        await record('interruption', why);
        await summary.press('Space');
        assert.equal(await why.isVisible(), false);
        assert(await summary.evaluate((el) => document.activeElement === el));
      }
      const refresh = activity.getByRole('button', { name: 'Refresh delivery status' });
      const reply = page.waitForResponse(
        (res) => new URL(res.url()).pathname === '/api/notifications/delivery-log' && res.ok(),
      );
      await refresh.press('Enter');
      await reply;
      await activity.locator('[aria-label="Refresh delivery status"][aria-busy=false]').waitFor();
      await check(true);
      await filter.selectOption('');
      await check(false);
      if (interrupted) {
        await activity.getByRole('button', { name: /^Failures & retries/ }).click();
        assert.equal(await rows.count(), 9);
        assert.equal(await rows.filter({ hasText: 'Possible duplicate' }).count(), 9);
        await record('interrupted-only', rows.first());
        await activity.getByRole('button', { name: /^Sent \(/ }).click();
        assert.equal(await rows.count(), 30);
        assert.equal(await rows.filter({ hasText: 'Possible duplicate' }).count(), 0);
        await activity.getByRole('button', { name: /^All \(/ }).click();
        await check(false);
      }
    }
    await page.reload();
    await slack.waitFor();
    await check(false);
    await record('attempts-reloaded', slack);
    await page.setViewportSize({ width: 1366, height: 900 });
  }
  async function mixedWarning(stage, checks) {
    await health.waitFor();
    const lead = health.getByText(/1 delivery failed/);
    assert.match(await lead.innerText(), /Retries stopped\. Retrying 1 other notification\./);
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
    if (emailBodies) await checkEmailBodies(browser, emailBodies, overviewSizes, scenario);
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
    if (label === 'restarted') await checkRestartAttempts();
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
      if (label === 'result' && scenario === '401') {
        const step = activity.getByTestId('delivery-log-next-step').first();
        await step.waitFor();
        await health.evaluate((element) => {
          for (let parent = element.parentElement; parent; parent = parent.parentElement) {
            if (parent.scrollTop) parent.scrollTo({ top: 0, behavior: 'instant' });
          }
          window.scrollTo({ top: 0, behavior: 'instant' });
        });
        await record('first-screen');
        await checkFirstFix(step);
      }
      if (label === 'warning') await mixedWarning('delivery-warning', checks);
      if (label === 'warning-cleared') assert.equal(await health.count(), 0);
      if (label === 'fifteen-minutes') {
        await health.waitFor();
        const pending = health.getByText(/deliveries have failed repeatedly/);
        assert.match(await pending.innerText(), /Pulse is still trying\./);
        assert.doesNotMatch(await health.innerText(), /stopped retrying|retained|dismiss/i);
        assert.match(await pending.innerText(), /Check the errors marked Retrying/);
        assert.equal(await health.getByRole('button', { name: /retained/ }).count(), 0);
        await record('still-retrying', pending);
      }
      const breakdown = page.getByTestId('delivery-health-failure-breakdown');
      if (await breakdown.count()) await record('guidance', breakdown);
      await record('activity', activity.getByRole('heading').first());
      if (full || label === 'warning') await checks.details(health);
      const problems = activity.getByRole('button', {
        name: /^(Failures & retries|Active first$)/,
      });
      if (label === 'result' && scenario === '401') {
        assert.equal(await problems.getAttribute('aria-pressed'), 'true');
        assert.match(await activity.locator('li').first().innerText(), /Check the login/);
      }
      if (await problems.count()) {
        await problems.hover();
        await problems.focus();
        await problems.press('Enter');
        await record('problems', activity.locator('li').first());
        await checks.problems();
        const byCause = activity.getByRole('combobox', { name: 'Filter failures by cause' });
        if ((await byCause.getByRole('option').count()) > 1) {
          await byCause.focus();
          await byCause.selectOption({ index: 1 });
          assert(await byCause.inputValue());
          await record('cause', byCause);
          if (label === 'repaired') {
            assert.equal(
              await activity.getByTestId('delivery-log-cause-guidance').count(),
              0,
              'a repaired destination still asks for a settings change',
            );
          }
          await byCause.selectOption('');
        }
        const destination = activity.getByRole('combobox', {
          name: 'Filter delivery attempts by destination',
        });
        const generic = destination.getByRole('option', { name: /^Local generic/ });
        if (await generic.count()) {
          await destination.focus();
          await destination.selectOption({ label: await generic.innerText() });
          await record('filtered', activity.locator('li').first());
          await destination.selectOption('');
        }
        const all = activity.getByRole('button', { name: /^(All \(|Newest first$)/ }).first();
        await all.click();
        assert.equal(await all.getAttribute('aria-pressed'), 'true');
        await record('all-outcomes', activity.locator('li').first());
        if (label === 'result' && scenario === '401') {
          await checks.refreshWithHealthPending();
          assert.equal(await all.getAttribute('aria-pressed'), 'true');
          assert.match(await activity.getByRole('list').innerText(), /^Sent\n/m);
        }
      }
      const batch = activity.locator('li button[aria-expanded]').first();
      if (await batch.count()) {
        await focusInActivity(batch, 2);
        if (scenario === 'long') {
          const compact = await batch.evaluate(
            (el) => el.clientHeight <= Math.ceil(parseFloat(getComputedStyle(el).lineHeight)),
          );
          assert(compact, 'a group name pushed the delivery details down');
        }
        await batch.press('Enter');
        await record('group', batch);
        if (scenario === 'long') {
          const members = await batch.evaluate((el) => {
            const panel = document.getElementById(el.getAttribute('aria-controls'));
            return [...panel.children].map((child) => child.textContent);
          });
          const count = batch.getByText(`+${members.length - 1} more`, { exact: true });
          assert(await count.isVisible(), 'missing group size');
          assert(
            await count.evaluate((el) => el.scrollWidth <= el.clientWidth),
            'clipped group size',
          );
          assert((await batch.textContent()).includes(members[0]), 'first member missing');
        }
        await batch.press('Space');
      }
      if (full) {
        if (label === 'causes') await checks.inspect();
        const details = activity.locator('li summary').first();
        if (await details.count()) await focusInActivity(details, 2);
        const jump = activity.getByTestId('delivery-log-jump-destination');
        for (const target of ['Local generic', 'Email', 'Apprise']) {
          const dest = jump
            .and(page.getByRole('button', { name: 'Open settings for ' + target, exact: true }))
            .first();
          if (target === 'Apprise' && label === 'apprise-failure') await dest.waitFor();
          if (await dest.count()) {
            await focusInActivity(dest, 3);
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
      const paused = list.getByText(/Check Alerts Overview/).first();
      const held = list.getByText(/Pulse checks whether the alert is still active/).first();
      await paused.waitFor();
      await held.waitFor();
      assert.doesNotMatch(await list.innerText(), /the queue replays it/);
      const sizes = label === 'quiet' ? overviewSizes : [[1366, 900]];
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
    if (
      ['quiet', 'still-quiet', 'released', 'pause-after-restart', 'after-pause'].includes(label)
    ) {
      await checkHolds();
    }
    const warning = page.getByText(/Open Alerts, Notifications and check Recent delivery activity/);
    if (await warning.count()) await record('standing-warning', warning);
    if (label === 'warning' || label === 'causes') {
      const alert = alertRow(/^(More|Less): Pulse, Notification Delivery$/);
      const review = { name: 'Review delivery activity', exact: true };
      for (const [width, height] of overviewSizes) {
        await page.setViewportSize({ width, height });
        await alert.row.waitFor();
        await health.waitFor();
        assert.equal(await warning.count(), 0, 'the banner and alert repeated the warning');
        assert.doesNotMatch(await alert.row.innerText(), /Notification queued/);
        assert.equal(await health.getByRole('link', review).count(), 1);
        assert.equal(await alert.row.getByRole('link', review).count(), 0);
        await record('compact-overview', health);
        await alert.expand();
        const reviewLink = alert.panel.getByRole('link', review);
        await reviewLink.waitFor();
        const details = alert.panel.locator('summary').filter({ hasText: 'Warning details' });
        await details.waitFor();
        if (width < 640) {
          for (const target of [reviewLink, details]) {
            assert((await target.boundingBox()).height >= 44);
          }
        }
        assert.equal(await warning.isVisible(), false);
        assert.doesNotMatch(await alert.panel.innerText(), /Notification queued/);
        await reviewLink.focus();
        await record('warning-action', reviewLink);
        await details.hover();
        await details.press('Enter');
        await warning.waitFor();
        assert.equal(await alert.panel.getByText(/Pulse stopped trying to send/).count(), 1);
        if (label === 'warning') await mixedWarning('overview-warning', checks);
        const message = await warning.innerText();
        assert.match(message, /Pulse stopped trying to send \d+ notification/);
        if (label === 'warning') {
          assert.match(message, /1 notification\. It is retrying 1 other notification\./);
        }
        await record('standing-warning', warning);
        await details.press('Space');
        assert.equal(await warning.isVisible(), false);
        assert(await details.evaluate((el) => el === document.activeElement));
        await details.click();
        await warning.waitFor();
        await alert.collapse();
        await warning.waitFor({ state: 'detached' });
      }
    }
    if (label === 'warning') await checks.dismissWhileRetrying(health);
    if (label === 'causes' || (label === 'result' && scenario === '401')) {
      await checks.overview();
    }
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
function checkHold(stage, diagnosis, message, bounds) {
  const flapping = stage === 'flapping';
  assert.match(diagnosis?.reason, flapping ? /^flapping$/ : /^quiet_hours(:|$)/);
  const until = flapping ? diagnosis.suppressedUntil : diagnosis.quietHoursReplayAt;
  const prefix = flapping ? 'Flapping: notifications paused until ' : 'Quiet hours until ';
  const time = new Date(until).toISOString().slice(11, 16);
  assert.equal(message, prefix + time, 'pause reason or deadline differs from the server');
  assert(bounds && bounds.width > 1 && bounds.height > 1, 'pause reason is hidden');
}

// Verify the language at the point a person reads it. The receiver counts
// and the API assertions are separate and cannot substitute for this check.
function checkReadback(stage, rows, steps, label, scenario) {
  const text = rows.join('\n');
  if (stage === 'activity') {
    assert(rows.length > 0, 'empty recent activity');
    if (label === 'quiet') {
      assert.match(text, /^Flapping$/m);
      assert.match(text, /Check Alerts Overview/);
      const deferred = rows.filter((row) => /^Deferred\n.*\nQuiet hours$/m.test(row));
      assert.equal(deferred.length, 4, 'quiet hours must keep all four events');
      const explanations = deferred.filter((row) => row.includes('Pulse checks whether'));
      assert.equal(explanations.length, 1, 'explain the quiet period once');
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
        dns: 'Name lookup failed',
        timeout: 'Timed out',
        tls: 'TLS failure',
      };
      assert(
        text.includes(causes[scenario] || 'Destination server error'),
        'missing failure cause',
      );
      if (['400', '401', '403', 'tls'].includes(scenario)) {
        assert.match(text, /Not retried|Failed, retries stopped/);
        assert.match(text, /Open settings/);
      } else {
        assert.match(text, /Sent later/);
      }
    }
  }
  if (['opening-activity', 'from-overview', 'problems-after-dismiss'].includes(stage)) {
    if (label === 'warning') {
      assert.match(rows[0] || '', /^Retrying\n/, 'the remaining retry must come first');
      assert.match(text, /^Cancelled later$/m, 'the dismissed attempt must stay in history');
    }
    assert(steps[0]?.text && !steps[0].insideDetails, 'first fix missing after Overview link');
    assert(rows[0]?.includes(steps[0].text), 'first fix hidden after Overview link');
    return;
  }
  if (stage !== 'problems') return;
  assert(rows.length > 0, 'missing failed attempts');
  if (label === 'apprise-failure') {
    assert.match(text, /^Retrying\nApprise\n/m);
    assert.match(text, scenario === 'apprise-cli' ? /Timed out/ : /Destination server error/);
  }
  if (label === 'apprise-repaired') {
    assert.match(text, /^Sent later\nApprise\n/m);
    assert.doesNotMatch(text, /Open settings|\bRetrying\b/);
  }
  if (scenario === 'close-before-accept' || scenario === 'lost-ack') {
    // Either side of the lost reply looks the same to Pulse. The page can
    // load before or after the automatic retry.
    const email = rows.find((row) => row.includes('\nEmail\n'));
    assert(email, 'missing unconfirmed email');
    if (email.startsWith('Sent later\n')) {
      assert.match(email, /Possible duplicate/);
      assert.doesNotMatch(email, /Check the inbox/);
    } else {
      assert.match(email, /^Retrying\n/);
      assert.match(email, /Delivery unconfirmed\nCheck the inbox before retrying\./);
    }
  }
  if (['truncated', 'close-before-accept', 'lost-ack'].includes(scenario)) {
    const http = rows.filter((row) => !row.includes('\nEmail\n'));
    if (scenario === 'truncated') {
      assert.deepEqual(
        http.map((row) => row.split('\n')[1]).sort(),
        ['Apprise', 'Local discord', 'Local generic'],
        'only destinations without a complete receipt need attention',
      );
    } else {
      assert.equal(http.length, 8);
    }
    for (const row of http) {
      assert.match(
        row,
        row.startsWith('Sent later\n') ? /Possible duplicate/ : /No complete reply/,
      );
    }
  }
  const shown = new Set();
  for (const [index, row] of rows.entries()) {
    assert.match(row, /\n(Local \w+|Email|Apprise)\n/, 'unidentified destination');
    if (/^(Sent later|Cancelled later|Earlier attempt|Retry queued)\n/.test(row)) {
      assert.doesNotMatch(row, /Open settings|Not retried|\bRetrying\b/, 'stale correction');
    } else {
      const step = steps[index];
      assert(step?.text, 'missing first step');
      const repeats = shown.has(step.text);
      shown.add(step.text);
      assert.equal(step.insideDetails, repeats, 'only repeated advice belongs in details');
      if (!repeats) assert(row.includes(step.text), 'the first correction must be visible');
      assert.match(
        step.text,
        /Check |Wait for |Send a test email|Use a From address/,
        'missing first step',
      );
      assert.match(row, /Open settings/, 'missing settings link');
      const apprise = /\nApprise\n/.test(row);
      const guidance = [
        ['Name lookup failed', /hostname and DNS/],
        ['Connection refused', /service is running on the configured port/],
        [
          'Timed out',
          apprise ? /Check for the message.*Apprise targets and timeout/ : /how quickly.*responds/,
        ],
        ['No complete reply', /Check for the message before retrying/],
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
        ['Sender refused', /Use a From address/],
        [
          'Recipient refused',
          /Check the recipient addresses and sending permissions|Connection lost before delivery\. Check the recipient list\./,
        ],
        ['Message refused', /size limit and content rules/],
        [
          'Destination server error',
          apprise
            ? /Apprise service and its targets.*already have the message/
            : /service is running/,
        ],
        ['Delivery unconfirmed', /before retrying/],
        ['Sent to some', /Send a test email to check for refused addresses/],
      ];
      // The retry badge and cause can occupy the same line. Chromium
      // leaves out the CSS gap in innerText.
      const match = guidance.find(([cause]) =>
        row.split('\n').some((line) => line.endsWith(cause)),
      );
      assert(match, 'missing explanation for the failure');
      assert.match(step.text, match[1], 'advice does not address the cause');
    }
  }
}
// A restart leaves one recorded reply for two attempts. Keep the earlier
// uncertainty separate from the retry, next incident, recovery and control.
function checkRestartRows(rows, scenario, filtered) {
  const count = filtered ? 1 : 10;
  const interrupted = scenario === 'graceful' ? 0 : filtered ? 1 : 9;
  const sent = rows.filter((row) => row.startsWith('Sent\n'));
  const previous = rows.filter((row) => row.startsWith('Sent later\n'));
  assert.equal(sent.length, count * 3);
  assert.equal(previous.length, interrupted, 'missing or extra interrupted attempt');
  assert.equal(rows.length, sent.length + previous.length);
  const targets = new Set();
  const retried = new Set();
  for (const row of sent) {
    assert.doesNotMatch(row, /Open settings|Possible duplicate/);
    const destination = row.split('\n')[1];
    if (filtered) assert.equal(destination, 'Local slack');
    const firing = row.includes('restart-target') && !row.includes('Resolved');
    if (firing) targets.add(destination);
    if (firing && scenario !== 'graceful' && destination !== 'Local control') {
      assert.match(row, /\b2 attempts\b/);
      retried.add(destination);
    } else {
      assert.doesNotMatch(row, /\battempts?\b/);
    }
  }
  assert.equal(targets.size, count);
  if (!filtered) assert(targets.has('Local control'));
  for (const row of previous) {
    assert(retried.delete(row.split('\n')[1]), 'warning belongs to the wrong destination');
    assert.match(row, /restart-target/);
    assert.match(row, /Possible duplicate/);
    assert.doesNotMatch(row, /Resolved|Open settings|Retrying|\battempts?\b/);
  }
  assert.equal(retried.size, 0);
}

module.exports = { checkHold, checkReadback, checkRestartRows };
if (require.main === module) {
  main().catch((err) => {
    console.error(err);
    process.exitCode = 1;
  });
}
