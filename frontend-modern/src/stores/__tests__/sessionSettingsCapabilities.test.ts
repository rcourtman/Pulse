import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  sessionCanAccessAlertConfiguration,
  sessionCanAccessAlertDestinations,
  sessionCanAccessAlertPolicyConfiguration,
  sessionCanApplySystemUpdates,
  sessionCanApproveActions,
  sessionCanDiscoverNodes,
  sessionCanEditOperatorStateRemediation,
  sessionCanManageDocker,
  sessionCanManageDockerPortChecks,
  sessionCanManageNotificationQueue,
  sessionCanReadAvailabilitySettings,
  sessionCanReadInfrastructureSettings,
  sessionCanReadNotificationHealth,
  sessionCanReadSystemSettings,
  sessionCanRunPatrol,
  sessionCanWriteAlertPolicy,
  sessionCanWriteOrgSettings,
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

  it('gates org-settings writes, Docker management, and Docker port check offers on admin capabilities and token scopes', async () => {
    vi.resetModules();
    const fresh = await import('@/stores/sessionSettingsCapabilities');
    expect(fresh.sessionCanWriteOrgSettings()).toBe(true);
    expect(fresh.sessionCanManageDocker()).toBe(true);
    expect(fresh.sessionCanManageDockerPortChecks()).toBe(true);

    // Non-admin browser/proxy viewer
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({ infrastructureRead: false, availabilityRead: false }),
    });
    expect(sessionCanWriteOrgSettings()).toBe(false);
    expect(sessionCanManageDocker()).toBe(false);
    expect(sessionCanManageDockerPortChecks()).toBe(false);

    // Instance admin / org manager browser session
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({ infrastructureRead: true, availabilityRead: true }),
    });
    expect(sessionCanWriteOrgSettings()).toBe(true);
    expect(sessionCanManageDocker()).toBe(true);
    expect(sessionCanManageDockerPortChecks()).toBe(true);

    // monitoring:read API token
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read'],
      settingsCapabilities: capabilities({ infrastructureRead: false, availabilityRead: false }),
    });
    expect(sessionCanWriteOrgSettings()).toBe(false);
    expect(sessionCanManageDocker()).toBe(false);
    expect(sessionCanManageDockerPortChecks()).toBe(false);

    // settings:read-only API token (can read suggestions, cannot apply or manage Docker/agents)
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: capabilities({ infrastructureRead: true, availabilityRead: true }),
    });
    expect(sessionCanWriteOrgSettings()).toBe(false);
    expect(sessionCanManageDocker()).toBe(false);
    expect(sessionCanManageDockerPortChecks()).toBe(false);

    // settings:write-only API token (can delete agents, cannot GET port suggestions without settings:read)
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['settings:write'],
      settingsCapabilities: capabilities({ infrastructureRead: false, availabilityRead: false }),
    });
    expect(sessionCanWriteOrgSettings()).toBe(true);
    expect(sessionCanManageDocker()).toBe(false);
    expect(sessionCanManageDockerPortChecks()).toBe(false);

    // settings:read + settings:write API token
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['settings:read', 'settings:write'],
      settingsCapabilities: capabilities({ infrastructureRead: true, availabilityRead: true }),
    });
    expect(sessionCanWriteOrgSettings()).toBe(true);
    expect(sessionCanManageDocker()).toBe(false);
    expect(sessionCanManageDockerPortChecks()).toBe(true);

    // docker:manage API token
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'docker:manage'],
      settingsCapabilities: capabilities({ infrastructureRead: false, availabilityRead: false }),
    });
    expect(sessionCanWriteOrgSettings()).toBe(false);
    expect(sessionCanManageDocker()).toBe(true);
    expect(sessionCanManageDockerPortChecks()).toBe(false);

    // Wildcard token and auth-free installs pass all three gates
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['*'],
      settingsCapabilities: capabilities({ infrastructureRead: true, availabilityRead: true }),
    });
    expect(sessionCanWriteOrgSettings()).toBe(true);
    expect(sessionCanManageDocker()).toBe(true);
    expect(sessionCanManageDockerPortChecks()).toBe(true);

    syncSessionPresentationPolicy({ requiresAuth: false, settingsCapabilities: undefined });
    expect(sessionCanWriteOrgSettings()).toBe(true);
    expect(sessionCanManageDocker()).toBe(true);
    expect(sessionCanManageDockerPortChecks()).toBe(true);
  });

  it('gates alert policy, notification destinations, health reads, and instance-admin queue actions by role and token scope', async () => {
    vi.resetModules();
    const fresh = await import('@/stores/sessionSettingsCapabilities');
    expect(fresh.sessionCanWriteAlertPolicy()).toBe(true);
    expect(fresh.sessionCanAccessAlertPolicyConfiguration()).toBe(true);
    expect(fresh.sessionCanAccessAlertDestinations()).toBe(true);
    expect(fresh.sessionCanAccessAlertConfiguration()).toBe(true);
    expect(fresh.sessionCanReadNotificationHealth()).toBe(true);
    expect(fresh.sessionCanManageNotificationQueue()).toBe(true);

    // Non-admin browser/proxy viewer
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: false,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(false);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(false);
    expect(sessionCanAccessAlertDestinations()).toBe(false);
    expect(sessionCanAccessAlertConfiguration()).toBe(false);
    expect(sessionCanReadNotificationHealth()).toBe(false);
    expect(sessionCanManageNotificationQueue()).toBe(false);

    // Non-admin RBAC alert operator (write on alerts, without RequireOrgManager):
    // can mutate alert policy and open Thresholds/Schedule, but cannot access
    // notification destinations, health, or queue management.
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: true,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(true);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(true);
    expect(sessionCanAccessAlertDestinations()).toBe(false);
    expect(sessionCanAccessAlertConfiguration()).toBe(true);
    expect(sessionCanReadNotificationHealth()).toBe(false);
    expect(sessionCanManageNotificationQueue()).toBe(false);

    // Org manager browser session: can configure alerts and read org notification health,
    // but cannot mutate the instance-shared notification queue (RequireAdmin).
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({
        infrastructureRead: true,
        discoveryRead: false,
        alertPolicyWrite: true,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(true);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(true);
    expect(sessionCanAccessAlertDestinations()).toBe(true);
    expect(sessionCanAccessAlertConfiguration()).toBe(true);
    expect(sessionCanReadNotificationHealth()).toBe(true);
    expect(sessionCanManageNotificationQueue()).toBe(false);

    // Instance admin browser session
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({
        infrastructureRead: true,
        discoveryRead: true,
        alertPolicyWrite: true,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(true);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(true);
    expect(sessionCanAccessAlertDestinations()).toBe(true);
    expect(sessionCanAccessAlertConfiguration()).toBe(true);
    expect(sessionCanReadNotificationHealth()).toBe(true);
    expect(sessionCanManageNotificationQueue()).toBe(true);

    // monitoring:read API token
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read'],
      settingsCapabilities: capabilities({
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: false,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(false);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(false);
    expect(sessionCanAccessAlertDestinations()).toBe(false);
    expect(sessionCanAccessAlertConfiguration()).toBe(false);
    expect(sessionCanReadNotificationHealth()).toBe(false);
    expect(sessionCanManageNotificationQueue()).toBe(false);

    // monitoring:read + monitoring:write API token (can mutate policy actions on Overview/History,
    // stays off settings:read-gated config tabs)
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'monitoring:write'],
      settingsCapabilities: capabilities({
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: true,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(true);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(false);
    expect(sessionCanAccessAlertDestinations()).toBe(false);
    expect(sessionCanAccessAlertConfiguration()).toBe(false);
    expect(sessionCanReadNotificationHealth()).toBe(false);
    expect(sessionCanManageNotificationQueue()).toBe(false);

    // settings:read API token
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: capabilities({
        infrastructureRead: true,
        discoveryRead: false,
        alertPolicyWrite: false,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(false);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(true);
    expect(sessionCanAccessAlertDestinations()).toBe(true);
    expect(sessionCanAccessAlertConfiguration()).toBe(true);
    expect(sessionCanReadNotificationHealth()).toBe(true);
    expect(sessionCanManageNotificationQueue()).toBe(false);

    // settings:write-only API token (can read notification health and manage queue, cannot open settings:read tabs)
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['settings:write'],
      settingsCapabilities: capabilities({
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: false,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(false);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(false);
    expect(sessionCanAccessAlertDestinations()).toBe(false);
    expect(sessionCanAccessAlertConfiguration()).toBe(false);
    expect(sessionCanReadNotificationHealth()).toBe(true);
    expect(sessionCanManageNotificationQueue()).toBe(true);

    // wildcard token and auth-free installs pass all gates
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['*'],
      settingsCapabilities: capabilities({
        infrastructureRead: true,
        discoveryRead: true,
        alertPolicyWrite: true,
      }),
    });
    expect(sessionCanWriteAlertPolicy()).toBe(true);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(true);
    expect(sessionCanAccessAlertDestinations()).toBe(true);
    expect(sessionCanAccessAlertConfiguration()).toBe(true);
    expect(sessionCanReadNotificationHealth()).toBe(true);
    expect(sessionCanManageNotificationQueue()).toBe(true);

    syncSessionPresentationPolicy({ requiresAuth: false, settingsCapabilities: undefined });
    expect(sessionCanWriteAlertPolicy()).toBe(true);
    expect(sessionCanAccessAlertPolicyConfiguration()).toBe(true);
    expect(sessionCanAccessAlertDestinations()).toBe(true);
    expect(sessionCanAccessAlertConfiguration()).toBe(true);
    expect(sessionCanReadNotificationHealth()).toBe(true);
    expect(sessionCanManageNotificationQueue()).toBe(true);
  });

  it('mirrors SetOperatorStateRemediationAuthority for browser/proxy sessions vs monitoring:write tokens', () => {
    // Non-admin browser/proxy viewer (no actionApprove)
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({ actionApprove: false, infrastructureRead: false }),
    });
    expect(sessionCanEditOperatorStateRemediation()).toBe(false);

    // Org manager without actionApprove
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({ actionApprove: false, infrastructureRead: true }),
    });
    expect(sessionCanEditOperatorStateRemediation()).toBe(false);

    // Admin or RBAC user with actionApprove
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({ actionApprove: true }),
    });
    expect(sessionCanEditOperatorStateRemediation()).toBe(true);

    // API token with monitoring:write passes even when actionApprove is false
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'monitoring:write'],
      settingsCapabilities: capabilities({ actionApprove: false }),
    });
    expect(sessionCanEditOperatorStateRemediation()).toBe(true);

    // API token without monitoring:write is refused
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read'],
      settingsCapabilities: capabilities({ actionApprove: true }),
    });
    expect(sessionCanEditOperatorStateRemediation()).toBe(false);

    // Auth-free install passes
    syncSessionPresentationPolicy({ requiresAuth: false, settingsCapabilities: undefined });
    expect(sessionCanEditOperatorStateRemediation()).toBe(true);
  });

  it('mirrors RequireAdmin + settings:write for sessionCanApplySystemUpdates', () => {
    // Instance admin browser/proxy session
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({ systemSettingsRead: true, discoveryRead: true }),
    });
    expect(sessionCanApplySystemUpdates()).toBe(true);

    // Org-scoped manager (can manage org infrastructure, not instance server updates)
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({ infrastructureRead: true, systemSettingsRead: false }),
    });
    expect(sessionCanApplySystemUpdates()).toBe(false);

    // Non-admin viewer
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: capabilities({ systemSettingsRead: false }),
    });
    expect(sessionCanApplySystemUpdates()).toBe(false);

    // settings:read-only API token can read update plans but cannot POST /api/updates/apply
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: capabilities({ systemSettingsRead: true }),
    });
    expect(sessionCanReadSystemSettings()).toBe(true);
    expect(sessionCanApplySystemUpdates()).toBe(false);

    // settings:write or wildcard API token passes
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['settings:read', 'settings:write'],
      settingsCapabilities: capabilities({ systemSettingsRead: true }),
    });
    expect(sessionCanApplySystemUpdates()).toBe(true);

    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['*'],
      settingsCapabilities: capabilities({ systemSettingsRead: true }),
    });
    expect(sessionCanApplySystemUpdates()).toBe(true);

    // Auth-free install passes
    syncSessionPresentationPolicy({ requiresAuth: false, settingsCapabilities: undefined });
    expect(sessionCanApplySystemUpdates()).toBe(true);
  });
});
