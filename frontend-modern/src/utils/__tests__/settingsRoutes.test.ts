import { describe, expect, it } from 'vitest';
import { requiresSettingsAccess } from '../settingsRoutes';

describe('requiresSettingsAccess', () => {
  it.each([
    '/settings',
    '/settings/',
    '/settings/updates',
    '/settings/security?tab=auth',
    '/patrol',
    '/patrol/',
    '/patrol/protection',
    '/patrol?tab=watch',
    '/patrol#overview',
    '/alerts/thresholds',
    '/alerts/destinations',
    '/alerts/destinations?tab=webhooks',
    '/alerts/schedule',
  ])('returns true for restricted route %s', (route) => {
    expect(requiresSettingsAccess(route)).toBe(true);
  });

  it.each([
    '/',
    '/summary',
    '/software-updates',
    '/proxmox/overview',
    '/map',
    '/alerts',
    '/alerts/',
    '/alerts/overview',
    '/alerts/overview/active',
    '/alerts/history',
    '/alerts/history/item-1',
    '/patrol-extra',
    '/settings-help',
  ])('returns false for monitoring-reachable route %s', (route) => {
    expect(requiresSettingsAccess(route)).toBe(false);
  });
});
