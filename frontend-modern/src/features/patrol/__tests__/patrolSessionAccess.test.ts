import { afterEach, describe, expect, it } from 'vitest';

import type { SecurityStatusSettingsCapabilities } from '@/types/config';
import { syncSessionCapabilities } from '@/stores/sessionCapabilities';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import {
  sessionCanActOnPatrolActions,
  sessionCanInvestigatePatrolFindings,
  sessionCanManagePatrolObjectives,
  sessionCanManagePatrolSettings,
  sessionCanManagePatrolSuppressionRules,
  sessionCanOpenInfrastructureFromPatrol,
  sessionCanOpenPatrolSettingsLinks,
  sessionCanReadPatrolAutonomy,
  sessionCanReadPatrolSettings,
  sessionCanTriagePatrolFindings,
  sessionCanTriggerPatrolRun,
  sessionCanWritePatrolFindingNotes,
} from '../patrolSessionAccess';

function makeSettingsCapabilities(
  overrides: Partial<SecurityStatusSettingsCapabilities> = {},
): SecurityStatusSettingsCapabilities {
  return {
    infrastructureRead: false,
    availabilityRead: false,
    pulseIntelligenceRead: false,
    diagnosticsRead: false,
    systemLogsRead: false,
    reportingRead: false,
    systemSettingsRead: false,
    patrolRun: false,
    discoveryRead: false,
    actionApprove: false,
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
  };
}

function resetSessionState() {
  syncSessionCapabilities({ sessionCapabilities: { demoMode: false }, tokenScopes: undefined });
  syncSessionPresentationPolicy({
    presentationPolicy: {
      demoMode: false,
      readOnly: false,
      hideCommercial: false,
      hideUpgrade: false,
    },
  });
  syncSessionSettingsCapabilities({
    requiresAuth: false,
    settingsCapabilities: undefined,
    tokenScopes: undefined,
  });
}

describe('patrolSessionAccess', () => {
  afterEach(() => {
    resetSessionState();
  });

  it('grants full editable access on an auth-free non-demo install', () => {
    resetSessionState();

    expect(sessionCanReadPatrolSettings()).toBe(true);
    expect(sessionCanOpenPatrolSettingsLinks()).toBe(true);
    expect(sessionCanReadPatrolAutonomy()).toBe(true);
    expect(sessionCanManagePatrolSettings()).toBe(true);
    expect(sessionCanTriggerPatrolRun()).toBe(true);
    expect(sessionCanManagePatrolObjectives()).toBe(true);
    expect(sessionCanManagePatrolSuppressionRules()).toBe(true);
    expect(sessionCanTriagePatrolFindings()).toBe(true);
    expect(sessionCanWritePatrolFindingNotes()).toBe(true);
    expect(sessionCanInvestigatePatrolFindings()).toBe(true);
    expect(sessionCanActOnPatrolActions()).toBe(true);
    expect(sessionCanOpenInfrastructureFromPatrol()).toBe(true);
  });

  it('keeps truthful Patrol reads while withholding mutations and settings links in read-only demo mode', () => {
    syncSessionCapabilities({ sessionCapabilities: { demoMode: true }, tokenScopes: undefined });
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    syncSessionSettingsCapabilities({
      requiresAuth: false,
      settingsCapabilities: undefined,
      tokenScopes: undefined,
    });

    expect(sessionCanReadPatrolSettings()).toBe(true);
    expect(sessionCanReadPatrolAutonomy()).toBe(true);
    expect(sessionCanOpenPatrolSettingsLinks()).toBe(false);
    expect(sessionCanManagePatrolSettings()).toBe(false);
    expect(sessionCanTriggerPatrolRun()).toBe(false);
    expect(sessionCanManagePatrolObjectives()).toBe(false);
    expect(sessionCanManagePatrolSuppressionRules()).toBe(false);
    expect(sessionCanTriagePatrolFindings()).toBe(false);
    expect(sessionCanWritePatrolFindingNotes()).toBe(false);
    expect(sessionCanInvestigatePatrolFindings()).toBe(false);
    expect(sessionCanActOnPatrolActions()).toBe(false);
    expect(sessionCanOpenInfrastructureFromPatrol()).toBe(false);
  });

  it('withholds admin-only reads, writes, links, and rule/objective mutations from non-admin viewers', () => {
    syncSessionCapabilities({ sessionCapabilities: { demoMode: false }, tokenScopes: undefined });
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: false,
      },
    });
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: makeSettingsCapabilities(),
    });

    expect(sessionCanReadPatrolSettings()).toBe(false);
    expect(sessionCanOpenPatrolSettingsLinks()).toBe(false);
    expect(sessionCanReadPatrolAutonomy()).toBe(false);
    expect(sessionCanManagePatrolSettings()).toBe(false);
    expect(sessionCanTriggerPatrolRun()).toBe(false);
    expect(sessionCanManagePatrolObjectives()).toBe(false);
    expect(sessionCanManagePatrolSuppressionRules()).toBe(false);
    // Signed-in non-admin viewers keep finding triage (acknowledge/resolve/snooze/dismiss without note)
    // while note writes, investigations, action approvals, and suppression rules stay withheld.
    expect(sessionCanTriagePatrolFindings()).toBe(true);
    expect(sessionCanWritePatrolFindingNotes()).toBe(false);
    expect(sessionCanInvestigatePatrolFindings()).toBe(false);
    expect(sessionCanActOnPatrolActions()).toBe(false);
    expect(sessionCanOpenInfrastructureFromPatrol()).toBe(false);
  });

  it('preserves org-manager suppression-rule and infrastructure access while withholding instance-admin Patrol controls', () => {
    syncSessionCapabilities({ sessionCapabilities: { demoMode: false }, tokenScopes: undefined });
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: false,
      },
    });
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: makeSettingsCapabilities({
        infrastructureRead: true,
        availabilityRead: true,
        reportingRead: true,
      }),
    });

    expect(sessionCanReadPatrolSettings()).toBe(false);
    expect(sessionCanOpenPatrolSettingsLinks()).toBe(false);
    expect(sessionCanReadPatrolAutonomy()).toBe(false);
    expect(sessionCanManagePatrolSettings()).toBe(false);
    expect(sessionCanTriggerPatrolRun()).toBe(false);
    expect(sessionCanManagePatrolObjectives()).toBe(false);
    expect(sessionCanManagePatrolSuppressionRules()).toBe(true);
    expect(sessionCanTriagePatrolFindings()).toBe(true);
    expect(sessionCanWritePatrolFindingNotes()).toBe(false);
    expect(sessionCanInvestigatePatrolFindings()).toBe(false);
    expect(sessionCanActOnPatrolActions()).toBe(false);
    expect(sessionCanOpenInfrastructureFromPatrol()).toBe(true);
  });

  it('withholds Patrol finding and rule mutations from API tokens that lack ai:execute', () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: false,
      },
    });
    syncSessionCapabilities({
      sessionCapabilities: { demoMode: false },
      tokenScopes: ['settings:read', 'monitoring:read'],
    });
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      tokenScopes: ['settings:read', 'monitoring:read'],
      settingsCapabilities: makeSettingsCapabilities({
        infrastructureRead: true,
        pulseIntelligenceRead: true,
        actionApprove: false,
      }),
    });

    expect(sessionCanReadPatrolSettings()).toBe(true);
    expect(sessionCanOpenPatrolSettingsLinks()).toBe(true);
    expect(sessionCanOpenInfrastructureFromPatrol()).toBe(true);
    expect(sessionCanManagePatrolObjectives()).toBe(false);
    expect(sessionCanManagePatrolSuppressionRules()).toBe(false);
    expect(sessionCanTriagePatrolFindings()).toBe(false);
    expect(sessionCanWritePatrolFindingNotes()).toBe(false);
    expect(sessionCanInvestigatePatrolFindings()).toBe(false);
    expect(sessionCanActOnPatrolActions()).toBe(false);
  });

  it('distinguishes settings:read tokens from settings:write + ai:execute tokens', () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: false,
      },
    });

    // Token with settings:read + ai:execute but no settings:write
    syncSessionCapabilities({
      sessionCapabilities: { demoMode: false },
      tokenScopes: ['settings:read', 'ai:execute'],
    });
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      tokenScopes: ['settings:read', 'ai:execute'],
      settingsCapabilities: makeSettingsCapabilities({
        infrastructureRead: true,
        pulseIntelligenceRead: true,
        patrolRun: true,
        discoveryRead: false,
        actionApprove: true,
      }),
    });

    expect(sessionCanReadPatrolSettings()).toBe(true);
    expect(sessionCanOpenPatrolSettingsLinks()).toBe(true);
    expect(sessionCanReadPatrolAutonomy()).toBe(false);
    expect(sessionCanManagePatrolSettings()).toBe(false);
    expect(sessionCanTriggerPatrolRun()).toBe(true);
    expect(sessionCanManagePatrolObjectives()).toBe(true);
    expect(sessionCanManagePatrolSuppressionRules()).toBe(true);

    // Token with settings:read + settings:write + ai:execute
    syncSessionCapabilities({
      sessionCapabilities: { demoMode: false },
      tokenScopes: ['settings:read', 'settings:write', 'ai:execute'],
    });
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      tokenScopes: ['settings:read', 'settings:write', 'ai:execute'],
      settingsCapabilities: makeSettingsCapabilities({
        infrastructureRead: true,
        pulseIntelligenceRead: true,
        patrolRun: true,
        discoveryRead: true,
        actionApprove: true,
      }),
    });

    expect(sessionCanReadPatrolSettings()).toBe(true);
    expect(sessionCanReadPatrolAutonomy()).toBe(true);
    expect(sessionCanManagePatrolSettings()).toBe(true);
    expect(sessionCanTriggerPatrolRun()).toBe(true);
  });

  it('fails closed when requiresAuth is true and settingsCapabilities is absent', () => {
    syncSessionCapabilities({ sessionCapabilities: { demoMode: false }, tokenScopes: undefined });
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: false,
      },
    });
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: undefined,
    });

    expect(sessionCanReadPatrolSettings()).toBe(false);
    expect(sessionCanOpenPatrolSettingsLinks()).toBe(false);
    expect(sessionCanReadPatrolAutonomy()).toBe(false);
    expect(sessionCanManagePatrolSettings()).toBe(false);
    expect(sessionCanTriggerPatrolRun()).toBe(false);
    expect(sessionCanManagePatrolObjectives()).toBe(false);
    expect(sessionCanManagePatrolSuppressionRules()).toBe(false);
    expect(sessionCanOpenInfrastructureFromPatrol()).toBe(false);
  });
});
