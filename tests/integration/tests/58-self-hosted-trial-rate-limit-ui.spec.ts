import { expect, test, type Page } from '@playwright/test';
import { ensureAuthenticated } from './helpers';

const FREE_SELF_HOSTED_ENTITLEMENTS = {
  capabilities: [],
  limits: [],
  subscription_state: 'active',
  upgrade_reasons: [],
  tier: 'free',
  trial_eligible: false,
};

const SELF_HOSTED_SECURITY_STATUS = {
  hasAuthentication: true,
  hideLocalLogin: false,
  ssoProviders: [],
  sessionCapabilities: {
    demoMode: false,
  },
  presentationPolicy: {
    demoMode: false,
    readOnly: false,
    hideCommercial: false,
    hideUpgrade: true,
  },
  settingsCapabilities: {
    apiAccessRead: true,
    authenticationRead: true,
    singleSignOnRead: true,
    roles: true,
    users: true,
    auditLog: true,
    auditWebhooksRead: true,
    relayRead: true,
    relayWrite: true,
    // The server sends this for every instance administrator.
    systemSettingsRead: true,
  },
};

async function mockFreeSelfHostedCommercialPosture(page: Page) {
  await page.route('**/api/security/status', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(SELF_HOSTED_SECURITY_STATUS),
    });
  });

  await page.route('**/api/license/runtime-capabilities', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        capabilities: [],
        limits: [],
        hosted_mode: false,
      }),
    });
  });

  for (const path of ['commercial-posture', 'entitlements']) {
    await page.route(`**/api/license/${path}`, async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(FREE_SELF_HOSTED_ENTITLEMENTS),
      });
    });
  }
}

test.describe.serial('Self-hosted paid prompt visibility', () => {
  test('keeps paid-only navigation and trial CTAs out of the default self-hosted UI', async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith('mobile-'),
      'Desktop-only settings navigation coverage',
    );

    await ensureAuthenticated(page);
    await mockFreeSelfHostedCommercialPosture(page);

    await page.goto('/settings/security-roles');

    await expect(page.getByRole('heading', { level: 1, name: 'Roles' })).toBeVisible();
    await expect(page.getByText('Custom Roles (Pro)')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Remote Access' })).toHaveCount(0);
    // Workplace Settings previews and Plans & Billing stay discoverable in
    // Settings on Community installs without nagging or trial CTAs.
    await expect(page.getByRole('button', { name: 'Roles' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Users' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Audit Log' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Audit Webhooks' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Plans & Billing' })).toBeVisible();
    await expect(page.getByRole('link', { name: /upgrade to pro/i })).toHaveCount(0);
    await expect(page.getByRole('button', { name: /start free trial/i })).toHaveCount(0);
    await expect(page.getByRole('button', { name: /start trial/i })).toHaveCount(0);
    await expect(page.getByText(/free 14-day trial/i)).toHaveCount(0);
    await expect(page.getByText(/open hosted handoff/i)).toHaveCount(0);
    await page.screenshot({
      path: testInfo.outputPath('free-default-settings.png'),
      fullPage: true,
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.getByRole('heading', { level: 1, name: 'Roles' })).toBeVisible();
    await page.screenshot({
      path: testInfo.outputPath('free-default-settings-narrow.png'),
      fullPage: true,
    });
  });

  test('offers Pro on the Plans & Billing page of a free install', async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith('mobile-'),
      'Desktop-only settings navigation coverage',
    );

    await ensureAuthenticated(page);
    await mockFreeSelfHostedCommercialPosture(page);
    await page.goto('/settings/pulse-intelligence/billing/plan');

    await expect(page.getByRole('heading', { name: 'Plans & Billing' }).first()).toBeVisible();
    await expect(page.getByRole('button', { name: 'Plans & Billing' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Pulse Pro plan' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Upgrade to Pulse Pro' }).first()).toBeVisible();
    await page.screenshot({
      path: testInfo.outputPath('free-explicit-billing-route.png'),
      fullPage: true,
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.getByRole('heading', { name: 'Plans & Billing' }).first()).toBeVisible();
    await page.screenshot({
      path: testInfo.outputPath('free-explicit-billing-route-narrow.png'),
      fullPage: true,
    });
  });
});
