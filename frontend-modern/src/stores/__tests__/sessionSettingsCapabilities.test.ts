import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  sessionCanApproveActions,
  sessionCanDiscoverNodes,
  sessionCanReadAvailabilitySettings,
  sessionCanReadInfrastructureSettings,
  sessionCanReadSystemSettings,
  sessionCanRunPatrol,
  sessionSettingsCapabilities,
  sessionCanReadRelaySettings,
  syncSessionSettingsCapabilities,
} from '@/stores/sessionSettingsCapabilities';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { SecurityStatusSettingsCapabilities } from '@/types/config';

function capabilities(
  overrides: Partial<SecurityStatusSettingsCapabilities>,
): SecurityStatusSettingsCapabilities {
  return {
    infrastructureRead: false,
    systemSettingsRead: false,
    apiAccessRead: false,
    apiAccessWrite: false,
    authenticationRead: false,
    authenticationWrite: false,
    singleSignOnRead: false,
    singleSignOnWrite: false,
    roles: false,
    users: false,
    auditLog: false,
    auditWebhooksRead: false,
    auditWebhooksWrite: false,
    relayRead: false,
    relayWrite: false,
    billingAdmin: false,
    ...overrides,
  } as SecurityStatusSettingsCapabilities;
}

describe('sessionSettingsCapabilities', () => {
  beforeEach(() => {
    syncSessionSettingsCapabilities(null);
  });

  it('keeps infrastructure links available until the capability set resolves', async () => {
    // The signals live at module scope and every other case resolves them, so
    // the pre-bootstrap state is only observable through a fresh module.
    vi.resetModules();
    const fresh = await import('@/stores/sessionSettingsCapabilities');

    expect(fresh.sessionSettingsCapabilitiesResolved()).toBe(false);
    expect(fresh.sessionSettingsCapabilities()).toBeNull();
    // Fail open while unresolved: an admin must not flicker through the
    // restricted copy if the bootstrap fetch is in flight or has failed.
    expect(fresh.sessionCanReadInfrastructureSettings()).toBe(true);
  });

  it('reports infrastructure read access for an admin session', () => {
    syncSessionSettingsCapabilities({
      settingsCapabilities: capabilities({ infrastructureRead: true }),
    });

    expect(sessionCanReadInfrastructureSettings()).toBe(true);
    expect(sessionSettingsCapabilities()?.infrastructureRead).toBe(true);
  });

  it('withholds infrastructure read access for a viewer session', () => {
    syncSessionSettingsCapabilities({
      settingsCapabilities: capabilities({ infrastructureRead: false }),
    });

    expect(sessionCanReadInfrastructureSettings()).toBe(false);
  });

  it('treats a security status without settingsCapabilities as no access', () => {
    syncSessionSettingsCapabilities({ settingsCapabilities: undefined });

    expect(sessionSettingsCapabilities()).toBeNull();
    expect(sessionCanReadInfrastructureSettings()).toBe(false);
  });

  it('is published by the shared presentation-policy sync used at bootstrap', () => {
    // useAppRuntimeState resolves /api/security/status through
    // syncSessionPresentationPolicy on mount; piggybacking there is what makes
    // the capability available to surfaces that never mount Settings.
    syncSessionPresentationPolicy({
      settingsCapabilities: capabilities({ infrastructureRead: true }),
    });

    expect(sessionCanReadInfrastructureSettings()).toBe(true);

    syncSessionPresentationPolicy({
      settingsCapabilities: capabilities({ infrastructureRead: false }),
    });

    expect(sessionCanReadInfrastructureSettings()).toBe(false);
  });

  it('offers the availability settings only where Settings would open them', () => {
    // Resolved with nothing granted, on an install that signs people in.
    expect(sessionCanReadAvailabilitySettings()).toBe(false);

    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: capabilities({ availabilityRead: true }),
    });
    expect(sessionCanReadAvailabilitySettings()).toBe(true);

    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: capabilities({ availabilityRead: false, infrastructureRead: true }),
    });
    expect(sessionCanReadAvailabilitySettings()).toBe(false);

    // A status with no capabilities grants nothing, as in Settings itself.
    syncSessionSettingsCapabilities({ requiresAuth: false, settingsCapabilities: undefined });
    expect(sessionCanReadAvailabilitySettings()).toBe(false);
  });

  it('keeps the availability settings on offer until the session resolves', async () => {
    vi.resetModules();
    const fresh = await import('@/stores/sessionSettingsCapabilities');

    expect(fresh.sessionCanReadAvailabilitySettings()).toBe(true);
  });

  it('offers a Patrol run only where the run route accepts the session', () => {
    expect(sessionCanRunPatrol()).toBe(false);

    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: capabilities({ patrolRun: true }),
    });
    expect(sessionCanRunPatrol()).toBe(true);

    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: capabilities({ patrolRun: false, systemSettingsRead: true }),
    });
    expect(sessionCanRunPatrol()).toBe(false);
  });

  it('lets an auth-free install start a Patrol run without capabilities', () => {
    // RequireAdmin leaves routes open when no authentication is configured,
    // and security status then carries no capability set at all.
    syncSessionPresentationPolicy({ requiresAuth: false, settingsCapabilities: undefined });
    expect(sessionCanRunPatrol()).toBe(true);

    syncSessionPresentationPolicy({ settingsCapabilities: capabilities({}) });
    expect(sessionCanRunPatrol()).toBe(false);
  });

  it('keeps relay settings to sessions the relay route admits', () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: { relayRead: false } as never,
    });
    expect(sessionCanReadRelaySettings()).toBe(false);

    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: { relayRead: true } as never,
    });
    expect(sessionCanReadRelaySettings()).toBe(true);

    syncSessionSettingsCapabilities({ requiresAuth: false });
    expect(sessionCanReadRelaySettings()).toBe(true);
  });

  it('gates system settings, discovery, and action approval to sessions those routes admit', () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: capabilities({
        infrastructureRead: true,
        systemSettingsRead: false,
        discoveryRead: false,
        actionApprove: false,
      }),
    });
    expect(sessionCanReadInfrastructureSettings()).toBe(true);
    expect(sessionCanReadSystemSettings()).toBe(false);
    expect(sessionCanDiscoverNodes()).toBe(false);
    expect(sessionCanApproveActions()).toBe(false);

    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: capabilities({
        systemSettingsRead: true,
        discoveryRead: true,
        actionApprove: true,
      }),
    });
    expect(sessionCanReadSystemSettings()).toBe(true);
    expect(sessionCanDiscoverNodes()).toBe(true);
    expect(sessionCanApproveActions()).toBe(true);

    syncSessionSettingsCapabilities({ requiresAuth: false });
    expect(sessionCanReadSystemSettings()).toBe(true);
    expect(sessionCanDiscoverNodes()).toBe(true);
    expect(sessionCanApproveActions()).toBe(true);
  });
});
