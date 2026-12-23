import { describe, expect, it, vi } from 'vitest';

import type { PatrolAutonomyLevel } from '@/api/patrol';
const offered = vi.hoisted(() => ({ value: true }));
vi.mock('@/stores/patrolAvailability', () => ({ patrolIsOffered: () => offered.value }));

import {
  getPatrolProInvestigationHandoff,
  getPatrolQueueWorkspaceDescription,
  getPatrolWatchOnlyInvestigationNudge,
  getPatrolAttentionEvidencePresentation,
  getPatrolAttentionProtectionPresentation,
  getPatrolInboxEmptyStatePresentation,
  resolvePatrolCheckReadinessState,
  getPatrolProtectionProviderLabels,
  getMonitorContextPatrolProtectionPosture,
  getPatrolReadyWorkDetail,
  getPatrolSetupIssueReason,
  getPatrolWorkspaceSetupDescription,
  getPatrolWorkspaceWorkGroups,
  isPatrolCoverageStale,
  PATROL_AUTONOMY_POLICY_PRESENTATION,
  PATROL_WORKSPACE_BUDGET_PAUSED_DESCRIPTION,
  PATROL_WORKSPACE_QUEUE_TITLE,
  PATROL_WORKSPACE_CONNECT_DESCRIPTION,
  PATROL_WORKSPACE_NEEDS_MODEL_DESCRIPTION,
  PATROL_WORKSPACE_RECONNECT_DESCRIPTION,
  PATROL_WORKSPACE_UNREACHABLE_DESCRIPTION,
  PATROL_WORKSPACE_SETUP_DESCRIPTION,
} from '../patrolControlPresentation';

describe('patrolControlPresentation', () => {
  it('describes a budget pause as spending, not a failed model check (#1789)', () => {
    expect(getPatrolWorkspaceSetupDescription('budget_exhausted')).toBe(
      PATROL_WORKSPACE_BUDGET_PAUSED_DESCRIPTION,
    );
    expect(PATROL_WORKSPACE_BUDGET_PAUSED_DESCRIPTION).not.toMatch(/tool check/);
    for (const cause of ['model_unsupported_tools', 'none', undefined, null]) {
      expect(getPatrolWorkspaceSetupDescription(cause)).toBe(PATROL_WORKSPACE_SETUP_DESCRIPTION);
    }
  });

  it('says nothing of checks without AI in a build that does not show them', () => {
    offered.value = false;
    try {
      expect(getPatrolWorkspaceSetupDescription('assistant_disabled')).toBe(
        PATROL_WORKSPACE_NEEDS_MODEL_DESCRIPTION,
      );
      for (const cause of ['assistant_disabled', 'model_unsupported_tools', undefined]) {
        expect(getPatrolWorkspaceSetupDescription(cause)).not.toMatch(/everyday checks|optional/i);
      }
    } finally {
      offered.value = true;
    }
  });

  it('asks for a model, not a model check, when no provider is connected or AI is off', () => {
    for (const cause of ['provider_not_configured', 'assistant_disabled']) {
      expect(getPatrolWorkspaceSetupDescription(cause)).toBe(PATROL_WORKSPACE_CONNECT_DESCRIPTION);
    }
    expect(PATROL_WORKSPACE_CONNECT_DESCRIPTION).not.toMatch(/tool check/);
    expect(getPatrolWorkspaceSetupDescription('provider_auth')).toBe(
      PATROL_WORKSPACE_RECONNECT_DESCRIPTION,
    );
    expect(getPatrolWorkspaceSetupDescription('provider_connection')).toBe(
      PATROL_WORKSPACE_UNREACHABLE_DESCRIPTION,
    );
    expect(PATROL_WORKSPACE_UNREACHABLE_DESCRIPTION).not.toMatch(/tool check/);
  });

  it.each([
    ['fresh', 'complete', 'Evidence current', 'Evidence current', 'success'],
    ['stale', 'complete', 'Evidence out of date', 'Evidence out of date', 'warning'],
    ['unknown', 'complete', 'Evidence recorded', undefined, 'muted'],
    ['fresh', 'partial', 'Evidence incomplete', 'Evidence incomplete', 'warning'],
    [
      'stale',
      'partial',
      'Evidence incomplete and out of date',
      'Evidence incomplete and out of date',
      'warning',
    ],
    ['unknown', 'partial', 'Evidence incomplete', 'Evidence incomplete', 'warning'],
    ['fresh', 'unavailable', 'Evidence unavailable', 'Evidence unavailable', 'muted'],
    ['stale', 'unavailable', 'Evidence unavailable', 'Evidence unavailable', 'muted'],
    ['unknown', 'unavailable', 'Evidence unavailable', 'Evidence unavailable', 'muted'],
  ] as const)(
    'presents %s/%s evidence as plain operator language',
    (freshness, completeness, detailLabel, rowLabel, tone) => {
      const presentation = getPatrolAttentionEvidencePresentation(freshness, completeness);
      expect(presentation.detailLabel).toBe(detailLabel);
      expect(presentation.rowLabel).toBe(rowLabel);
      expect(presentation.tone).toBe(tone);
    },
  );

  it('never warns about timing when the evidence source publishes no validity window', () => {
    expect(getPatrolAttentionEvidencePresentation('unknown', 'complete').tone).toBe('muted');
    expect(getPatrolAttentionEvidencePresentation('unknown', 'complete').detailLabel).not.toMatch(
      /timing/i,
    );
    expect(getPatrolAttentionEvidencePresentation('unknown', 'partial').detailLabel).not.toMatch(
      /timing/i,
    );
  });

  it('keeps meaningful protection states in rows and reserves unavailable state for detail', () => {
    expect(getPatrolAttentionProtectionPresentation('protected')).toEqual({
      detailLabel: 'Protected',
      rowLabel: 'Protected',
      tone: 'success',
    });
    expect(getPatrolAttentionProtectionPresentation('attention')).toEqual({
      detailLabel: 'Protection needs attention',
      rowLabel: 'Protection needs attention',
      tone: 'warning',
    });
    expect(getPatrolAttentionProtectionPresentation('unprotected')).toEqual({
      detailLabel: 'Not protected',
      rowLabel: 'Not protected',
      tone: 'danger',
    });
    expect(getPatrolAttentionProtectionPresentation('excluded')).toEqual({
      detailLabel: 'Excluded from coverage',
      rowLabel: 'Excluded from coverage',
      tone: 'muted',
    });
    expect(getPatrolAttentionProtectionPresentation('unknown')).toEqual({
      detailLabel: 'Protection status unavailable',
      tone: 'muted',
    });
    expect(getPatrolAttentionProtectionPresentation()).toEqual({
      detailLabel: 'Protection status unavailable',
      tone: 'muted',
    });
  });

  it('names provider protection fields instead of presenting an ambiguous value pair', () => {
    expect(
      getPatrolProtectionProviderLabels({
        jobState: 'unknown',
        historyCompleteness: 'complete',
      }),
    ).toEqual({ job: 'Job status unavailable', history: 'History: Complete' });
    expect(
      getPatrolProtectionProviderLabels({
        jobState: 'success',
        historyCompleteness: 'unknown',
      }),
    ).toEqual({ job: 'Job: Success', history: 'History unavailable' });
  });

  it('keeps the four Patrol mode options in user-facing language', () => {
    expect(PATROL_AUTONOMY_POLICY_PRESENTATION).toEqual({
      monitor: {
        label: 'Watch only',
        detail: 'Patrol checks infrastructure and reports issues only. It does not start fixes.',
        compactLabel: 'Watch only',
      },
      approval: {
        label: 'Ask first',
        detail: 'Patrol investigates and prepares fixes, but every change waits for your approval.',
        compactLabel: 'Ask first',
      },
      assisted: {
        label: 'Safe auto-fix',
        detail:
          'Patrol can run low- or medium-risk fixes allowed by policy. Higher-risk work still asks first.',
        compactLabel: 'Safe auto-fix',
      },
      full: {
        label: 'Autopilot',
        detail:
          'Patrol can act automatically within policy and still asks when approval is required.',
        compactLabel: 'Autopilot',
      },
    });
  });

  it.each([
    [
      'monitor',
      'Patrol is ready to check infrastructure and list current issues.',
      'Current Patrol issues appear here.',
    ],
    [
      'approval',
      'Patrol is ready to check, investigate, and ask before any change.',
      'Current issues, investigations, and approvals appear here.',
    ],
    [
      'assisted',
      'Patrol is ready to check, investigate, and fix safe issues when policy allows it.',
      'Current issues, fixes, and approvals appear here.',
    ],
    [
      'full',
      'Patrol is ready to check, investigate, and act automatically within your policy.',
      'Current issues, automatic work, and approvals appear here.',
    ],
  ] satisfies Array<[PatrolAutonomyLevel, string, string]>)(
    'describes %s mode without generic control-level wording',
    (autonomyLevel, currentWorkDetail, workspaceDescription) => {
      expect(PATROL_WORKSPACE_QUEUE_TITLE).toBe('What Patrol found');
      expect(getPatrolReadyWorkDetail({ autonomyLevel })).toBe(currentWorkDetail);
      expect(getPatrolQueueWorkspaceDescription({ autonomyLevel })).toBe(workspaceDescription);
    },
  );

  it('does not advertise investigation or fixes while Patrol mode is locked', () => {
    expect(getPatrolReadyWorkDetail({ autonomyLevel: 'full', autonomyLocked: true })).toBe(
      'Patrol is ready to check infrastructure and list current issues.',
    );
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'full',
        autonomyLocked: true,
      }),
    ).toBe('Current Patrol issues appear here.');
  });

  it('uses the grouped queue count when open findings exist', () => {
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'monitor',
        findingCount: 2,
        affectedResourceCount: 1,
      }),
    ).toBe(
      'Patrol found 2 issues on 1 affected resource. Open a row to review evidence and record the outcome.',
    );
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'approval',
        findingCount: 1,
        affectedResourceCount: 1,
      }),
    ).toBe(
      'Patrol found 1 issue on 1 affected resource. Open a row to review evidence, approve any change, and verify the outcome.',
    );
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'assisted',
        findingCount: 2,
        affectedResourceCount: 2,
      }),
    ).toBe(
      'Patrol found 2 issues on 2 affected resources. Open a row to see safe fixes, approval requests, and verification.',
    );
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'full',
        findingCount: 3,
        affectedResourceCount: 2,
      }),
    ).toBe(
      'Patrol found 3 issues on 2 affected resources. Open a row to see automatic actions, policy approvals, and verification.',
    );
  });

  it('includes work-type composition in the description when notable types exist', () => {
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'monitor',
        findingCount: 3,
        affectedResourceCount: 2,
        workTypeComposition: {
          total: 3,
          approval: 1,
          failed: 0,
          inProgress: 0,
          recurring: 1,
          newIssues: 1,
        },
      }),
    ).toBe(
      'Patrol found 3 issues on 2 affected resources — 1 needs approval, 1 recurring. Open a row to review evidence and record the outcome.',
    );
  });

  it('omits the composition clause when all findings are new', () => {
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'monitor',
        findingCount: 2,
        affectedResourceCount: 2,
        workTypeComposition: {
          total: 2,
          approval: 0,
          failed: 0,
          inProgress: 0,
          recurring: 0,
          newIssues: 2,
        },
      }),
    ).toBe(
      'Patrol found 2 issues on 2 affected resources. Open a row to review evidence and record the outcome.',
    );
  });

  it('does not add work-group chrome for ordinary active findings alone', () => {
    expect(
      getPatrolWorkspaceWorkGroups({
        workTypeComposition: {
          total: 1,
          approval: 0,
          failed: 0,
          inProgress: 0,
          recurring: 0,
          newIssues: 1,
        },
      }),
    ).toEqual([]);
  });

  it('groups approvals, failed checks, recurring issues, and stale protection as Patrol work', () => {
    expect(
      getPatrolWorkspaceWorkGroups({
        latestRun: {
          error_count: 1,
          resources_checked: 4,
          status: 'error',
        },
        nowMs: Date.parse('2026-06-30T15:00:00Z'),
        patrolStatus: {
          error_count: 1,
          next_patrol_at: '2026-06-30T14:05:00Z',
          running: false,
        },
        pendingApprovalCount: 2,
        workTypeComposition: {
          total: 3,
          approval: 1,
          failed: 1,
          inProgress: 0,
          recurring: 1,
          newIssues: 1,
        },
      }),
    ).toEqual([
      {
        detail: 'Approve or reject requested fixes from the issue rows.',
        id: 'approvals',
        label: '2 approvals waiting',
        tone: 'warning',
      },
      {
        detail: 'Review the failed action and verification state in the affected issue row.',
        id: 'failed-actions',
        label: '1 failed action',
        tone: 'danger',
      },
      {
        detail: 'Patrol checked 4 resources but ended with runtime issues.',
        id: 'failed-check',
        label: 'Latest check needs review',
        tone: 'danger',
      },
      {
        detail: 'Current work includes issues that reappeared after earlier resolution.',
        id: 'recurring',
        label: '1 recurring issue',
        tone: 'warning',
      },
      {
        detail:
          'Patrol has not completed a fresh full check. Run Patrol to refresh current coverage.',
        id: 'stale-protection',
        label: 'Coverage stale',
        tone: 'warning',
      },
    ]);
  });

  it('names the scoped resource instead of counting affected resources', () => {
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'monitor',
        findingCount: 2,
        affectedResourceCount: 1,
        resourceName: 'afs-web',
        workTypeComposition: {
          total: 2,
          approval: 0,
          failed: 0,
          inProgress: 0,
          recurring: 2,
          newIssues: 0,
        },
      }),
    ).toBe(
      'Patrol found 2 issues on afs-web — 2 recurring. Open a row to review evidence and record the outcome.',
    );
    // A blank name keeps the count; a scope with no open findings keeps the
    // empty queue copy.
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'monitor',
        findingCount: 2,
        affectedResourceCount: 1,
        resourceName: ' ',
      }),
    ).toBe(
      'Patrol found 2 issues on 1 affected resource. Open a row to review evidence and record the outcome.',
    );
    expect(
      getPatrolQueueWorkspaceDescription({
        autonomyLevel: 'monitor',
        findingCount: 0,
        affectedResourceCount: 0,
        resourceName: 'afs-web',
      }),
    ).toBe('Current Patrol issues appear here.');
  });

  it('leaves Patrol check health out of a resource-scoped queue', () => {
    const input: Parameters<typeof getPatrolWorkspaceWorkGroups>[0] = {
      latestRun: {
        error_count: 1,
        resources_checked: 4,
        status: 'error',
      },
      nowMs: Date.parse('2026-06-30T15:00:00Z'),
      patrolStatus: {
        error_count: 1,
        next_patrol_at: '2026-06-30T14:05:00Z',
        running: false,
      },
      pendingApprovalCount: 1,
      workTypeComposition: {
        total: 3,
        approval: 1,
        failed: 1,
        inProgress: 0,
        recurring: 1,
        newIssues: 0,
      },
    };

    expect(
      getPatrolWorkspaceWorkGroups({ ...input, resourceScoped: true }).map((group) => group.id),
    ).toEqual(['approvals', 'failed-actions', 'recurring']);
    // The same evidence without a resource scope still reports the check.
    expect(getPatrolWorkspaceWorkGroups(input).map((group) => group.id)).toEqual([
      'approvals',
      'failed-actions',
      'failed-check',
      'recurring',
      'stale-protection',
    ]);
  });

  it('treats old Patrol evidence as stale relative to the configured interval', () => {
    const nowMs = Date.parse('2026-06-30T15:00:00Z');

    expect(
      isPatrolCoverageStale({
        latestRun: { completed_at: '2026-06-28T12:00:00Z' },
        nowMs,
        patrolStatus: {
          interval_ms: 6 * 60 * 60 * 1000,
          running: false,
        },
      }),
    ).toBe(true);
    expect(
      isPatrolCoverageStale({
        latestRun: { completed_at: '2026-06-30T12:00:00Z' },
        nowMs,
        patrolStatus: {
          interval_ms: 6 * 60 * 60 * 1000,
          running: false,
        },
      }),
    ).toBe(false);
  });

  it('does not call future or running scheduled checks stale protection', () => {
    expect(
      getPatrolWorkspaceWorkGroups({
        nowMs: Date.parse('2026-06-30T13:00:00Z'),
        patrolStatus: {
          error_count: 0,
          next_patrol_at: '2026-06-30T14:05:00Z',
          running: false,
        },
      }),
    ).toEqual([]);
    expect(
      getPatrolWorkspaceWorkGroups({
        nowMs: Date.parse('2026-06-30T15:00:00Z'),
        patrolStatus: {
          error_count: 0,
          next_patrol_at: '2026-06-30T14:05:00Z',
          running: true,
        },
      }),
    ).toEqual([]);
  });

  it('surfaces monitor-context posture without reusing the Patrol empty-work labels', () => {
    expect(
      getMonitorContextPatrolProtectionPosture({
        findingCount: 0,
        latestRun: {
          error_count: 0,
          resources_checked: 4,
          status: 'healthy',
        },
        monitoredResourceCount: 4,
        nowMs: Date.parse('2026-06-30T13:00:00Z'),
        patrolStatus: {
          enabled: true,
          error_count: 0,
          findings_count: 0,
          healthy: true,
          next_patrol_at: '2026-06-30T14:05:00Z',
          resources_checked: 4,
          running: false,
          runtime_state: 'active',
        },
        pendingApprovalCount: 0,
        workTypeComposition: {
          total: 0,
          approval: 0,
          failed: 0,
          inProgress: 0,
          recurring: 0,
          newIssues: 0,
        },
      }),
    ).toEqual([
      {
        detail: 'Latest Patrol evidence is available while you review this monitor view.',
        id: 'coverage',
        label: 'Patrol checked 4 resources',
        tone: 'success',
      },
      {
        detail: 'Current Patrol findings and approvals stay in Patrol. None are waiting now.',
        id: 'open-work',
        label: 'No Patrol work waiting',
        tone: 'success',
      },
      {
        detail: 'Patrol is scheduled to check monitored resources again.',
        id: 'schedule',
        label: 'Next check scheduled',
        tone: 'info',
      },
    ]);
  });

  it('does not surface monitor-context posture without monitor resources or when Patrol has work', () => {
    const baseInput = {
      latestRun: {
        error_count: 0,
        resources_checked: 4,
        status: 'healthy',
      },
      nowMs: Date.parse('2026-06-30T13:00:00Z'),
      patrolStatus: {
        enabled: true,
        error_count: 0,
        findings_count: 0,
        healthy: true,
        next_patrol_at: '2026-06-30T14:05:00Z',
        resources_checked: 4,
        running: false,
        runtime_state: 'active',
      },
    } as const;

    expect(
      getMonitorContextPatrolProtectionPosture({
        ...baseInput,
        monitoredResourceCount: 0,
      }),
    ).toEqual([]);

    expect(
      getMonitorContextPatrolProtectionPosture({
        ...baseInput,
        findingCount: 1,
        monitoredResourceCount: 4,
      }),
    ).toEqual([]);

    expect(
      getMonitorContextPatrolProtectionPosture({
        ...baseInput,
        monitoredResourceCount: 4,
        pendingApprovalCount: 1,
      }),
    ).toEqual([]);

    expect(
      getMonitorContextPatrolProtectionPosture({
        ...baseInput,
        latestRun: {
          error_count: 1,
          resources_checked: 4,
          status: 'error',
        },
        monitoredResourceCount: 4,
      }),
    ).toEqual([]);
  });

  it('keeps setup-only issue reasons short and actionable', () => {
    expect(
      getPatrolSetupIssueReason({
        setupFindingTitle: 'Provider connection issue',
        readinessSummary: 'The selected Patrol model is a reasoning-only model family.',
      }),
    ).toBe('Provider connection issue');
    expect(
      getPatrolSetupIssueReason({
        readinessSummary:
          'The selected Patrol model is a reasoning-only model family that commonly does not emit tool calls.',
      }),
    ).toBe('Selected model cannot run Patrol tools.');
    expect(getPatrolSetupIssueReason({ triggerDisabledReason: 'Patrol is paused' })).toBe(
      'Patrol is paused',
    );
    expect(getPatrolSetupIssueReason({})).toBe('Provider settings need attention');
  });

  it('surfaces the Pulse Pro at-need handoff only for actionable active findings on plan-locked installs', () => {
    const destination = { href: '/settings/billing', external: false };
    const base = {
      autoFixLocked: true,
      commercialSurfacesHidden: false,
      upgradePromptsHidden: false,
      upgradeDestination: destination,
    };

    expect(
      getPatrolProInvestigationHandoff({ ...base, severity: 'critical', status: 'active' }),
    ).toMatchObject({
      detail: 'Pulse Pro can investigate and fix issues like this.',
      actionLabel: 'Learn about Pulse Pro',
      destination,
    });
    expect(
      getPatrolProInvestigationHandoff({ ...base, severity: 'warning', status: 'active' }),
    ).toBeDefined();

    expect(
      getPatrolProInvestigationHandoff({ ...base, severity: 'info', status: 'active' }),
    ).toBeUndefined();
    expect(
      getPatrolProInvestigationHandoff({ ...base, severity: 'critical', status: 'resolved' }),
    ).toBeUndefined();
    expect(
      getPatrolProInvestigationHandoff({
        ...base,
        autoFixLocked: false,
        severity: 'critical',
        status: 'active',
      }),
    ).toBeUndefined();
    expect(
      getPatrolProInvestigationHandoff({
        ...base,
        commercialSurfacesHidden: true,
        severity: 'critical',
        status: 'active',
      }),
    ).toBeUndefined();
  });

  it('keeps the at-need capability line but drops the upgrade action when upgrade prompts are hidden', () => {
    const handoff = getPatrolProInvestigationHandoff({
      autoFixLocked: true,
      commercialSurfacesHidden: false,
      upgradePromptsHidden: true,
      upgradeDestination: { href: '/settings/billing', external: false },
      severity: 'critical',
      status: 'active',
    });
    expect(handoff).toMatchObject({
      detail: 'Pulse Pro can investigate and fix issues like this.',
    });
    expect(handoff).not.toHaveProperty('actionLabel');
    expect(handoff).not.toHaveProperty('destination');
  });

  it('nudges unlocked Watch only installs toward Ask first on actionable findings', () => {
    const nudge = getPatrolWatchOnlyInvestigationNudge({
      autoFixLocked: false,
      autonomyLevel: 'monitor',
      severity: 'critical',
      status: 'active',
    });
    expect(nudge).toEqual({
      detail:
        'Watch only reports issues without preparing fixes. In Ask first mode, Patrol investigates and queues each fix for your approval.',
      actionLabel: 'Switch to Ask first',
    });
    expect(
      getPatrolWatchOnlyInvestigationNudge({
        autoFixLocked: false,
        autonomyLevel: 'monitor',
        severity: 'warning',
        status: 'active',
      }),
    ).toBeDefined();
  });

  it('keeps the Ask first nudge out of locked installs, non-monitor modes, and non-actionable findings', () => {
    const base = {
      autoFixLocked: false,
      autonomyLevel: 'monitor' as PatrolAutonomyLevel,
      severity: 'critical',
      status: 'active',
    };
    expect(getPatrolWatchOnlyInvestigationNudge({ ...base, autoFixLocked: true })).toBeUndefined();
    expect(
      getPatrolWatchOnlyInvestigationNudge({ ...base, autonomyLevel: 'approval' }),
    ).toBeUndefined();
    expect(
      getPatrolWatchOnlyInvestigationNudge({ ...base, autonomyLevel: undefined }),
    ).toBeUndefined();
    expect(getPatrolWatchOnlyInvestigationNudge({ ...base, severity: 'info' })).toBeUndefined();
    expect(getPatrolWatchOnlyInvestigationNudge({ ...base, severity: undefined })).toBeUndefined();
    expect(getPatrolWatchOnlyInvestigationNudge({ ...base, status: 'resolved' })).toBeUndefined();
  });
});

describe('resolvePatrolCheckReadinessState and getPatrolInboxEmptyStatePresentation', () => {
  it('distinguishes setup_required, off, checking, failed, stale, pending_first_check, and ready', () => {
    const nowMs = Date.parse('2026-12-02T12:00:00Z');
    expect(
      resolvePatrolCheckReadinessState({ patrolEnabled: false, setupRequired: true, nowMs }),
    ).toBe('setup_required');
    expect(
      resolvePatrolCheckReadinessState({ patrolEnabled: false, setupRequired: false, nowMs }),
    ).toBe('off');
    expect(
      resolvePatrolCheckReadinessState({
        patrolEnabled: true,
        setupRequired: false,
        checking: true,
        nowMs,
      }),
    ).toBe('checking');
    expect(
      resolvePatrolCheckReadinessState({
        patrolEnabled: true,
        setupRequired: false,
        latestRun: { error_count: 1, status: 'error' },
        nowMs,
      }),
    ).toBe('failed');
    expect(
      resolvePatrolCheckReadinessState({
        patrolEnabled: true,
        setupRequired: false,
        latestRun: { error_count: 0, status: 'healthy', completed_at: '2026-11-28T12:00:00Z' },
        nowMs,
      }),
    ).toBe('stale');
    expect(
      resolvePatrolCheckReadinessState({ patrolEnabled: true, setupRequired: false, nowMs }),
    ).toBe('pending_first_check');
    expect(
      resolvePatrolCheckReadinessState({
        patrolEnabled: true,
        setupRequired: false,
        latestRun: { error_count: 0, status: 'healthy' },
        nowMs,
      }),
    ).toBe('pending_first_check');
    expect(
      resolvePatrolCheckReadinessState({
        patrolEnabled: true,
        setupRequired: false,
        latestRun: { error_count: 0, status: 'healthy', completed_at: 'not-a-date' },
        nowMs,
      }),
    ).toBe('pending_first_check');
    expect(
      resolvePatrolCheckReadinessState({
        patrolEnabled: true,
        setupRequired: false,
        latestRun: { error_count: 0, status: 'healthy', completed_at: '2026-12-03T12:00:00Z' },
        nowMs,
      }),
    ).toBe('pending_first_check');
    expect(
      resolvePatrolCheckReadinessState({
        patrolEnabled: true,
        setupRequired: false,
        latestRun: {
          error_count: 0,
          status: 'healthy',
          resources_checked: 1,
          completed_at: '2026-12-02T11:30:00Z',
        },
        nowMs,
      }),
    ).toBe('ready');

    expect(
      resolvePatrolCheckReadinessState({
        patrolEnabled: true,
        setupRequired: false,
        latestRun: {
          status: 'healthy',
          error_count: 0,
          resources_checked: 0,
          completed_at: '2026-12-02T11:30:00Z',
        },
        patrolStatus: { running: false, resources_checked: 12 },
        nowMs,
      }),
    ).toBe('uncovered');

    for (const nonReady of [
      'setup_required',
      'off',
      'pending_first_check',
      'uncovered',
      'checking',
      'failed',
      'stale',
    ] as const) {
      const pres = getPatrolInboxEmptyStatePresentation(nonReady);
      expect(pres.trustworthyCalm).toBe(false);
      expect(pres.heading).toBe('No items in your Inbox');
    }
    expect(getPatrolInboxEmptyStatePresentation('ready')).toEqual({
      trustworthyCalm: true,
      heading: 'Nothing needs you right now',
      detail: 'No active issues found.',
    });
  });
});

it('keeps the last observed filesystem visible in an empty Inbox', () => {
  const observation = '/fixture-disk on lab-host is 99% full.';
  const latestRun = {
    status: 'observations' as const,
    resources_checked: 1,
    error_count: 0,
    findings_summary: observation,
    completed_at: '2026-12-03T09:00:00Z',
  };
  const state = resolvePatrolCheckReadinessState({
    latestRun,
    patrolEnabled: true,
    setupRequired: false,
    nowMs: Date.parse('2026-12-03T09:01:00Z'),
  });
  expect(getPatrolInboxEmptyStatePresentation(state)).toMatchObject({
    trustworthyCalm: false,
    detail: observation,
  });
});
