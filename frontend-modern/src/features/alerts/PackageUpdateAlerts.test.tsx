import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, expect, it, vi } from 'vitest';
import { PackageUpdateAlerts } from './PackageUpdateAlerts';
import {
  buildAlertsConfigurationPayload,
  readAlertsConfigurationSnapshot,
} from './alertsConfigurationModel';
import type { AlertConfig } from '@/types/alerts';

const build = vi.hoisted(() => ({ development: true }));
vi.mock('@/utils/featureReleases', () => ({
  isFeatureAvailable: (name: string) => name === 'softwareUpdates' && build.development,
}));

afterEach(cleanup);

it('preserves saved minima and sends explicit off only in development', () => {
  const save = (value?: number) =>
    buildAlertsConfigurationPayload({
      snapshot: readAlertsConfigurationSnapshot({ packageUpdateMinimum: value } as AlertConfig),
      rawOverridesConfig: {},
    }).alertConfig;
  expect(save()?.packageUpdateMinimum).toBe(0);
  expect(save(7)?.packageUpdateMinimum).toBe(7);
  build.development = false;
  try {
    expect(save(7)).not.toHaveProperty('packageUpdateMinimum');
  } finally {
    build.development = true;
  }
});

it('saves the security choice and keeps it off by default', () => {
  const save = (config: Partial<AlertConfig>) =>
    buildAlertsConfigurationPayload({
      snapshot: readAlertsConfigurationSnapshot(config as AlertConfig),
      rawOverridesConfig: {},
    }).alertConfig;
  expect(save({})?.securityUpdateAlerts).toBe(false);
  expect(save({ securityUpdateAlerts: true })?.securityUpdateAlerts).toBe(true);
  const change = vi.fn();
  render(() => (
    <PackageUpdateAlerts
      minimum={0}
      security={false}
      disabled={false}
      onChange={vi.fn()}
      onSecurityChange={change}
    />
  ));
  fireEvent.click(screen.getByRole('checkbox', { name: 'Any security update' }));
  expect(change).toHaveBeenCalledWith(true);
});

it('shows custom minima without allowing a read-only edit', () => {
  const change = vi.fn();
  render(() => (
    <PackageUpdateAlerts
      minimum={7}
      security
      disabled
      onChange={change}
      onSecurityChange={change}
    />
  ));
  const select = screen.getByRole('combobox', {
    name: 'Package updates per machine',
  }) as HTMLSelectElement;
  expect(select.value).toBe('7');
  expect(select.disabled).toBe(true);
  fireEvent.input(select, { target: { value: '5' } });
  expect(change).not.toHaveBeenCalled();
});
