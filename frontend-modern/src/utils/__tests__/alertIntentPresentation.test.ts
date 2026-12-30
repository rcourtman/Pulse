import { describe, expect, it } from 'vitest';

import type {
  AlertIntentPolicyDocument,
  AlertIntentPolicyPreview,
} from '@/api/alertIntentPolicies';
import type { Resource } from '@/types/resource';
import {
  buildAlertIntentResourceOptions,
  countAlertIntentResourceOverrides,
  formatAlertIntentError,
  formatAlertIntentPolicySource,
  formatIntentDuration,
  formatIntentPreviewReason,
  formatIntentPreviewTimestamp,
  getAlertIntentPolicySummary,
  getAlertIntentPreviewPresentation,
  getAlertIntentSignalLabel,
  isAlertIntentRevisionConflict,
  listAlertIntentResourceOverrides,
  resolveAlertIntentDefaults,
  summarizeAlertIntentRule,
} from '@/utils/alertIntentPresentation';

describe('alertIntentPresentation', () => {
  it('formats durations cleanly across seconds, minutes, hours, and days', () => {
    expect(formatIntentDuration(0)).toBe('0s');
    expect(formatIntentDuration(-5)).toBe('0s');
    expect(formatIntentDuration(30)).toBe('30s');
    expect(formatIntentDuration(60)).toBe('1m');
    expect(formatIntentDuration(90)).toBe('1m 30s');
    expect(formatIntentDuration(245)).toBe('4m 5s');
    expect(formatIntentDuration(3600)).toBe('1h');
    expect(formatIntentDuration(5400)).toBe('1h 30m');
    expect(formatIntentDuration(3665)).toBe('1h 1m 5s');
    expect(formatIntentDuration(86400)).toBe('1d');
    expect(formatIntentDuration(90000)).toBe('1d 1h');
    expect(formatIntentDuration(90120)).toBe('1d 1h 2m');
  });

  it('rejects invalid and Go zero-time timestamps and builds UTC titles for valid ones', () => {
    expect(formatIntentPreviewTimestamp(undefined)).toBeNull();
    expect(formatIntentPreviewTimestamp('')).toBeNull();
    expect(formatIntentPreviewTimestamp('0001-01-01T00:00:00Z')).toBeNull();
    expect(formatIntentPreviewTimestamp('not-a-date')).toBeNull();

    const formatted = formatIntentPreviewTimestamp('2026-12-06T14:00:00Z');
    expect(formatted).not.toBeNull();
    expect(formatted?.raw).toBe('2026-12-06T14:00:00Z');
    expect(formatted?.utcTitle).toBe('2026-12-06 14:00:00 UTC');
  });

  it('maps preview reasons and handles empty implicit reasons without a leading separator', () => {
    expect(formatIntentPreviewReason('grace_period', true)).toBe('Wait applies');
    expect(formatIntentPreviewReason('operator_maintenance', true)).toBe(
      'Active maintenance window',
    );
    expect(formatIntentPreviewReason('backup_active', true)).toBe('Backup is active');
    expect(formatIntentPreviewReason('backup_grace_cap_exceeded', true)).toBe(
      'Longest backup wait exceeded',
    );
    expect(formatIntentPreviewReason('', false)).toBe('No delay override');
    expect(formatIntentPreviewReason('custom_backend_reason', true)).toBe('Custom backend reason');
  });

  it('builds readable preview presentation with active contexts and backend warnings', () => {
    const preview: AlertIntentPolicyPreview = {
      resourceId: 'vm-1',
      resourceType: 'vm',
      signal: 'incident.availability',
      status: 'pending_grace',
      reason: 'grace_period',
      effective: {
        graceSeconds: 300,
        honorOperatorState: true,
        sources: { graceSeconds: 'resources.vm-1.incident.availability' },
        explicit: true,
      },
      remainingSeconds: 245,
      contexts: [
        {
          kind: 'operator_state',
          active: true,
          evidence: 'Planned maintenance window',
          expiresAt: '2026-12-06T14:00:00Z',
        },
        {
          kind: 'backup',
          active: false,
          evidence: 'preview',
        },
      ],
      warnings: ['Availability probe failure thresholds are evaluated before alert grace.'],
    };

    const result = getAlertIntentPreviewPresentation(preview);
    expect(result.tone).toBe('warning');
    expect(result.title).toBe('Would wait before alerting');
    expect(result.summaryLine).toBe('Wait applies · 5m wait');
    // The clock starts with the preview, so an open alert must not read as a
    // countdown. Only a wait longer than the set one is worth adding.
    const timed = (eligibleAt: string) =>
      getAlertIntentPreviewPresentation({
        ...preview,
        firstMatchedAt: '2026-12-06T13:00:00Z',
        eligibleAt,
      }).summaryLine;
    expect(timed('2026-12-06T13:05:00Z')).toBe('Wait applies · 5m wait');
    expect(timed('2026-12-06T13:15:00Z')).toBe(
      'Wait applies · 5m wait · alerts 15m after it starts',
    );
    expect(result.contexts).toHaveLength(1);
    expect(result.contexts[0].label).toBe('Monitoring mode: Planned maintenance window');
    expect(result.contexts[0].expiresAt?.utcTitle).toBe('2026-12-06 14:00:00 UTC');
    expect(result.warnings).toEqual([
      'Availability probe failure thresholds are evaluated before alert grace.',
    ]);
  });

  it('handles would_activate with an empty backend reason cleanly', () => {
    const preview: AlertIntentPolicyPreview = {
      resourceId: 'vm-1',
      resourceType: 'vm',
      signal: 'metric.cpu',
      status: 'would_activate',
      reason: '',
      effective: {
        graceSeconds: 0,
        honorOperatorState: false,
        sources: {},
        explicit: false,
      },
      contexts: [],
      warnings: [],
    };

    const result = getAlertIntentPreviewPresentation(preview);
    expect(result.tone).toBe('danger');
    expect(result.title).toBe('Would activate alert');
    expect(result.summaryLine).toBe('No delay override · 0s wait');
  });

  it('summarizes active intent policies and per-resource override counts', () => {
    expect(getAlertIntentPolicySummary(null)).toBe('');
    expect(
      getAlertIntentPolicySummary({
        schemaVersion: 1,
        revision: 0,
        defaults: {},
        resourceTypes: {},
        resources: {},
      }),
    ).toBe('Using the built-in delays');

    const doc: AlertIntentPolicyDocument = {
      schemaVersion: 1,
      revision: 3,
      defaults: {
        'incident.availability': { graceSeconds: 60 },
      },
      resourceTypes: {
        guest: {
          'state.offline': {
            graceSeconds: 300,
            honorOperatorState: true,
            backupOffline: { enabled: true, postGraceSeconds: 60, maxDeferralSeconds: 3600 },
          },
        },
      },
      resources: {
        'vm-1': {
          'state.offline': { graceSeconds: 180 },
          'incident.availability': { graceSeconds: 300 },
        },
      },
    };
    expect(countAlertIntentResourceOverrides(doc)).toBe(2);
    expect(getAlertIntentPolicySummary(doc)).toBe(
      'Guests wait 5m · Availability waits 1m · Quiet during maintenance · Waits longer during backups · 2 resource overrides',
    );
  });

  it('resolves inherited default fields with factory honorOperatorState=true and surfaces disabled operator state in summary', () => {
    const emptyResolved = resolveAlertIntentDefaults({
      schemaVersion: 1,
      revision: 0,
      defaults: {},
      resourceTypes: {},
      resources: {},
    });
    expect(emptyResolved.honorOperatorState).toBe(true);
    expect(emptyResolved.explicitOfflineHonorOperatorState).toBeUndefined();
    expect(emptyResolved.backupOffline).toEqual({
      enabled: false,
      postGraceSeconds: 60,
      maxDeferralSeconds: 3600,
    });

    const inheritedDoc: AlertIntentPolicyDocument = {
      schemaVersion: 1,
      revision: 2,
      defaults: {
        '*': { honorOperatorState: false },
        'state.offline': {
          graceSeconds: 45,
          backupOffline: { enabled: true, postGraceSeconds: 90, maxDeferralSeconds: 1800 },
        },
      },
      resourceTypes: {
        guest: {
          'state.offline': { graceSeconds: 120 },
        },
      },
      resources: {},
    };
    const resolved = resolveAlertIntentDefaults(inheritedDoc);
    expect(resolved.offlineGraceSeconds).toBe(120);
    expect(resolved.honorOperatorState).toBe(false);
    expect(resolved.backupOffline).toEqual({
      enabled: true,
      postGraceSeconds: 90,
      maxDeferralSeconds: 1800,
    });
    expect(getAlertIntentPolicySummary(inheritedDoc)).toBe(
      'Guests wait 2m · Alerts during maintenance · Waits longer during backups',
    );

    const availabilityDisabledOnly: AlertIntentPolicyDocument = {
      schemaVersion: 1,
      revision: 3,
      defaults: {
        'incident.availability': { honorOperatorState: false },
      },
      resourceTypes: {},
      resources: {},
    };
    expect(resolveAlertIntentDefaults(availabilityDisabledOnly).honorOperatorState).toBe(false);
    expect(getAlertIntentPolicySummary(availabilityDisabledOnly)).toBe(
      'Availability alerts during maintenance',
    );
  });

  it('lists and summarizes saved resource overrides including wildcard and custom metric signals', () => {
    expect(getAlertIntentSignalLabel('*')).toBe('All signals');
    expect(getAlertIntentSignalLabel('metric.io_wait')).toBe('Io wait threshold');
    expect(
      summarizeAlertIntentRule(
        {
          graceSeconds: 180,
          honorOperatorState: false,
          backupOffline: { enabled: true, postGraceSeconds: 90, maxDeferralSeconds: 1800 },
        },
        'state.offline',
      ),
    ).toBe(
      'Wait 3m · Alerts during maintenance · Wait longer during backups (1m 30s post, 30m max)',
    );
    expect(
      summarizeAlertIntentRule(
        {
          honorOperatorState: true,
          backupOffline: { enabled: false },
        },
        'state.offline',
      ),
    ).toBe('Quiet during maintenance · No extra wait during backups');

    const overrides = listAlertIntentResourceOverrides({
      schemaVersion: 1,
      revision: 1,
      defaults: {},
      resourceTypes: {},
      resources: {
        'vm-1': {
          'metric.cpu': { graceSeconds: 600 },
          'state.offline': { graceSeconds: 300, honorOperatorState: false },
        },
        'agent:host-1/sensor:tb0t': {
          'metric.temperature': { graceSeconds: 900 },
        },
      },
    });
    expect(overrides).toHaveLength(3);
    expect(overrides[0]).toMatchObject({
      resourceId: 'agent:host-1/sensor:tb0t',
      signal: 'metric.temperature',
      signalLabel: 'Temperature threshold',
      summary: 'Wait 15m',
    });
    expect(overrides[1]).toMatchObject({
      resourceId: 'vm-1',
      signal: 'metric.cpu',
      signalLabel: 'CPU threshold',
      summary: 'Wait 10m',
    });
    expect(overrides[2]).toMatchObject({
      resourceId: 'vm-1',
      signal: 'state.offline',
      signalLabel: 'Offline / powered off',
      summary: 'Wait 5m · Alerts during maintenance',
    });
  });

  it('formats preview policy provenance including explicit operator-state suppression disablement', () => {
    expect(formatAlertIntentPolicySource('factory')).toBe('built-in default');
    expect(formatAlertIntentPolicySource('factory.metricStability.memory')).toBe(
      'built-in default',
    );
    expect(formatAlertIntentPolicySource('defaults.state.offline')).toBe('global default');
    expect(formatAlertIntentPolicySource('resourceTypes.guest.state.offline')).toBe(
      'guest default',
    );
    expect(formatAlertIntentPolicySource('resources.vm-1.state.offline')).toBe('resource override');

    const preview: AlertIntentPolicyPreview = {
      resourceId: 'vm-1',
      resourceType: 'vm',
      signal: 'state.offline',
      status: 'pending_grace',
      reason: 'grace_period',
      effective: {
        graceSeconds: 300,
        honorOperatorState: false,
        backupOffline: { enabled: true, postGraceSeconds: 60, maxDeferralSeconds: 3600 },
        sources: {
          graceSeconds: 'resources.vm-1.state.offline',
          honorOperatorState: 'resourceTypes.guest.state.offline',
          backupOffline: 'defaults.state.offline',
        },
        explicit: true,
      },
      remainingSeconds: 245,
      contexts: [],
      warnings: [],
    };
    const presentation = getAlertIntentPreviewPresentation(preview);
    expect(presentation.sourceSummary).toBe(
      'Wait from resource override · Alerts during maintenance (guest default) · Longer backup wait on (global default)',
    );
  });

  it('gives same-named resources distinct picker labels', () => {
    const pod = (id: string, overrides: Partial<Resource>) =>
      ({ id, type: 'pod', name: 'api', displayName: 'api', ...overrides }) as Resource;
    const labels = buildAlertIntentResourceOptions(
      [
        pod('pod-aaa111', { parentName: 'Production' }),
        pod('pod-bbb222', { parentName: 'Staging' }),
        pod('pod-ccc333', { parentName: 'Staging' }),
        pod('pod-ddd444', { name: 'web', displayName: 'web', parentName: 'Staging' }),
      ],
      () => null,
    ).map((option) => option.label);

    expect(labels).toEqual([
      'api · pod · Production',
      'api · pod · Staging · bbb222',
      'api · pod · Staging · ccc333',
      'web · pod',
    ]);
  });

  it('recognizes revision conflicts and formats errors cleanly', () => {
    const conflictError = new Error('alert_intent_policy_revision_conflict: got 1 want 2');
    expect(isAlertIntentRevisionConflict(conflictError)).toBe(true);
    expect(isAlertIntentRevisionConflict({ status: 409 })).toBe(true);
    expect(isAlertIntentRevisionConflict(new Error('Revision conflict while saving'))).toBe(true);
    expect(isAlertIntentRevisionConflict(new Error('network timeout'))).toBe(false);
    expect(isAlertIntentRevisionConflict(null)).toBe(false);

    expect(formatAlertIntentError(conflictError, 'Fallback')).toBe(
      'Alert delays were updated elsewhere. Reload the latest policies before saving again.',
    );
    expect(formatAlertIntentError(new Error('  Temporary outage  '), 'Fallback')).toBe(
      'Temporary outage',
    );
    expect(formatAlertIntentError(new Error('   '), 'Fallback')).toBe('Fallback');
    expect(formatAlertIntentError(null, 'Fallback')).toBe('Fallback');
  });
});
