import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test as base } from '@playwright/test';

import { createAuthenticatedStorageState } from './helpers';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const RESOURCE_ID = 'pbs-active';
const PBS_JOB_HEALTH_EVIDENCE = [
  {
    id: 'backup:task-history:fast:vm/100',
    family: 'backup',
    store: 'fast',
    confidence: 'direct-task-match',
    evidenceSource: 'pbs-task-history',
    evidenceScope: 'task-history',
    'last-run-state': 'OK',
    'last-run-upid': 'UPID:backup:1',
    'last-run-endtime': 1776717000,
    freshness: {
      observedAt: '2026-04-20T21:30:00Z',
      state: 'observed',
    },
    posture: 'healthy',
  },
  {
    id: 'prune:partial',
    family: 'prune',
    store: 'archive',
    confidence: 'partial-permission',
    evidenceSource: 'pbs-partial-read',
    evidenceScope: 'partial-read',
    freshness: {
      observedAt: '2026-04-20T21:30:00Z',
      state: 'partial',
    },
    posture: 'unknown',
    postureReason: 'PBS token cannot read prune job configuration.',
    error: 'permission denied',
  },
  {
    id: 'verify:task-history:fast:truncated',
    family: 'verify',
    store: 'fast',
    confidence: 'bounded-task-history-truncated',
    evidenceSource: 'pbs-task-history',
    evidenceScope: 'partial-read',
    freshness: {
      observedAt: '2026-04-20T21:30:00Z',
      state: 'partial',
    },
    posture: 'unknown',
    error: 'bounded task history query was truncated',
  },
];

type WorkerFixtures = {
  authStorageStatePath: string;
};

const test = base.extend<{}, WorkerFixtures>({
  storageState: async ({ authStorageStatePath }, use) => {
    await use(authStorageStatePath);
  },
  authStorageStatePath: [
    async ({ browser }, use, workerInfo) => {
      const storageStatePath = path.resolve(
        __dirname,
        '..',
        '..',
        'tmp',
        'playwright-auth',
        `pbs-active-tasks-${workerInfo.project.name}-${workerInfo.parallelIndex}.json`,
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

test.use({ serviceWorkers: 'block' });

test.describe('PBS active tasks', () => {
  test.setTimeout(180_000);

  test('surfaces running PBS tasks and job evidence from a backup datastore', async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith('mobile-'),
      'Desktop runtime proof',
    );

    await page.addInitScript(() => {
      class FakeWebSocket {
        static CONNECTING = 0;
        static OPEN = 1;
        static CLOSING = 2;
        static CLOSED = 3;

        readonly url: string;
        readyState = FakeWebSocket.CLOSED;
        onopen: ((event: Event) => void) | null = null;
        onclose:
          | ((event: {
              code?: number;
              reason?: string;
              wasClean?: boolean;
            }) => void)
          | null = null;
        onerror: ((event: Event) => void) | null = null;
        onmessage: ((event: MessageEvent) => void) | null = null;

        constructor(url: string) {
          this.url = url;
          queueMicrotask(() => {
            this.onclose?.({
              code: 1006,
              reason: 'e2e websocket disabled',
              wasClean: false,
            });
          });
        }

        close() {
          this.readyState = FakeWebSocket.CLOSED;
        }

        send() {}

        addEventListener() {}

        removeEventListener() {}
      }

      // @ts-expect-error Playwright init script runs in the browser context.
      window.WebSocket = FakeWebSocket;
    });

    await page.route('**/api/resources**', async (route) => {
      const requestUrl = new URL(route.request().url());

      if (requestUrl.pathname === '/api/resources') {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            data: [
              {
                id: RESOURCE_ID,
                type: 'pbs',
                name: 'pbs-active',
                displayName: 'PBS Active',
                platformId: RESOURCE_ID,
                platformType: 'proxmox-pbs',
                sourceType: 'api',
                sources: ['pbs'],
                status: 'online',
                lastSeen: '2026-04-20T22:30:00Z',
                canonicalIdentity: {
                  displayName: 'PBS Active',
                  hostname: 'pbs-active.lab.local',
                  platformId: RESOURCE_ID,
                },
                pbs: {
                  instanceId: RESOURCE_ID,
                  hostname: 'pbs-active.lab.local',
                  version: '3.4-1',
                  uptimeSeconds: 86400,
                  datastoreCount: 2,
                  datastores: [{ name: 'fast' }, { name: 'archive' }],
                  backupJobCount: 2,
                  syncJobCount: 1,
                  verifyJobCount: 1,
                  jobHealthEvidenceCount: 3,
                  backupJobs: [
                    {
                      id: 'backup-nightly',
                      store: 'fast',
                      type: 'vm',
                      vmid: '100',
                      lastBackup: '2026-04-20T00:00:00Z',
                      nextRun: '2026-04-21T00:00:00Z',
                      status: 'running',
                      error: '',
                    },
                    {
                      id: 'backup-weekly',
                      store: 'archive',
                      type: 'ct',
                      vmid: '200',
                      lastBackup: '2026-04-19T00:00:00Z',
                      nextRun: '2026-04-26T00:00:00Z',
                      status: 'ok',
                      error: '',
                    },
                  ],
                  syncJobs: [
                    {
                      id: 'sync-remote',
                      store: 'fast',
                      remote: 'offsite',
                      status: 'queued',
                      lastSync: '2026-04-20T12:00:00Z',
                      nextRun: '2026-04-20T23:00:00Z',
                      error: '',
                    },
                  ],
                  verifyJobs: [
                    {
                      id: 'verify-1',
                      store: 'fast',
                      status: 'ok',
                      lastVerify: '2026-04-20T01:00:00Z',
                      nextRun: '2026-04-21T01:00:00Z',
                      error: '',
                    },
                  ],
                  jobHealthEvidence: PBS_JOB_HEALTH_EVIDENCE,
                  connectionHealth: 'online',
                },
              },
            ],
            meta: {
              page: 1,
              limit: 100,
              total: 1,
              totalPages: 1,
            },
          }),
        });
        return;
      }

      await route.continue();
    });

    await page.goto('/proxmox/backups', { waitUntil: 'domcontentloaded' });
    await page.getByRole('button', { name: 'Expand details for PBS Active · datastore fast' }).click();
    await page.getByRole('button', { name: 'Show server' }).click();
    await page.getByTestId('resource-technical-details').locator('summary').click();

    const serviceSection = page.getByTestId('resource-service-details-section');
    await expect(serviceSection).toContainText('2 datastores · 2 active tasks');
    await serviceSection.getByRole('button', { name: 'Show service' }).click();
    await expect(
      serviceSection.getByText('Active tasks', { exact: true }),
    ).toBeVisible();

    await serviceSection.getByRole('button', { name: 'Show jobs' }).click();
    await expect(serviceSection.getByText('Jobs', { exact: true }).locator('..')).toHaveText(/Jobs\s*4$/);
    await expect(serviceSection.getByText('Active', { exact: true }).locator('..')).toHaveText(/Active\s*2$/);
    const activeTasks = page.getByTestId('pbs-active-tasks');
    await expect(activeTasks).toBeVisible();
    await expect(activeTasks.getByText('Backup backup-nightly')).toBeVisible();
    await expect(activeTasks.getByText('fast · VM 100')).toBeVisible();
    await expect(activeTasks.getByText('Running')).toBeVisible();
    await expect(activeTasks.getByText('Sync sync-remote')).toBeVisible();
    await expect(activeTasks.getByText('fast · Remote offsite')).toBeVisible();
    await expect(activeTasks.getByText('Queued')).toBeVisible();

    const evidence = page.getByTestId('pbs-job-health-evidence');
    await expect(evidence).toBeVisible();
    await expect(evidence.getByText('Job health evidence')).toBeVisible();
    await expect(evidence.getByText('3 evidence records')).toBeVisible();
    await expect(
      evidence.getByText('Observed backup task history'),
    ).toBeVisible();
    await expect(evidence.getByText('Partial PBS read')).toBeVisible();
    await expect(evidence.getByText('Partial read').first()).toBeVisible();
    await expect(evidence.getByText('Permission gap')).toBeVisible();
    await expect(evidence.getByText('Task history truncated')).toBeVisible();
    await expect(evidence.getByText(/scheduled backup/i)).toHaveCount(0);

    await evidence.scrollIntoViewIfNeeded();
    await evidence.screenshot({
      path: testInfo.outputPath('pbs-active-tasks.png'),
    });
  });
});
