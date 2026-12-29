import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/utils/apiClient', () => ({
  apiFetchJSON: vi.fn(),
}));

import {
  buildNormalMonitoringOperatorStateInput,
  buildResourceOperatorStateInput,
  clearResourceOperatorState,
  getResourceOperatorMonitoringSummary,
  getResourceOperatorState,
  onResourceOperatorStateChanged,
  setResourceOperatorState,
  type ResourceOperatorState,
  type ResourceOperatorStateInput,
} from '@/api/resourceOperatorState';
import { apiFetchJSON } from '@/utils/apiClient';

describe('resourceOperatorState api', () => {
  const apiFetchJSONMock = vi.mocked(apiFetchJSON);

  beforeEach(() => {
    apiFetchJSONMock.mockReset();
  });

  it('encodes the resource id segment so colon-bearing canonical ids round-trip safely', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      canonicalId: 'instance:node:101',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      setAt: '2026-05-09T10:00:00Z',
    } satisfies ResourceOperatorState);

    await getResourceOperatorState('instance:node:101');

    expect(apiFetchJSONMock).toHaveBeenCalledWith(
      // colons are reserved in URL paths and must be percent-encoded
      // before the canonical id reaches the server router.
      '/api/resources/instance%3Anode%3A101/operator-state?view=lookup',
      { cache: 'no-store' },
    );
  });

  it('returns null from the successful lookup envelope when no state is configured', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({ configured: false });

    await expect(getResourceOperatorState('vm:101')).resolves.toBeNull();
  });

  it('returns null when an older server reports operator_state_not_set as 404', async () => {
    apiFetchJSONMock.mockRejectedValueOnce(Object.assign(new Error('Not found'), { status: 404 }));

    await expect(getResourceOperatorState('vm:101')).resolves.toBeNull();
  });

  it('preserves a legacy null capability list for compatibility consumers to normalize', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      canonicalId: 'docker:host-1/ct-nginx',
      intentionallyOffline: true,
      neverAutoRemediate: false,
      autoRemediationPolicy: {
        enabled: false,
        capabilityNames: null,
      },
      setAt: '2026-07-20T10:00:00Z',
    } satisfies ResourceOperatorState);

    const result = await getResourceOperatorState('docker:host-1/ct-nginx');

    expect(result?.autoRemediationPolicy?.capabilityNames).toBeNull();
  });

  it('rethrows non-404 errors so the caller can surface them to the operator', async () => {
    apiFetchJSONMock.mockRejectedValueOnce(
      Object.assign(new Error('Internal server error'), { status: 500 }),
    );

    await expect(getResourceOperatorState('vm:101')).rejects.toThrow('Internal server error');
  });

  it('PUTs the canonical body shape and returns the read-after-write record', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      canonicalId: 'vm:101',
      monitoringMode: 'expected_offline',
      lifecycleState: 'active',
      intentionallyOffline: true,
      neverAutoRemediate: false,
      setAt: '2026-05-09T11:00:00Z',
      setBy: 'operator:richard',
    } satisfies ResourceOperatorState);

    const input: ResourceOperatorStateInput = {
      monitoringMode: 'expected_offline',
      lifecycleState: 'active',
      intentionallyOffline: true,
      neverAutoRemediate: false,
      autoRemediationPolicy: {
        enabled: true,
        capabilityNames: ['restart'],
        window: { timezone: 'Europe/London', startMinute: 60, endMinute: 180 },
      },
    };
    const result = await setResourceOperatorState('vm:101', input);

    expect(apiFetchJSONMock).toHaveBeenCalledWith(
      '/api/resources/vm%3A101/operator-state',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify(input),
      }),
    );
    // The returned record carries server-populated attribution
    // (setAt, setBy) — never echo the input verbatim.
    expect(result.setAt).toBe('2026-05-09T11:00:00Z');
    expect(result.setBy).toBe('operator:richard');
    expect(result.monitoringMode).toBe('expected_offline');
    expect(result.lifecycleState).toBe('active');
    expect(JSON.parse(apiFetchJSONMock.mock.calls[0][1]?.body as string)).toMatchObject({
      monitoringMode: 'expected_offline',
      lifecycleState: 'active',
      autoRemediationPolicy: {
        enabled: true,
        capabilityNames: ['restart'],
        window: { timezone: 'Europe/London', startMinute: 60, endMinute: 180 },
      },
    });
  });

  it('DELETEs without expecting a body response and notifies subscribers', async () => {
    apiFetchJSONMock.mockResolvedValueOnce(undefined as never);
    const listener = vi.fn();
    const unsubscribe = onResourceOperatorStateChanged(listener);

    try {
      await expect(clearResourceOperatorState('vm:101')).resolves.toBeUndefined();
      expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/resources/vm%3A101/operator-state', {
        method: 'DELETE',
      });
      expect(listener).toHaveBeenCalledWith('vm:101', null, 'default');
    } finally {
      unsubscribe();
    }
  });

  it('notifies subscribers with the normalized persisted record on PUT', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      canonicalId: 'pbs:remote-backup',
      monitoringMode: 'normal',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      setAt: '2026-12-13T07:00:00Z',
    } satisfies ResourceOperatorState);
    const listener = vi.fn();
    const unsubscribe = onResourceOperatorStateChanged(listener);

    try {
      const persisted = await setResourceOperatorState(
        'pbs:remote-backup',
        buildNormalMonitoringOperatorStateInput({
          canonicalId: 'pbs:remote-backup',
          monitoringMode: 'muted',
          lifecycleState: 'active',
          intentionallyOffline: false,
          neverAutoRemediate: true,
          maintenanceStartAt: '2026-12-14T01:00:00Z',
          maintenanceEndAt: '2026-12-14T02:00:00Z',
          maintenanceScope: 'resource_and_descendants',
          maintenanceReason: 'Disk scrub',
          criticality: 'high',
          note: 'Offsite vault',
          setAt: '2026-12-13T05:00:00Z',
        }),
      );
      expect(listener).toHaveBeenCalledWith('pbs:remote-backup', persisted, 'default');
      expect(JSON.parse(apiFetchJSONMock.mock.calls[0][1]?.body as string)).toMatchObject({
        monitoringMode: 'normal',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: true,
        maintenanceStartAt: '2026-12-14T01:00:00Z',
        maintenanceEndAt: '2026-12-14T02:00:00Z',
        maintenanceScope: 'resource_and_descendants',
        maintenanceReason: 'Disk scrub',
        criticality: 'high',
        note: 'Offsite vault',
      });
    } finally {
      unsubscribe();
    }
  });

  it('summarizes non-normal operator monitoring postures and returns null for normal state', () => {
    expect(getResourceOperatorMonitoringSummary(null)).toBeNull();
    expect(
      getResourceOperatorMonitoringSummary({
        canonicalId: 'pbs:1',
        monitoringMode: 'normal',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        setAt: '2026-12-13T07:00:00Z',
      }),
    ).toBeNull();
    expect(
      getResourceOperatorMonitoringSummary({
        canonicalId: 'pbs:1',
        monitoringMode: 'muted',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        setAt: '2026-12-13T07:00:00Z',
      }),
    ).toMatchObject({ kind: 'muted', badgeLabel: 'Alerts muted', canQuickResume: true });
    expect(
      getResourceOperatorMonitoringSummary({
        canonicalId: 'pbs:1',
        monitoringMode: 'expected_offline',
        lifecycleState: 'active',
        intentionallyOffline: true,
        neverAutoRemediate: false,
        setAt: '2026-12-13T07:00:00Z',
      }),
    ).toMatchObject({
      kind: 'expected_offline',
      badgeLabel: 'Expected offline',
      canQuickResume: true,
    });
    expect(
      getResourceOperatorMonitoringSummary({
        canonicalId: 'pbs:1',
        monitoringMode: 'muted',
        lifecycleState: 'retired',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        setAt: '2026-12-13T07:00:00Z',
      }),
    ).toMatchObject({ kind: 'retired', badgeLabel: 'Retired', canQuickResume: false });
  });

  it('forwards expectedOrgID request options and preserves unrelated fields in buildResourceOperatorStateInput', async () => {
    apiFetchJSONMock
      .mockResolvedValueOnce({ configured: false })
      .mockResolvedValueOnce({
        canonicalId: 'vm:101',
        monitoringMode: 'muted',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: true,
        setAt: '2026-12-29T02:00:00Z',
      } satisfies ResourceOperatorState)
      .mockResolvedValueOnce(undefined as never);

    await getResourceOperatorState('vm:101', { expectedOrgID: 'org-a' });
    expect(apiFetchJSONMock).toHaveBeenNthCalledWith(
      1,
      '/api/resources/vm%3A101/operator-state?view=lookup',
      { expectedOrgID: 'org-a', cache: 'no-store' },
    );

    const input = buildResourceOperatorStateInput(
      {
        canonicalId: 'vm:101',
        monitoringMode: 'expected_offline',
        lifecycleState: 'active',
        intentionallyOffline: true,
        neverAutoRemediate: true,
        maintenanceReason: 'Planned window',
        criticality: 'high',
        setAt: '2026-12-29T01:00:00Z',
      },
      { monitoringMode: 'muted' },
    );
    expect(input).toMatchObject({
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: true,
      maintenanceReason: 'Planned window',
      criticality: 'high',
    });

    const listener = vi.fn();
    const unsubscribe = onResourceOperatorStateChanged(listener);
    try {
      const persisted = await setResourceOperatorState('vm:101', input, { expectedOrgID: 'org-a' });
      expect(apiFetchJSONMock).toHaveBeenNthCalledWith(
        2,
        '/api/resources/vm%3A101/operator-state',
        expect.objectContaining({
          method: 'PUT',
          expectedOrgID: 'org-a',
        }),
      );
      expect(listener).toHaveBeenNthCalledWith(1, 'vm:101', persisted, 'org-a');

      await clearResourceOperatorState('vm:101', { expectedOrgID: 'org-a' });
      expect(apiFetchJSONMock).toHaveBeenNthCalledWith(
        3,
        '/api/resources/vm%3A101/operator-state',
        {
          method: 'DELETE',
          expectedOrgID: 'org-a',
        },
      );
      expect(listener).toHaveBeenNthCalledWith(2, 'vm:101', null, 'org-a');
    } finally {
      unsubscribe();
    }
  });
});
