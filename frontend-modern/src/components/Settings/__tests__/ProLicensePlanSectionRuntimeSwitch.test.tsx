import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import type { Component } from 'solid-js';
import { ProLicensePlanSection } from '../ProLicensePlanSection';

const baseMismatchProps = () => ({
  activationSuccessSummary: null,
  commercialMigrationNotice: null,
  commercialPlanModel: { summary: [], details: [] },
  currentPlanSummary: {
    title: 'Pulse Pro',
    body: 'Pro license is active on the community runtime.',
    badgeClass: '',
    statusLabel: 'Active',
    unlockedFeaturesLabel: 'Included',
    unlockedFeatures: [],
    includedExtras: [],
    supplementalBadges: ['Pro runtime missing'],
    privateRuntimeAction: {
      actionLabel: 'Open Pulse Pro downloads',
      actionUrl: 'https://pulserelay.pro/download.html',
    },
  },
  entitlements: null,
  grandfatheredPriceNotice: null,
  hasLicenseDetails: true,
  loading: false,
  onReload: () => {},
  planComparisonSummary: { cards: [], action: null },
  planSelectionPrompt: null,
  planStatus: null,
  purchaseActivationNotice: null,
  purchaseActivationAction: null,
});

const renderInRouter = (component: Component) => {
  render(() => (
    <Router>
      <Route path="/" component={component} />
    </Router>
  ));
};

describe('ProLicensePlanSection in-app Pro runtime switch', () => {
  afterEach(() => cleanup());

  it('offers one-click in-place switch and shows progress and error states', () => {
    const onSwitch = vi.fn();
    renderInRouter(() => (
      <ProLicensePlanSection
        {...baseMismatchProps()}
        proRuntimeSwitchState={{
          info: {
            available: true,
            currentVersion: '6.8.0',
            version: '6.8.0',
            installInPlace: true,
          },
          loading: false,
          loadError: null,
          switching: false,
          status: null,
          error: null,
          onRefresh: () => {},
          onSwitch,
        }}
      />
    ));

    expect(screen.getByText('Switch this install to Pulse Pro')).toBeTruthy();
    expect(screen.getByText('v6.8.0')).toBeTruthy();
    const button = screen.getByRole('button', { name: 'Switch to Pulse Pro' });
    fireEvent.click(button);
    expect(onSwitch).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('link', { name: 'Open Pulse Pro downloads' })).toBeTruthy();
  });

  it('renders live switch progress bar while switching', () => {
    renderInRouter(() => (
      <ProLicensePlanSection
        {...baseMismatchProps()}
        proRuntimeSwitchState={{
          info: {
            available: true,
            currentVersion: '6.8.0',
            version: '6.8.0',
            installInPlace: true,
          },
          loading: false,
          loadError: null,
          switching: true,
          status: {
            status: 'extracting',
            progress: 40,
            message: 'Extracting update...',
            updatedAt: '2026-11-20T23:00:00Z',
          },
          error: null,
          onRefresh: () => {},
          onSwitch: () => {},
        }}
      />
    ));

    expect(screen.getByText('Extracting update...')).toBeTruthy();
    expect(screen.getByText('40%')).toBeTruthy();
    // Each step is announced, not each percent.
    expect(screen.getByText('Extracting update...').getAttribute('role')).toBe('status');
    expect(screen.getByText('40%').closest('[role="status"]')).toBeNull();
    const progress = screen.getByRole('progressbar');
    expect(progress.getAttribute('aria-valuenow')).toBe('40');
    const button = screen.getByRole('button', { name: 'Switching to Pulse Pro...' });
    expect((button as HTMLButtonElement).disabled).toBe(true);
  });

  it('renders digest-pinned Docker switch commands without exposing secret keys', () => {
    const refresh = vi.fn();
    const digest = 'sha256:' + 'cd'.repeat(32);
    const pinnedRef = `registry.pulserelay.pro/pulse/pulse-pro@${digest}`;
    renderInRouter(() => (
      <ProLicensePlanSection
        {...baseMismatchProps()}
        onReload={refresh}
        proRuntimeSwitchState={{
          info: {
            available: true,
            currentVersion: '6.8.0',
            version: '6.8.0',
            installInPlace: false,
            docker: {
              version: '6.8.0',
              image: 'registry.pulserelay.pro/pulse/pulse-pro',
              imageDigest: digest,
              loginCommand:
                "printf '%s' '<activation-key>' | docker login registry.pulserelay.pro -u 'lic_123' --password-stdin",
              composePullCommand: `PULSE_IMAGE='${pinnedRef}' docker compose pull`,
              composeUpCommand: `PULSE_IMAGE='${pinnedRef}' docker compose up -d`,
            },
          },
          loading: false,
          loadError: null,
          switching: false,
          status: null,
          error: null,
          onRefresh: () => {},
          onSwitch: () => {},
        }}
      />
    ));

    expect(screen.getByText('Switch this container to Pulse Pro')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Plans' }));
    expect(refresh).toHaveBeenCalledOnce();
    expect(screen.getByText(`PULSE_IMAGE='${pinnedRef}' docker compose pull`)).toBeTruthy();
    expect(screen.getByText(`PULSE_IMAGE='${pinnedRef}' docker compose up -d`)).toBeTruthy();
    expect(
      screen.getByText("docker login registry.pulserelay.pro --username 'lic_123'"),
    ).toBeTruthy();
    expect(screen.queryByText(/--password-stdin/)).toBeNull();
    const retrieve = screen.getByRole('link', { name: 'Get an activation key' });
    expect(retrieve.getAttribute('href')).toBe('https://pulserelay.pro/retrieve-license');
    expect(screen.getByTestId('pro-docker-switch-login').contains(retrieve)).toBe(true);

    // A community container has never signed in to the registry, so sign-in is
    // the first step, not a fallback after a refused pull. The image is saved
    // in .env before the pull, or a later plain `docker compose up -d` would
    // put the container back on the community image.
    const stepIds = Array.from(
      document.querySelectorAll('[data-testid^="pro-docker-switch-"]'),
    ).map((element) => element.getAttribute('data-testid'));
    expect(stepIds).toEqual([
      'pro-docker-switch-login',
      'pro-docker-switch-env',
      'pro-docker-switch-pull',
      'pro-docker-switch-up',
    ]);
    expect(screen.getByText('1. Sign in to the Pulse Pro registry')).toBeTruthy();
    expect(screen.getByText('2. Save the Pulse Pro image in .env')).toBeTruthy();
    expect(screen.getByText(`PULSE_IMAGE=${pinnedRef}`)).toBeTruthy();
    expect(screen.getByText(/puts this container back on the community image/)).toBeTruthy();
    expect(screen.queryByText(/If the pull is denied/)).toBeNull();
  });

  it('keeps the sign-in step when the broker login command is not recognised', () => {
    const digest = 'sha256:' + 'cd'.repeat(32);
    const pinnedRef = `registry.pulserelay.pro/pulse/pulse-pro@${digest}`;
    renderInRouter(() => (
      <ProLicensePlanSection
        {...baseMismatchProps()}
        proRuntimeSwitchState={{
          info: {
            available: true,
            currentVersion: '6.8.0',
            version: '6.8.0',
            installInPlace: false,
            docker: {
              version: '6.8.0',
              image: 'registry.pulserelay.pro/pulse/pulse-pro',
              imageDigest: digest,
              loginCommand: 'docker login somewhere-else.example -u ppk_live_secret',
              composePullCommand: `PULSE_IMAGE='${pinnedRef}' docker compose pull`,
              composeUpCommand: `PULSE_IMAGE='${pinnedRef}' docker compose up -d`,
            },
          },
          loading: false,
          loadError: null,
          switching: false,
          status: null,
          error: null,
          onRefresh: () => {},
          onSwitch: () => {},
        }}
      />
    ));

    expect(screen.getByText('1. Sign in to the Pulse Pro registry')).toBeTruthy();
    expect(screen.getByText(/sign-in command on the Pulse Pro downloads page/)).toBeTruthy();
    expect(screen.queryByText(/ppk_live_secret/)).toBeNull();
    expect(screen.getByText('3. Pull the Pulse Pro image')).toBeTruthy();
  });

  it('renders tailored refusal copy and retry option when switch is unavailable', () => {
    const onRefresh = vi.fn();
    renderInRouter(() => (
      <ProLicensePlanSection
        {...baseMismatchProps()}
        proRuntimeSwitchState={{
          info: {
            available: false,
            reason: 'unavailable',
            currentVersion: '6.8.0',
            installInPlace: false,
          },
          loading: false,
          loadError: null,
          switching: false,
          status: null,
          error: null,
          onRefresh,
          onSwitch: () => {},
        }}
      />
    ));

    expect(screen.getByText(/Could not reach the Pulse Pro download service/)).toBeTruthy();
    const retryBtn = screen.getByRole('button', { name: 'Check again' });
    fireEvent.click(retryBtn);
    expect(onRefresh).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('link', { name: 'Open Pulse Pro downloads' })).toBeTruthy();
  });

  it('explains older_release refusal without offering an in-place button', () => {
    renderInRouter(() => (
      <ProLicensePlanSection
        {...baseMismatchProps()}
        proRuntimeSwitchState={{
          info: {
            available: false,
            reason: 'older_release',
            currentVersion: '6.9.0',
            version: '6.8.0',
            installInPlace: false,
          },
          loading: false,
          loadError: null,
          switching: false,
          status: null,
          error: null,
          onRefresh: () => {},
          onSwitch: () => {},
        }}
      />
    ));

    expect(screen.getByText(/older than this install/i)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Switch to Pulse Pro' })).toBeNull();
  });
});
