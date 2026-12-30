const assert = require('node:assert/strict');

module.exports = ({ page, activity, record, label, url, open }) => {
  const button = (root, name) =>
    root.getByRole('button', { name, exact: typeof name === 'string' });
  const attempts = activity.getByRole('list');
  const firstItem = attempts.getByRole('listitem').first();
  const problemsButton = button(activity, /^Failures & retries/);
  const trigger = (action) =>
    button(page, action === 'retry' ? 'Retry retained deliveries' : 'Dismiss retained failures');
  const confirmation = page.getByTestId('delivery-health-confirm');
  const confirmationButton = (action) => button(confirmation, 'Confirm ' + action);
  const waitFocused = async (element) => {
    await page.waitForFunction(
      (el) => el === document.activeElement,
      await element.elementHandle(),
      { timeout: 4000 },
    );
  };
  const fit = async (group) => {
    const overflows = await group.evaluate((el) => {
      const list = [el, ...el.querySelectorAll('button,details,summary,p,ul,li')];
      return list
        .filter(
          (e) =>
            e.clientWidth &&
            e.scrollWidth - e.clientWidth > 2 &&
            getComputedStyle(e).overflowX === 'visible',
        )
        .map((e) => [e.tagName, e.innerText.slice(0, 64)]);
    });
    assert.deepEqual(overflows, [], 'horizontal overflow');
  };
  // Pause one real request so the browser has an observable loading or busy
  // state. Only the delivery log read is ever replaced with an error.
  const pending = async (endpoint, action, inspect, fail = false) => {
    let resolveRequest, release;
    const request = new Promise((done) => {
      resolveRequest = done;
    });
    const hold = new Promise((done) => {
      release = done;
    });
    const pattern = (u) => u.origin === url && u.pathname === endpoint;
    const handler = async (route) => {
      resolveRequest();
      await hold;
      if (fail)
        await route.fulfill({
          status: 503,
          contentType: 'text/plain',
          body: 'Delivery log unavailable',
        });
      else await route.continue();
    };
    // A one-shot route stays live until the response has been supplied.
    // Removing a held handler can resume the request before fulfill runs.
    await page.route(pattern, handler, { times: 1 });
    const response = page.waitForResponse((r) => pattern(new URL(r.url())));
    try {
      await action();
      await Promise.race([
        request,
        page.waitForTimeout(9000).then(() => {
          throw new Error('No request for ' + endpoint);
        }),
      ]);
      await inspect();
    } finally {
      release();
    }
    const r = await response;
    assert.equal(r.status(), fail ? 503 : 200);
    return r;
  };
  return {
    async refreshWithHealthPending() {
      const refresh = button(activity, 'Refresh delivery status');
      const response = page.waitForResponse(
        (r) => new URL(r.url()).pathname === '/api/notifications/delivery-log' && r.ok(),
      );
      await pending(
        '/api/notifications/health',
        () => refresh.press('Enter'),
        async () => {
          await response;
          assert.equal(await refresh.getAttribute('aria-busy'), 'true');
          assert.equal(await refresh.getAttribute('aria-disabled'), 'true');
          assert(await trigger('retry').isDisabled());
          assert(await trigger('dismiss').isDisabled());
          await waitFocused(refresh);
          await record('checking-status', refresh);
        },
      );
      await page.waitForFunction(
        () =>
          document
            .querySelector('button[aria-label="Refresh delivery status"]')
            ?.getAttribute('aria-busy') === 'false',
      );
      assert(await trigger('retry').isEnabled());
      assert(await trigger('dismiss').isEnabled());
      await waitFocused(refresh);
    },
    async details(health) {
      assert.equal(await button(page, 'Refresh delivery status').count(), 1);
      const about = activity.getByTestId('delivery-log-about');
      const panel = health.getByTestId('delivery-health-details');
      for (const [element, name] of [
        [about, 'log'],
        [panel, 'queue'],
      ]) {
        if (name === 'queue' && !(await element.count())) continue;
        const summary = element.locator('summary');
        await summary.hover();
        await summary.focus();
        assert.equal(await element.getAttribute('open'), null);
        await summary.press('Enter');
        assert.notEqual(await element.getAttribute('open'), null);
        if (name === 'log') {
          assert.match(await element.innerText(), /completed attempts for 7 days/);
          assert.match(await element.innerText(), /stopped retries for 30 days/);
        } else if (await trigger('retry').count()) {
          assert.match(await element.innerText(), /original settings/);
        }
        await record(name + '-details', summary);
        await fit(element);
        await summary.press('Space');
        assert.equal(await element.getAttribute('open'), null);
        await waitFocused(summary);
      }
    },
    async empty() {
      const empty = activity.getByText('No alert deliveries were attempted in this window.');
      await empty.waitFor();
      await record('empty', empty);
      const refresh = button(activity, 'Refresh delivery status');
      await pending(
        '/api/notifications/delivery-log',
        () => refresh.click(),
        async () => {
          const progress = activity.getByText('Loading delivery attempts...');
          await progress.waitFor();
          assert.equal(await refresh.getAttribute('aria-disabled'), 'true');
          await refresh.press('Space');
          await record('loading', progress);
        },
        true,
      );
      const error = activity.getByText(/Pulse could not read the delivery log/);
      await error.waitFor();
      assert.equal(await empty.count(), 0);
      await record('read-error', error);
      await refresh.press('Enter');
      await empty.waitFor();
      await fit(activity);
    },
    async problems() {
      if (label === 'repaired' || label === 'dismissed') {
        const history = await attempts.innerText();
        assert.match(history, label === 'repaired' ? /Sent later/ : /Cancelled later/);
        assert.doesNotMatch(
          history,
          /Not retried|Open settings|Failed, retries stopped|\bRetrying\b/,
        );
      }
      const summary = attempts.locator('details summary').first();
      if (await summary.count()) {
        await summary.hover();
        await summary.focus();
        await summary.press('Enter');
        const diagnostic = summary.locator('..').locator('p');
        await diagnostic.waitFor();
        await record('technical', diagnostic);
        if (label.startsWith('apprise-')) {
          const details = await diagnostic.innerText();
          assert.match(details, /command timed out|HTTP 424/);
          assert.doesNotMatch(details, /fixture-private|json:\/\//);
        }
        await fit(attempts);
        await summary.press('Space');
        assert.equal(await diagnostic.isVisible(), false);
        await waitFocused(summary);
      } else if (
        label.startsWith('apprise-') ||
        ['causes', 'repaired', 'dismissed'].includes(label)
      ) {
        throw new Error('no failure disclosure');
      }
    },
    async inspect() {
      await problemsButton.click();
      const filter = activity.getByTestId('delivery-log-destination-filters');
      const cause = activity.getByTestId('delivery-log-cause-filters');
      const authCause = page.getByTestId('delivery-health-cause-filter-authentication');
      await authCause.hover();
      await authCause.press('Enter');
      assert.equal(await authCause.getAttribute('aria-pressed'), 'true');
      assert.equal(await cause.inputValue(), 'authentication');
      await record('queue-filter', cause);
      await authCause.press('Space');
      assert.equal(await cause.inputValue(), '');
      const byDest = filter.getByRole('option', { name: /^Local generic/ });
      await filter.selectOption({ label: await byDest.innerText() });
      await cause.selectOption('rejected');
      const all = button(activity, 'Show all activity');
      await all.waitFor();
      await record('no-match', all);
      assert.equal(await activity.getByTestId('delivery-log-cause-guidance').count(), 0);
      await all.press('Enter');
      await firstItem.waitFor();
      await problemsButton.press('Enter');
      await cause.selectOption('authentication');
      assert.equal(await authCause.getAttribute('aria-pressed'), 'true');
      await filter.selectOption({ label: await byDest.innerText() });
      assert.match(await attempts.innerText(), /Check the login, token and permissions/);
      assert.equal(await filter.inputValue(), await byDest.getAttribute('value'));
      await record('auth-destination', firstItem);
      await filter.focus();
      await filter.press('Home');
      await waitFocused(filter);
      assert.equal(await filter.inputValue(), '');
      await cause.focus();
      await cause.press('Home');
      await waitFocused(cause);
      assert.equal(await cause.inputValue(), '');
      assert.equal(await authCause.getAttribute('aria-pressed'), 'false');
      await button(activity, /^All \(/)
        .first()
        .click();

      const toggles = attempts.locator('li button[aria-controls][aria-expanded]');
      const ids = await toggles.evaluateAll((list) =>
        list.map((el) => el.getAttribute('aria-controls')),
      );
      assert(ids.length >= 2, 'need independently expandable grouped attempts');
      assert.equal(new Set(ids).size, ids.length, 'duplicate batch targets');
      await toggles.first().press('Enter');
      assert.equal(await toggles.nth(1).getAttribute('aria-expanded'), 'false');
      await toggles.nth(1).press('Space');
      await record('two-batches', toggles.nth(1));
      await toggles.first().press('Enter');
      assert.equal(await toggles.nth(1).getAttribute('aria-expanded'), 'true');
      await toggles.nth(1).press('Space');
      await fit(activity);

      for (const action of ['retry', 'dismiss']) {
        const control = trigger(action);
        await control.hover();
        await control.focus();
        await control.press('Enter');
        await confirmation.waitFor();
        assert.equal(await control.getAttribute('aria-expanded'), 'true');
        await control.press('Escape');
        await confirmation.waitFor({ state: 'detached' });
        await waitFocused(control);
        await control.press('Space');
        await confirmation.waitFor();
        assert.match(
          await confirmation.innerText(),
          /(?:Retry|Dismiss) all \d+ failed deliveries\?/,
        );
        if (action === 'retry') {
          assert.match(await confirmation.innerText(), /may receive a duplicate/i);
          assert.match(await confirmation.innerText(), /original settings/);
        }
        const submit = confirmationButton(action);
        await submit.focus();
        await record(action + '-confirmation', confirmation);
        await fit(confirmation);
        await submit.press('Escape');
        await confirmation.waitFor({ state: 'detached' });
        await waitFocused(control);
        await control.click();
        await button(confirmation, 'Cancel').click();
        await waitFocused(control);
      }
    },
    async checkDismissal(stage) {
      const control = trigger('dismiss');
      await control.hover();
      await control.focus();
      await control.press('Enter');
      await confirmation.waitFor();
      const message = await confirmation.innerText();
      assert.match(message, /Other retries will continue\./);
      assert.doesNotMatch(message, /clear the warning/);
      const submit = confirmationButton('dismiss');
      await submit.focus();
      await record(stage + '-confirm', confirmation);
      await fit(confirmation);
      await submit.press('Escape');
      await confirmation.waitFor({ state: 'detached' });
      await waitFocused(control);
    },
    async dismissWhileRetrying(health) {
      await trigger('dismiss').click();
      const submit = confirmationButton('dismiss');
      const result = await pending(
        '/api/notifications/terminal-failures/dismiss',
        () => submit.click(),
        async () => {
          await confirmation.waitFor({ state: 'detached' });
          assert(await trigger('retry').isDisabled());
        },
      );
      assert.equal(Number((await result.json()).affected), 1);
      await trigger('dismiss').waitFor({ state: 'detached' });
      await health.getByText(/1 delivery has failed repeatedly/).waitFor();
      assert.doesNotMatch(await health.innerText(), /retained|most common failure/i);
      await record('automatic-summary', health);
      // The remaining notification retries automatically. It has no manual retry button.
      await this.overview(health.getByText(/Check the errors marked Retrying/));
      assert.equal(await trigger('retry').count(), 0);
      assert.doesNotMatch(await health.innerText(), /retained|dismiss|send a test|failure causes/i);
      await record('automatic-detail', health);

      const all = button(activity, /^All \(/);
      await all.press('Enter');
      assert.equal(await all.getAttribute('aria-pressed'), 'true');
      const times = await attempts.locator('time').evaluateAll((nodes) =>
        nodes.map((node) => Date.parse(node.dateTime)),
      );
      assert(
        times.length > 1 && times.every((time, i) => i === 0 || time <= times[i - 1]),
        'All must remain newest first',
      );
      await record('all-after-dismiss', firstItem);
      await problemsButton.press('Space');
      assert.equal(await problemsButton.getAttribute('aria-pressed'), 'true');
      await record('problems-after-dismiss', firstItem);
    },
    async testSaved() {
      await problemsButton.click();
      await button(activity, 'Open settings for Local generic').first().press('Enter');
      const test = button(page, 'Test Local generic');
      await test.hover();
      await test.focus();
      const sent = page.waitForResponse(
        (r) =>
          new URL(r.url()).pathname === '/api/notifications/test' &&
          r.request().method() === 'POST',
      );
      await test.press('Enter');
      assert((await sent).ok(), 'test of the repaired webhook failed');
      const card = page.locator('[data-webhook-id]').filter({ has: test });
      const result = card.getByTestId('destination-test-result');
      await result.getByText('Test passed', { exact: true }).waitFor();
      assert.equal(await result.getAttribute('role'), 'status');
      await waitFocused(test);
      await record('tested', test);
      const popups = page.getByRole('region', { name: 'Notifications', exact: true });
      checkSavedTestFeedback(
        await page.getByTestId('destination-test-result').allInnerTexts(),
        await popups.allInnerTexts(),
      );
    },
    async submit() {
      const action = label.split('-')[0];
      await trigger(action).click();
      const submit = confirmationButton(action);
      const result = await pending(
        '/api/notifications/terminal-failures/' + action,
        () => submit.click(),
        async () => {
          await confirmation.waitFor({ state: 'detached' });
          const other = trigger(action === 'retry' ? 'dismiss' : 'retry');
          assert(await other.isDisabled(), 'competing action must be disabled');
          await record(action + '-busy', other);
        },
      );
      const json = await result.json();
      assert(Number(json.affected) > 0, 'no retained deliveries changed');
      await trigger(action).waitFor({ state: 'detached' });
      // The activity read must follow the queue action in this page.
      // A separate navigation could hide a stale list until the next reload.
      await page.waitForFunction(
        ({ action, count }) => {
          const rows = [...document.querySelectorAll('#notification-delivery-activity li')];
          const changed = action === 'retry' ? /^(Retry queued|Sent later)/ : /^Cancelled later/;
          return (
            rows.filter((row) => changed.test(row.innerText)).length >= count &&
            !rows.some((row) => /Failed, retries stopped|Not retried/.test(row.innerText))
          );
        },
        { action, count: Number(json.affected) },
      );
      await record(action + '-complete', activity);
    },
    async overview(ready = trigger('retry')) {
      const review = page.getByRole('link', { name: 'Review delivery activity' }).first();
      await review.waitFor();
      await record('overview-link', review);
      // The log used to mount below settings, then move above them after
      // the queue status arrived. Follow the link without scrolling for it.
      await pending(
        '/api/notifications/health',
        () => review.press('Enter'),
        async () => {
          await page.waitForURL((u) => u.hash === '#notification-delivery-activity');
          await firstItem.waitFor();
          await record('opening-activity');
          await waitFocused(activity);
        },
      );
      await ready.waitFor();
      await record('from-overview');
      await waitFocused(activity);
    },
  };
};

function checkSavedTestFeedback(results, popups) {
  assert.deepEqual(
    results.map((text) => text.trim().replace(/\s+/g, ' ')),
    ['Test passed Dismiss'],
    'the saved webhook should report the result once beside Test',
  );
  assert(!popups.some((text) => /\btest\b/i.test(text)), 'a popup repeated the test result');
}

module.exports.checkSavedTestFeedback = checkSavedTestFeedback;
