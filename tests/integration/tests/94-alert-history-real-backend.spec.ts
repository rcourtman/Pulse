import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { expect, test as base } from '@playwright/test';

import { restartManagedLocalBackend } from '../scripts/managed-local-backend.mjs';
import { readRuntimeState } from '../scripts/runtime-state.mjs';
import {
  apiRequest,
  createAuthenticatedStorageState,
  ensureAuthenticated,
} from './helpers';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

type WorkerFixtures = {
  authStorageStatePath: string;
};

const test = base.extend<{}, WorkerFixtures>({
  storageState: async ({ authStorageStatePath }, use) =>
    use(authStorageStatePath),
  authStorageStatePath: [
    async ({ browser }, use, workerInfo) => {
      const storageStatePath = path.resolve(
        __dirname,
        '..',
        '..',
        'tmp',
        'playwright-auth',
        `alert-history-real-backend-${workerInfo.project.name}.json`,
      );
      fs.mkdirSync(path.dirname(storageStatePath), { recursive: true });
      await createAuthenticatedStorageState(browser, storageStatePath);
      try {
        await use(storageStatePath);
      } finally {
        fs.rmSync(storageStatePath, { force: true });
      }
    },
    { scope: 'worker' },
  ],
});

const qualificationEnabled = ['1', 'true', 'yes', 'on'].includes(
  String(process.env.PULSE_E2E_ALERT_HISTORY_QUALIFICATION || '')
    .trim()
    .toLowerCase(),
);

const LEGACY_ALERT_ID = 'legacy-history-qualification';
const ACTIVE_ALERT_ID = 'active-overlay-qualification';

type HistoryAlert = {
  id: string;
  resourceName: string;
  node?: string;
  nodeDisplayName?: string;
  message: string;
  type: string;
  startTime: string;
  lastSeen: string;
  operationalRecord?: {
    state?: string;
    suppression?: {
      reason?: string;
      expiresAt?: string;
    };
  };
};

async function readHistory(
  page: import('@playwright/test').Page,
): Promise<HistoryAlert[]> {
  const response = await apiRequest(page, '/api/alerts/history?limit=0');
  expect(
    response.ok(),
    `history API returned ${response.status()}`,
  ).toBeTruthy();
  return (await response.json()) as HistoryAlert[];
}

async function readActiveAlert(
  page: import('@playwright/test').Page,
  alertIdentifier: string,
): Promise<HistoryAlert> {
  const response = await apiRequest(page, '/api/alerts/active');
  expect(
    response.ok(),
    `active alerts API returned ${response.status()}`,
  ).toBeTruthy();
  const alerts = (await response.json()) as HistoryAlert[];
  const alert = alerts.find((candidate) => candidate.id === alertIdentifier);
  expect(
    alert,
    `active alert ${alertIdentifier} was not returned`,
  ).toBeTruthy();
  return alert!;
}

test.describe('Real backend alert history qualification', () => {
  test.skip(
    !qualificationEnabled,
    'Run through npm run test:alerts:qualification',
  );
  test.setTimeout(240_000);

  test('imports once, renders exact fields, survives restart, and preserves clear tombstones', async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name !== 'chromium',
      'The isolated qualification runner owns Chromium',
    );

    const runtimeState = await readRuntimeState();
    expect(runtimeState?.managedLocalBackend).toBe(true);
    expect(runtimeState?.dataDir).toBeTruthy();
    expect(runtimeState?.logPath).toBeTruthy();
    const alertsDir = path.join(runtimeState!.dataDir, 'alerts');
    const importedPath = path.join(alertsDir, 'alert-history.json.imported');
    const sourcePath = path.join(alertsDir, 'alert-history.json');

    expect(
      fs.existsSync(importedPath),
      'legacy history source must retire after import',
    ).toBe(true);
    expect(
      fs.existsSync(sourcePath),
      'retired legacy history source must leave the load path',
    ).toBe(false);
    expect(fs.readFileSync(runtimeState!.logPath, 'utf8')).toContain(
      'legacy alert history imported into the event log; JSON history files retired',
    );

    await page.goto('/alerts/history', { waitUntil: 'domcontentloaded' });
    await expect(
      page.getByRole('heading', { name: 'Alert History' }),
    ).toBeVisible();
    const legacyRow = page
      .locator('tr')
      .filter({ hasText: 'Legacy Qualification VM' })
      .first();
    await expect(legacyRow).toContainText(
      'Legacy history import rendered from SQLite',
    );
    await expect(legacyRow).toContainText('CPU');
    await expect(legacyRow).toContainText('Qualification Node');
    await expect(legacyRow).toContainText('30m');
    await expect(
      page
        .locator('table.alert-history-responsive-table')
        .getByText('Active Overlay Node')
        .first(),
    ).toBeVisible();

    let history = await readHistory(page);
    expect(
      history.filter((alert) => alert.id === LEGACY_ALERT_ID),
    ).toHaveLength(1);
    expect(
      history.filter((alert) => alert.id === ACTIVE_ALERT_ID),
    ).toHaveLength(1);
    const importedAlert = history.find((alert) => alert.id === LEGACY_ALERT_ID);
    expect(importedAlert).toMatchObject({
      resourceName: 'Legacy Qualification VM',
      node: 'qualification-node',
      nodeDisplayName: 'Qualification Node',
      message: 'Legacy history import rendered from SQLite',
      type: 'cpu',
    });
    expect(
      Math.abs(
        Date.parse(importedAlert!.lastSeen) -
          Date.parse(importedAlert!.startTime) -
          30 * 60_000,
      ),
      'Seed timestamps may be constructed a few milliseconds apart',
    ).toBeLessThanOrEqual(100);

    const activeAlert = history.find((alert) => alert.id === ACTIVE_ALERT_ID);
    expect(activeAlert).toBeTruthy();
    const timelineResponse = await apiRequest(
      page,
      `/api/alerts/incidents?alertIdentifier=${encodeURIComponent(ACTIVE_ALERT_ID)}&started_at=${encodeURIComponent(activeAlert!.startTime)}`,
    );
    expect(
      timelineResponse.ok(),
      `timeline API returned ${timelineResponse.status()}`,
    ).toBeTruthy();
    const timeline = (await timelineResponse.json()) as {
      alertIdentifier: string;
      events: Array<{ type: string; summary: string }>;
    } | null;
    expect(
      timeline,
      'restored active alert must have a reconciled timeline',
    ).not.toBeNull();
    expect(timeline?.alertIdentifier).toBe(ACTIVE_ALERT_ID);
    expect(timeline?.events.some((event) => event.type === 'alert_fired')).toBe(
      true,
    );

    const snoozedUntil = new Date(Date.now() + 60 * 60_000).toISOString();
    const snoozeResponse = await apiRequest(page, '/api/alerts/snooze', {
      method: 'POST',
      data: { alertIdentifier: ACTIVE_ALERT_ID, until: snoozedUntil },
    });
    expect(
      snoozeResponse.ok(),
      `snooze API returned ${snoozeResponse.status()}: ${await snoozeResponse.text()}`,
    ).toBeTruthy();
    let controlledAlert = await readActiveAlert(page, ACTIVE_ALERT_ID);
    expect(controlledAlert.operationalRecord?.state).toBe('suppressed');
    expect(controlledAlert.operationalRecord?.suppression?.reason).toBe(
      'user_snooze',
    );
    expect(
      Date.parse(controlledAlert.operationalRecord!.suppression!.expiresAt!),
    ).toBe(Date.parse(snoozedUntil));

    const diagnosisResponse = await apiRequest(
      page,
      `/api/alerts/delivery-diagnosis?alertIdentifier=${encodeURIComponent(ACTIVE_ALERT_ID)}`,
    );
    expect(
      diagnosisResponse.ok(),
      `delivery diagnosis API returned ${diagnosisResponse.status()}`,
    ).toBeTruthy();
    const diagnosis = (await diagnosisResponse.json()) as {
      alertIdentifier?: string;
      status?: string;
      reason?: string;
      suppressedUntil?: string;
    };
    expect(diagnosis).toMatchObject({
      alertIdentifier: ACTIVE_ALERT_ID,
      status: 'suppressed',
      reason: 'snoozed',
    });
    expect(Date.parse(diagnosis.suppressedUntil!)).toBe(
      Date.parse(snoozedUntil),
    );

    await restartManagedLocalBackend();
    await ensureAuthenticated(page);
    controlledAlert = await readActiveAlert(page, ACTIVE_ALERT_ID);
    expect(controlledAlert.operationalRecord?.state).toBe('suppressed');
    expect(controlledAlert.operationalRecord?.suppression?.reason).toBe(
      'user_snooze',
    );

    const unsnoozeResponse = await apiRequest(page, '/api/alerts/unsnooze', {
      method: 'POST',
      data: { alertIdentifier: ACTIVE_ALERT_ID },
    });
    expect(
      unsnoozeResponse.ok(),
      `unsnooze API returned ${unsnoozeResponse.status()}: ${await unsnoozeResponse.text()}`,
    ).toBeTruthy();
    controlledAlert = await readActiveAlert(page, ACTIVE_ALERT_ID);
    expect(controlledAlert.operationalRecord?.state).toBe('open');
    expect(controlledAlert.operationalRecord?.suppression).toBeUndefined();

    const controlTimelineResponse = await apiRequest(
      page,
      `/api/alerts/incidents?alertIdentifier=${encodeURIComponent(ACTIVE_ALERT_ID)}&started_at=${encodeURIComponent(activeAlert!.startTime)}`,
    );
    expect(controlTimelineResponse.ok()).toBeTruthy();
    const controlTimeline = (await controlTimelineResponse.json()) as {
      events?: Array<{ type: string }>;
    } | null;
    expect(controlTimeline?.events?.map((event) => event.type)).toEqual(
      expect.arrayContaining(['alert_snoozed', 'alert_unsnoozed']),
    );

    await page.goto('/alerts/overview', { waitUntil: 'domcontentloaded' });
    await expect(page.getByText('Active Overlay Node').first()).toBeVisible();
    const overviewTimelineRequests: string[] = [];
    const recordOverviewTimelineRequest = (
      request: import('@playwright/test').Request,
    ) => {
      if (new URL(request.url()).pathname === '/api/alerts/incidents') {
        overviewTimelineRequests.push(request.url());
      }
    };
    page.on('request', recordOverviewTimelineRequest);
    const overviewTimelineResponsePromise = page.waitForResponse((response) => {
      const url = new URL(response.url());
      return (
        url.pathname === '/api/alerts/incidents' &&
        url.searchParams.has('alertIdentifier')
      );
    });
    await page.getByRole('button', { name: /^More: Active Overlay Node/ }).click();
    await page.getByRole('button', { name: 'Timeline' }).click();
    const overviewTimelineResponse = await overviewTimelineResponsePromise;
    const overviewTimelineURL = new URL(overviewTimelineResponse.url());
    expect(overviewTimelineURL.searchParams.get('alertIdentifier')).toBe(
      ACTIVE_ALERT_ID,
    );
    expect(overviewTimelineURL.searchParams.get('started_at')).toBe(
      activeAlert!.startTime,
    );
    const overviewTimeline = (await overviewTimelineResponse.json()) as {
      events?: Array<{ type: string; summary: string }>;
    } | null;
    expect(overviewTimeline).not.toBeNull();
    const firedSummary = overviewTimeline?.events?.find(
      (event) => event.type === 'alert_fired',
    )?.summary;
    expect(firedSummary).toBeTruthy();
    await page.waitForTimeout(250);
    page.off('request', recordOverviewTimelineRequest);
    expect(overviewTimelineRequests).toHaveLength(1);
    // The fired event repeats the alert's own message, so the row and its
    // timeline each show it once.
    await expect(page.getByText(firedSummary!, { exact: true })).toHaveCount(2);
    await expect(
      page.getByText(firedSummary!, { exact: true }).last(),
    ).toBeVisible();
    await expect(page.getByText('No incident timeline available.')).toHaveCount(
      0,
    );

    await page.setViewportSize({ width: 390, height: 844 });
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByText('Active Overlay Node').first()).toBeVisible();
    await page.getByRole('button', { name: /^More: Active Overlay Node/ }).click();
    await page.getByRole('button', { name: 'Timeline' }).click();
    // The fired event repeats the alert's own message, so the row and its
    // timeline each show it once.
    await expect(page.getByText(firedSummary!, { exact: true })).toHaveCount(2);
    await expect(
      page.getByText(firedSummary!, { exact: true }).last(),
    ).toBeVisible();
    const narrowOverflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(narrowOverflow).toBeLessThanOrEqual(1);

    await page.setViewportSize({ width: 1280, height: 720 });
    await page.goto('/alerts/history', { waitUntil: 'domcontentloaded' });

    await restartManagedLocalBackend();
    await ensureAuthenticated(page);
    await page.goto('/alerts/history', { waitUntil: 'domcontentloaded' });
    await expect(
      page
        .locator('table.alert-history-responsive-table')
        .getByText('Legacy Qualification VM'),
    ).toBeVisible();
    history = await readHistory(page);
    expect(
      history.filter((alert) => alert.id === LEGACY_ALERT_ID),
      'restart must not duplicate the imported occurrence',
    ).toHaveLength(1);

    await page.getByRole('button', { name: 'Clear All History' }).click();
    await page.getByRole('button', { name: 'Confirm Clear All History' }).click();
    await expect(page.getByText('Legacy Qualification VM')).toHaveCount(0);
    await expect(
      page
        .locator('table.alert-history-responsive-table')
        .getByText('Active Overlay Node')
        .first(),
    ).toBeVisible();
    history = await readHistory(page);
    expect(history.map((alert) => alert.id)).not.toContain(LEGACY_ALERT_ID);
    expect(history.map((alert) => alert.id)).toContain(ACTIVE_ALERT_ID);

    await restartManagedLocalBackend();
    await ensureAuthenticated(page);
    await page.goto('/alerts/history', { waitUntil: 'domcontentloaded' });
    await expect(page.getByText('Legacy Qualification VM')).toHaveCount(0);
    await expect(
      page
        .locator('table.alert-history-responsive-table')
        .getByText('Active Overlay Node')
        .first(),
    ).toBeVisible();
    history = await readHistory(page);
    expect(history.map((alert) => alert.id)).not.toContain(LEGACY_ALERT_ID);
    expect(
      history.filter((alert) => alert.id === ACTIVE_ALERT_ID),
    ).toHaveLength(1);

    await testInfo.attach('real-backend-alert-history-final.json', {
      body: Buffer.from(JSON.stringify(history, null, 2)),
      contentType: 'application/json',
    });
  });
});
