import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const DAY = 24 * 60 * 60 * 1000;
const [patrolCount, setPatrolCount] = createSignal(0);
const [readOnly, setReadOnly] = createSignal(false);
const mocks = vi.hoisted(() => ({
  now: 1_800_000_000_000,
  delivering: false,
  canChange: true,
  canSetUpNotifications: true,
  simpleStart: true,
  navigate: vi.fn(),
}));
vi.mock('@solidjs/router', () => ({
  A: (props: { href: string; children: unknown }) => (
    <a href={props.href}>{props.children as never}</a>
  ),
  useNavigate: () => mocks.navigate,
}));
vi.mock('@/utils/relativeTimeClock', () => ({ useRelativeTimeNow: () => () => mocks.now }));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    activationState: () => 'pending_review',
    notificationDeliveryEnabled: () => mocks.delivering,
  }),
}));
vi.mock('@/features/alerts/notificationSetup/notificationSetupModel', () => ({
  NOTIFICATION_SETUP_PATH: '/alerts/overview?setup=notifications',
  canSetUpNotifications: () => mocks.canSetUpNotifications,
}));
vi.mock('@/stores/sessionSettingsCapabilities', () => ({
  sessionCanApplySystemUpdates: () => mocks.canChange,
}));
vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyIsReadOnly: () => readOnly(),
}));
vi.mock('@/features/patrol/patrolPresence', () => ({
  countPatrolNeedsYou: () => patrolCount(),
}));
vi.mock('@/utils/featureReleases', () => ({
  isFeatureAvailable: (feature: string) => feature !== 'simpleStart' || mocks.simpleStart,
}));

import { SettingsAPI } from '@/api/settings';
import { updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import { reloadAdditionAnswers } from '../additionOffers';
import { ExtrasSettingsCard } from '../ExtrasSettingsCard';
import { NextAddition } from '../NextAddition';

const show = () => {
  cleanup();
  render(() => <NextAddition />);
  return screen.queryByTestId('next-addition')?.textContent ?? '';
};

describe('Offering a new install one extra at a time', () => {
  beforeEach(() => {
    localStorage.clear();
    reloadAdditionAnswers();
    setPatrolCount(0);
    setReadOnly(false);
    Object.assign(mocks, {
      now: 1_800_000_000_000,
      delivering: false,
      canChange: true,
      canSetUpNotifications: true,
      simpleStart: true,
    });
    mocks.navigate.mockReset();
    vi.spyOn(Date, 'now').mockImplementation(() => mocks.now);
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: false, summary: false } });
  });
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('offers messages first, then one page a day as each is put off', () => {
    expect(show()).toContain('Get told when something breaks');
    expect(screen.getByRole('link', { name: 'Set up' })).toHaveAttribute(
      'href',
      '/alerts/overview?setup=notifications',
    );
    fireEvent.click(screen.getByRole('button', { name: /^Not now/ }));
    expect(screen.queryByTestId('next-addition')).toBeNull();
    // A reload does not bring it back.
    reloadAdditionAnswers();
    expect(show()).toBe('');

    mocks.now += DAY;
    expect(show()).toContain('Patrol');
    fireEvent.click(screen.getByRole('button', { name: 'Not now: Patrol' }));
    mocks.now += DAY;
    expect(show()).toContain('Summary');
    fireEvent.click(screen.getByRole('button', { name: 'Not now: Summary' }));
    mocks.now += DAY;
    expect(show()).toBe('');
  });

  it('does not offer messages to somebody who cannot set them up', () => {
    mocks.canSetUpNotifications = false;
    expect(show()).toContain('Patrol');
  });

  it('pauses the Patrol offer for actionable findings without advancing or answering it', () => {
    mocks.delivering = true;
    expect(show()).toContain('Patrol');
    setPatrolCount(1);
    expect(screen.queryByTestId('next-addition')).toBeNull();
    setPatrolCount(2);
    expect(screen.queryByTestId('next-addition')).toBeNull();
    expect(localStorage.getItem('pulse-next-addition')).toBeNull();
    setPatrolCount(0);
    expect(screen.getByRole('button', { name: 'Add Patrol' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Not now: Patrol' }));
    setPatrolCount(1);
    setPatrolCount(0);
    expect(screen.queryByTestId('next-addition')).toBeNull();
    mocks.now += DAY;
    expect(show()).toContain('Summary');
  });

  it('keeps notification setup available while Patrol has a finding', () => {
    setPatrolCount(1);
    expect(show()).toContain('Get told when something breaks');
    expect(screen.getByRole('link', { name: 'Set up' })).toHaveAttribute(
      'href',
      '/alerts/overview?setup=notifications',
    );
  });

  it('honors read-only presentation even when the account can add pages', () => {
    mocks.delivering = true;
    setReadOnly(true);
    expect(show()).toBe('');
    setReadOnly(false);
    expect(screen.getByRole('button', { name: 'Add Patrol' })).toBeVisible();
    setReadOnly(true);
    expect(screen.queryByTestId('next-addition')).toBeNull();
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: true, summary: false } });
    expect(screen.queryByTestId('next-addition')).toBeNull();
    setReadOnly(false);
    expect(screen.getByRole('button', { name: 'Add Summary' })).toBeVisible();
    expect(localStorage.getItem('pulse-next-addition')).toBeNull();
  });

  it('adds the page and opens it, and says nothing more that day', async () => {
    mocks.delivering = true;
    const save = vi.spyOn(SettingsAPI, 'updateSystemSettings').mockResolvedValue();
    vi.spyOn(SettingsAPI, 'getRuntimeDisplay').mockResolvedValue({
      addedPages: { patrol: true, summary: false },
    });
    expect(show()).toContain('Patrol');
    fireEvent.click(screen.getByRole('button', { name: 'Add Patrol' }));
    await waitFor(() => expect(mocks.navigate).toHaveBeenCalledWith('/patrol'));
    expect(save).toHaveBeenCalledWith({ addedPages: { patrol: true } });
    expect(screen.queryByTestId('next-addition')).toBeNull();
  });

  it('stays away from installs already in use, held builds and people who cannot add', () => {
    mocks.canChange = false;
    expect(show()).toBe('');
    mocks.canChange = true;
    mocks.simpleStart = false;
    expect(show()).toBe('');
    mocks.simpleStart = true;
    updateRuntimeDisplayFromResponse({});
    expect(show()).toBe('');
  });

  it('lists every page in Settings, whatever was put off', async () => {
    const save = vi.spyOn(SettingsAPI, 'updateSystemSettings').mockResolvedValue();
    vi.spyOn(SettingsAPI, 'getRuntimeDisplay').mockResolvedValue({
      addedPages: { patrol: false, summary: true },
    });
    render(() => <ExtrasSettingsCard />);
    const summary = screen.getByRole('button', { name: 'Show Summary' });
    expect(summary).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(summary);
    expect(save).toHaveBeenCalledWith({ addedPages: { summary: true } });
    await waitFor(() => expect(summary).toHaveAttribute('aria-pressed', 'true'));
    expect(screen.getByRole('button', { name: 'Show Patrol' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
  });
});
