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
      const byDest = button(filter, /^Local generic/);
      await byDest.click();
      await button(cause, /^Rejected by destination/).click();
      const all = button(activity, 'Show all activity');
      await all.waitFor();
      await record('no-match', all);
      assert.equal(await activity.getByTestId('delivery-log-cause-guidance').count(), 0);
      await all.press('Enter');
      await firstItem.waitFor();
      await problemsButton.press('Enter');
      const auth = button(cause, /^Authentication failure/);
      await auth.click();
      await byDest.click();
      assert.match(await attempts.innerText(), /Check the login, token and permissions/);
      assert.equal(await byDest.getAttribute('aria-pressed'), 'true');
      await record('auth-destination', firstItem);
      await byDest.press('Space');
      await auth.press('Space');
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
        if (action === 'retry') {
          assert.match(await confirmation.innerText(), /may receive a duplicate/i);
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
      await this.overview();
      await health.getByText(/check the error beside each destination marked Retrying/).waitFor();
      assert.doesNotMatch(await health.innerText(), /retained|dismiss|send a test|failure causes/i);
      await record('automatic-detail', health);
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
      const result = page.getByText('Test webhook sent successfully!').first();
      await result.waitFor();
      await record('tested', test);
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
            !rows.some((row) => row.innerText.includes('Failed, retries stopped'))
          );
        },
        { action, count: Number(json.affected) },
      );
      await record(action + '-complete', activity);
    },
    async overview() {
      const review = page.getByRole('link', { name: 'Review delivery activity' }).first();
      await review.waitFor();
      await record('overview-link', review);
      await review.click();
      await page.waitForURL((u) => u.pathname === '/alerts/notifications');
      await firstItem.waitFor();
      await record('from-overview', activity.getByRole('heading').first());
    },
  };
};
