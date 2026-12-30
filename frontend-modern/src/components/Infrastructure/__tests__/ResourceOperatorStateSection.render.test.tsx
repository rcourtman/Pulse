import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';

import type { ResourceCapability } from '@/types/resource';

const apiClientMock = vi.hoisted(() => ({
  apiFetchJSON: vi.fn(),
}));

vi.mock('@/utils/apiClient', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/utils/apiClient')>();
  return {
    ...actual,
    apiFetchJSON: apiClientMock.apiFetchJSON,
  };
});

import { setResourceOperatorState, type ResourceOperatorState } from '@/api/resourceOperatorState';
import { notifyResourceOperatorStateChanged } from '@/api/resourceOperatorStateEvents';
import { ResourceOperatorStateSection } from '@/components/Infrastructure/ResourceOperatorStateSection';
import { eventBus } from '@/stores/events';
import { setOrgID } from '@/utils/apiClient';

// Regression for issue #1621: rows saved with only "intentionally offline"
// left the auto_remediation_policy_json column NULL, and the pre-fix read
// path skipped normalization for NULL columns, so the wire carried
// "capabilityNames": null. The section's dirty-state memo spread that value
// during render, throwing "null is not iterable" straight into the route
// error boundary. These tests feed the section the real pre-fix wire
// payload through the canonical API client to pin the null tolerance.
const OPERATOR_STATE_WITH_NULL_CAPABILITIES = JSON.parse(
  `{
    "canonicalId": "docker:host-1/ct-nginx",
    "intentionallyOffline": true,
    "neverAutoRemediate": false,
    "autoRemediationPolicy": {"enabled": false, "capabilityNames": null},
    "setAt": "2026-07-20T10:00:00Z",
    "setBy": "admin"
  }`,
) as unknown;

const RESTART_CAPABILITY: ResourceCapability[] = [
  {
    name: 'restart',
    type: 'docker',
    description: 'Restart the container',
    autoAuthorization: 'low_risk',
  },
];

describe('ResourceOperatorStateSection render with capabilityNames: null', () => {
  it('renders the persisted record without crashing and reports a clean (not dirty) state', async () => {
    apiClientMock.apiFetchJSON.mockResolvedValue(OPERATOR_STATE_WITH_NULL_CAPABILITIES);

    render(() => (
      <ResourceOperatorStateSection
        resourceId="docker:host-1/ct-nginx"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    // The section itself must be up (pre-fix, the throw escaped render
    // and nothing below the header survived).
    expect(screen.getByText('Operator overrides')).toBeTruthy();
    expect(screen.getByText('Monitoring')).toBeTruthy();
    expect(screen.getByText('Never auto-remediate')).toBeTruthy();

    // "Clear all overrides" only renders for persisted() && !isDirty() —
    // reaching it proves the dirty-state memo evaluated the null
    // capabilityNames without throwing and treated it as [].
    await waitFor(() => {
      expect(screen.getByText('Clear all overrides')).toBeTruthy();
    });
    expect(screen.getByText(/Set by admin/)).toBeTruthy();
    expect(screen.queryByText('Save overrides')).toBeNull();
  });

  it('hydrates a null capability allowlist as an empty selection in the automatic-actions block', async () => {
    apiClientMock.apiFetchJSON.mockResolvedValue(OPERATOR_STATE_WITH_NULL_CAPABILITIES);

    render(() => (
      <ResourceOperatorStateSection
        resourceId="docker:host-1/ct-nginx-2"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    await waitFor(() => {
      expect(screen.getByText('Clear all overrides')).toBeTruthy();
    });

    // The automatic-actions block renders (the resource has an eligible
    // capability) with its toggle off and no phantom selection derived
    // from the null allowlist.
    expect(screen.getByLabelText('Automatic actions')).toBeTruthy();
    expect(screen.queryByText('Allowed actions')).toBeNull();
  });
});

describe('maintenance schedule timestamps', () => {
  it.each(['active', 'scheduled'] as const)(
    'shows absolute future times for a %s window',
    async (kind) => {
      const start = new Date(Date.now() + (kind === 'active' ? -60_000 : 3_600_000)).toISOString();
      const end = new Date(Date.now() + 7_200_000).toISOString();
      apiClientMock.apiFetchJSON.mockResolvedValue({
        canonicalId: `maintenance-${kind}`,
        maintenanceStartAt: start,
        maintenanceEndAt: end,
      });
      render(() => <ResourceOperatorStateSection resourceId={`maintenance-${kind}`} />);
      const badge = await screen.findByText(
        kind === 'active' ? 'Maintenance window active.' : 'Maintenance window scheduled.',
      );
      expect(badge.parentElement).toHaveTextContent(new Date(end).toLocaleString());
      if (kind === 'scheduled')
        expect(badge.parentElement).toHaveTextContent(new Date(start).toLocaleString());
      expect(badge.parentElement).not.toHaveTextContent('just now');
      expect(badge.parentElement).toHaveTextContent(/attention.*paused/i);
    },
  );
});

const findEnabledButton = async (name: string) => {
  const button = await screen.findByRole('button', { name });
  await waitFor(() => expect(button).toBeEnabled());
  return button;
};

describe('operator override validation', () => {
  it('keeps the form disabled until the saved overrides have loaded', async () => {
    let finishLoad!: (value: unknown) => void;
    apiClientMock.apiFetchJSON.mockImplementation(
      () =>
        new Promise((resolve) => {
          finishLoad = resolve;
        }),
    );
    render(() => <ResourceOperatorStateSection resourceId="slow-load" />);

    const monitoring = screen.getByLabelText('Monitoring');
    expect(monitoring).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Schedule window' })).toBeDisabled();

    finishLoad({ canonicalId: 'slow-load', monitoringMode: 'muted' });
    await waitFor(() => expect(monitoring).toBeEnabled());
    expect(monitoring).toHaveValue('muted');
  });

  it('keeps Save window disabled until a one-time window ends after it starts', async () => {
    apiClientMock.apiFetchJSON.mockResolvedValue({ canonicalId: 'schedule-validation' });
    render(() => <ResourceOperatorStateSection resourceId="schedule-validation" />);

    fireEvent.click(await findEnabledButton('Schedule window'));
    const saveWindow = screen.getByRole('button', { name: 'Save window' });
    const start = screen.getByLabelText('Start') as HTMLInputElement;
    const end = screen.getByLabelText('End') as HTMLInputElement;
    expect(saveWindow).toBeEnabled();

    fireEvent.input(end, { target: { value: '2000-01-01T00:00' } });
    expect(screen.getByText('End must be after start.')).toBeInTheDocument();
    expect(saveWindow).toBeDisabled();

    const hoursBetween = () =>
      (new Date(end.value).getTime() - new Date(start.value).getTime()) / 3_600_000;
    fireEvent.click(screen.getByRole('button', { name: '4h' }));
    expect(screen.queryByText('End must be after start.')).not.toBeInTheDocument();
    expect(saveWindow).toBeEnabled();
    expect(hoursBetween()).toBe(4);

    fireEvent.click(screen.getByRole('button', { name: '1h' }));
    expect(hoursBetween()).toBe(1);
    // Daylight saving can make a calendar day 23 or 25 hours.
    fireEvent.click(screen.getByRole('button', { name: '24h' }));
    expect(hoursBetween()).toBeGreaterThanOrEqual(23);
    expect(hoursBetween()).toBeLessThanOrEqual(25);
  });

  it('keeps Save overrides disabled while automatic actions are limited to no action', async () => {
    apiClientMock.apiFetchJSON.mockResolvedValue({ canonicalId: 'auto-validation' });
    render(() => (
      <ResourceOperatorStateSection
        resourceId="auto-validation"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    fireEvent.click(await findEnabledButton('Limit automatic actions for this resource'));
    expect(screen.getByText('Select at least one eligible capability.')).toBeInTheDocument();
    const save = screen.getByRole('button', { name: 'Save overrides' });
    expect(save).toBeDisabled();

    fireEvent.click(screen.getByRole('checkbox', { name: /^Restart/ }));
    expect(screen.queryByText('Select at least one eligible capability.')).not.toBeInTheDocument();
    expect(save).toBeEnabled();

    fireEvent.click(
      screen.getByRole('button', { name: 'Restrict automatic actions to daily hours' }),
    );
    const autoStart = screen.getByLabelText('Start') as HTMLInputElement;
    fireEvent.input(autoStart, { target: { value: '' } });
    expect(
      screen.getByText('Both automatic-action start and end times are required.'),
    ).toBeInTheDocument();
    expect(save).toBeDisabled();

    fireEvent.input(autoStart, { target: { value: '01:00' } });
    expect(save).toBeEnabled();
  });

  it('rejects cleared recurring maintenance times and keeps mode controls accessible and disabled while saving', async () => {
    apiClientMock.apiFetchJSON.mockResolvedValue({ canonicalId: 'recurring-validation' });
    render(() => <ResourceOperatorStateSection resourceId="recurring-validation" />);

    fireEvent.click(await findEnabledButton('Schedule window'));
    const oneTimeBtn = screen.getByRole('button', { name: 'One time' });
    const recurringBtn = screen.getByRole('button', { name: 'Recurring' });
    expect(oneTimeBtn).toHaveAttribute('aria-pressed', 'true');
    expect(recurringBtn).toHaveAttribute('aria-pressed', 'false');
    expect(oneTimeBtn.className).toContain('min-h-11');
    expect(oneTimeBtn.className).toContain('focus-visible:ring-2');

    fireEvent.click(recurringBtn);
    expect(oneTimeBtn).toHaveAttribute('aria-pressed', 'false');
    expect(recurringBtn).toHaveAttribute('aria-pressed', 'true');

    const saveWindow = screen.getByRole('button', { name: 'Save window' });
    const startInput = screen.getByLabelText('Start') as HTMLInputElement;
    fireEvent.input(startInput, { target: { value: '' } });
    expect(screen.getByText('Both recurring start and end times are required.')).toHaveAttribute(
      'role',
      'alert',
    );
    expect(saveWindow).toBeDisabled();

    fireEvent.input(startInput, { target: { value: '02:00' } });
    expect(saveWindow).toBeEnabled();

    let finishSave!: () => void;
    apiClientMock.apiFetchJSON.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishSave = () => resolve({});
        }),
    );
    fireEvent.click(saveWindow);
    expect(oneTimeBtn).toBeDisabled();
    expect(recurringBtn).toBeDisabled();
    expect(startInput).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Mon' })).toBeDisabled();
    expect(screen.getByLabelText('Applies to')).toBeDisabled();
    finishSave();
  });
});

describe('ResourceOperatorStateSection read-only sessions', () => {
  afterEach(() => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      sessionCapabilities: { demoMode: false },
      tokenScopes: undefined,
    });
  });

  it('renders persisted overrides as a read-only summary when the token lacks monitoring:write', async () => {
    syncSessionPresentationPolicy({
      tokenScopes: ['monitoring:read'],
    });
    apiClientMock.apiFetchJSON.mockResolvedValue({
      canonicalId: 'docker:host-1/ct-readonly',
      monitoringMode: 'expected_offline',
      lifecycleState: 'active',
      neverAutoRemediate: true,
      criticality: 'high',
      note: 'Maintenance host',
      setAt: '2026-11-24T09:00:00Z',
      setBy: 'admin',
    });

    render(() => (
      <ResourceOperatorStateSection
        resourceId="docker:host-1/ct-readonly"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    expect(await screen.findByText('Expected offline')).toBeTruthy();
    expect(
      screen.getByText('This session can view operator overrides but cannot change them.'),
    ).toBeTruthy();
    expect(screen.getByText('Locked (never auto-remediate)')).toBeTruthy();
    expect(screen.getByText('Maintenance host')).toBeTruthy();
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Schedule window' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Clear all overrides' })).toBeNull();
  });

  it('renders a calm default-posture summary in read-only demo sessions with no overrides', async () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
      sessionCapabilities: { demoMode: true },
    });
    apiClientMock.apiFetchJSON.mockResolvedValue({ configured: false });

    render(() => <ResourceOperatorStateSection resourceId="vm:demo-1" />);

    expect(
      await screen.findByText('Default monitoring posture applies. No operator overrides are set.'),
    ).toBeTruthy();
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.queryByRole('textbox')).toBeNull();
  });

  it('refetches immediately when another surface updates the same resource operator state', async () => {
    const mutedState: ResourceOperatorState = {
      canonicalId: 'pbs:remote-backup',
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      setAt: '2026-12-13T05:00:00Z',
    };
    const normalState: ResourceOperatorState = {
      ...mutedState,
      monitoringMode: 'normal',
      setAt: '2026-12-13T07:05:00Z',
    };
    let current = mutedState;
    apiClientMock.apiFetchJSON.mockImplementation(async (_url: string, init?: RequestInit) => {
      if (init?.method === 'PUT') {
        current = normalState;
        return normalState;
      }
      return { configured: true, state: current };
    });

    render(() => <ResourceOperatorStateSection resourceId="pbs:remote-backup" />);

    const monitoringSelect = (await screen.findByLabelText('Monitoring')) as HTMLSelectElement;
    await waitFor(() => expect(monitoringSelect.value).toBe('muted'));

    await setResourceOperatorState('pbs:remote-backup', {
      monitoringMode: 'normal',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
    });

    await waitFor(() => expect(monitoringSelect.value).toBe('normal'));
  });
});

describe('ResourceOperatorStateSection safety and maintenance UX regressions', () => {
  afterEach(() => {
    resetCreateNonSuspendingQueryCacheForTest();
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      sessionCapabilities: { demoMode: false },
      tokenScopes: undefined,
    });
    apiClientMock.apiFetchJSON.mockReset();
  });

  it('blocks blind full-record overwrites on load failure and recovers on Retry overrides', async () => {
    apiClientMock.apiFetchJSON
      .mockRejectedValueOnce(new Error('Database temporarily unavailable'))
      .mockResolvedValueOnce({
        configured: true,
        state: {
          canonicalId: 'host:load-error-1',
          monitoringMode: 'muted',
          lifecycleState: 'active',
          intentionallyOffline: false,
          neverAutoRemediate: true,
          note: 'Protected production host',
          setAt: '2026-12-15T20:00:00Z',
          setBy: 'admin',
        },
      });

    render(() => <ResourceOperatorStateSection resourceId="host:load-error-1" />);

    const notice = await screen.findByTestId('operator-state-load-error');
    expect(notice).toHaveTextContent('Operator overrides unavailable');
    expect(notice).toHaveTextContent(/Editing is paused so saved maintenance windows/);
    expect(screen.queryByRole('button', { name: 'Schedule window' })).toBeNull();
    expect(screen.queryByLabelText('Operator note')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Retry overrides' }));

    const noteInput = (await screen.findByLabelText('Operator note')) as HTMLTextAreaElement;
    await waitFor(() => expect(noteInput.value).toBe('Protected production host'));
    expect(screen.queryByTestId('operator-state-load-error')).toBeNull();
  });

  it('closes the open maintenance scheduler when switching resources and seeds valid dates on Recurring -> One time', async () => {
    apiClientMock.apiFetchJSON.mockImplementation(async (url: string) => {
      if (url.includes('host%3Arecurring-a')) {
        return {
          configured: true,
          state: {
            canonicalId: 'host:recurring-a',
            monitoringMode: 'normal',
            lifecycleState: 'active',
            intentionallyOffline: false,
            neverAutoRemediate: false,
            maintenanceRecurrence: {
              timezone: 'UTC',
              weekdays: ['sunday', 'wednesday'],
              startMinute: 120,
              endMinute: 240,
            },
            maintenanceScope: 'resource_and_descendants',
            maintenanceReason: 'Weekly OS patching',
            setAt: '2026-12-14T10:00:00Z',
            setBy: 'admin',
          },
        };
      }
      return { configured: false };
    });

    const [resourceId, setResourceId] = createSignal('host:recurring-a');
    render(() => <ResourceOperatorStateSection resourceId={resourceId()} />);

    const recurringBanner = await screen.findByText('Recurring maintenance configured.');
    expect(recurringBanner.parentElement).toHaveTextContent('Sun, Wed from 02:00 to 04:00 UTC.');
    expect(recurringBanner.parentElement).toHaveTextContent(
      'This resource and its descendants are covered.',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Edit window' }));
    fireEvent.click(screen.getByRole('button', { name: 'One time' }));

    const startInput = screen.getByLabelText('Start') as HTMLInputElement;
    const endInput = screen.getByLabelText('End') as HTMLInputElement;
    expect(startInput.value).not.toBe('');
    expect(endInput.value).not.toBe('');
    expect(screen.queryByText('Both start and end are required.')).toBeNull();
    expect(screen.getByRole('button', { name: 'Save window' })).toBeEnabled();

    setResourceId('host:other-b');
    await waitFor(() => {
      expect(screen.queryByText('Schedule maintenance window')).toBeNull();
      expect(screen.getByRole('button', { name: 'Schedule window' })).toBeInTheDocument();
    });
  });

  it('surfaces descendant scope on scheduled windows, expired windows, and read-only daily hours', async () => {
    const start = new Date(Date.now() + 3_600_000).toISOString();
    const end = new Date(Date.now() + 7_200_000).toISOString();
    apiClientMock.apiFetchJSON.mockResolvedValueOnce({
      configured: true,
      state: {
        canonicalId: 'host:scheduled-desc',
        monitoringMode: 'normal',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        maintenanceStartAt: start,
        maintenanceEndAt: end,
        maintenanceScope: 'resource_and_descendants',
        maintenanceReason: 'Kernel security patching',
        setAt: '2026-12-15T21:00:00Z',
        setBy: 'admin',
      },
    });

    const { unmount } = render(() => (
      <ResourceOperatorStateSection resourceId="host:scheduled-desc" />
    ));
    const scheduled = await screen.findByText('Maintenance window scheduled.');
    expect(scheduled.parentElement).toHaveTextContent(
      'Attention on this resource and its descendants',
    );
    unmount();

    syncSessionPresentationPolicy({ tokenScopes: ['monitoring:read'] });
    const expiredStart = new Date(Date.now() - 7_200_000).toISOString();
    const expiredEnd = new Date(Date.now() - 3_600_000).toISOString();
    apiClientMock.apiFetchJSON.mockResolvedValueOnce({
      configured: true,
      state: {
        canonicalId: 'host:expired-ro',
        monitoringMode: 'normal',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        autoRemediationPolicy: {
          enabled: true,
          capabilityNames: ['restart'],
          window: { timezone: 'UTC', startMinute: 60, endMinute: 300 },
        },
        maintenanceStartAt: expiredStart,
        maintenanceEndAt: expiredEnd,
        maintenanceScope: 'resource_and_descendants',
        maintenanceReason: 'Storage array firmware',
        setAt: '2026-12-15T17:30:00Z',
        setBy: 'admin',
      },
    });

    render(() => <ResourceOperatorStateSection resourceId="host:expired-ro" />);
    const expiredNotice = await screen.findByTestId('operator-state-expired-maintenance');
    expect(expiredNotice).toHaveTextContent('Previous maintenance window ended.');
    expect(expiredNotice).toHaveTextContent('and its descendants');
    expect(expiredNotice).toHaveTextContent('Reason: Storage array firmware');
    expect(screen.getByText('Limited (1 action, 01:00–05:00 UTC)')).toBeInTheDocument();
  });

  it('requires inline confirmation before clearing overrides and guards invalid auto-policy on schedule save', async () => {
    const start = new Date(Date.now() + 3_600_000).toISOString();
    const end = new Date(Date.now() + 7_200_000).toISOString();
    apiClientMock.apiFetchJSON.mockImplementation(async (_url: string, init?: RequestInit) => {
      if (init?.method === 'DELETE') return undefined;
      return {
        configured: true,
        state: {
          canonicalId: 'host:confirm-clear',
          monitoringMode: 'muted',
          lifecycleState: 'active',
          intentionallyOffline: false,
          neverAutoRemediate: true,
          maintenanceStartAt: start,
          maintenanceEndAt: end,
          setAt: '2026-12-15T20:00:00Z',
          setBy: 'admin',
        },
      };
    });

    render(() => (
      <ResourceOperatorStateSection
        resourceId="host:confirm-clear"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    const clearTrigger = await screen.findByRole('button', { name: 'Clear all overrides' });
    fireEvent.click(clearTrigger);

    expect(screen.getByText('Clear all operator overrides for this resource?')).toBeInTheDocument();
    expect(
      apiClientMock.apiFetchJSON.mock.calls.filter(([, init]) => init?.method === 'DELETE'),
    ).toHaveLength(0);

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByText('Clear all operator overrides for this resource?')).toBeNull();
    expect(
      apiClientMock.apiFetchJSON.mock.calls.filter(([, init]) => init?.method === 'DELETE'),
    ).toHaveLength(0);

    fireEvent.click(screen.getByRole('button', { name: 'Clear all overrides' }));
    fireEvent.click(screen.getByRole('button', { name: 'Clear overrides' }));

    await waitFor(() => {
      expect(
        apiClientMock.apiFetchJSON.mock.calls.filter(([, init]) => init?.method === 'DELETE'),
      ).toHaveLength(1);
    });
  });

  it('keeps Save window and Cancel window disabled while automatic-action limits have a validation error', async () => {
    const start = new Date(Date.now() + 3_600_000).toISOString();
    const end = new Date(Date.now() + 7_200_000).toISOString();
    apiClientMock.apiFetchJSON.mockResolvedValue({
      configured: true,
      state: {
        canonicalId: 'host:invalid-auto-draft',
        monitoringMode: 'normal',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        maintenanceStartAt: start,
        maintenanceEndAt: end,
        setAt: '2026-12-15T20:00:00Z',
        setBy: 'admin',
      },
    });

    render(() => (
      <ResourceOperatorStateSection
        resourceId="host:invalid-auto-draft"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    const cancelWindow = await screen.findByRole('button', { name: 'Cancel window' });
    expect(cancelWindow).toBeEnabled();

    fireEvent.click(
      screen.getByRole('button', { name: 'Limit automatic actions for this resource' }),
    );
    expect(screen.getByText('Select at least one eligible capability.')).toBeInTheDocument();
    expect(cancelWindow).toBeDisabled();

    fireEvent.click(screen.getByRole('button', { name: 'Edit window' }));
    expect(screen.getByRole('button', { name: 'Save window' })).toBeDisabled();
  });

  it('gates remediation controls and protected Clear all overrides for non-admin sessions while preserving note edits', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      settingsCapabilities: { actionApprove: false, infrastructureRead: false } as never,
    });

    const lockedState: ResourceOperatorState = {
      canonicalId: 'host:viewer-locked',
      monitoringMode: 'normal',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: true,
      autoRemediationPolicy: {
        enabled: true,
        capabilityNames: ['restart'],
        window: { timezone: 'UTC', startMinute: 60, endMinute: 300 },
      },
      criticality: 'high',
      note: 'Protected production DB',
      setAt: '2026-12-16T07:00:00Z',
      setBy: 'admin',
    };

    const putBodies: unknown[] = [];
    apiClientMock.apiFetchJSON.mockImplementation(async (_url: string, init?: RequestInit) => {
      if (init?.method === 'PUT') {
        const parsed = JSON.parse(String(init.body));
        putBodies.push(parsed);
        return { ...lockedState, note: parsed.note };
      }
      return { configured: true, state: lockedState };
    });

    render(() => (
      <ResourceOperatorStateSection
        resourceId="host:viewer-locked"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    await screen.findByText(/Set by admin/);
    const notice = screen.getByTestId('operator-state-remediation-readonly-notice');
    expect(notice).toHaveTextContent(
      'Action-review access is required to change lifecycle, remediation lock, or automatic-action limits, or to clear all overrides while they are set.',
    );

    // Remediation-protected controls stay visible for truthful readback, but are disabled
    expect(screen.getByLabelText('Lifecycle')).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'Never auto-remediate this resource' }),
    ).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'Limit automatic actions for this resource' }),
    ).toBeDisabled();
    expect(screen.getByRole('checkbox')).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Clear all overrides' })).toBeNull();

    // Non-remediation overrides remain editable and round-trip persisted remediation policy cleanly
    const noteInput = screen.getByLabelText('Operator note') as HTMLTextAreaElement;
    expect(noteInput).toBeEnabled();
    fireEvent.input(noteInput, { target: { value: 'Updated shift note' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save overrides' }));

    await waitFor(() => expect(putBodies).toHaveLength(1));
    expect(putBodies[0]).toMatchObject({
      monitoringMode: 'normal',
      lifecycleState: 'active',
      neverAutoRemediate: true,
      autoRemediationPolicy: {
        enabled: true,
        capabilityNames: ['restart'],
        window: { timezone: 'UTC', startMinute: 60, endMinute: 300 },
      },
      note: 'Updated shift note',
    });
  });

  it('keeps Clear all overrides working for non-admin sessions when no remediation policy is persisted', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      settingsCapabilities: { actionApprove: false, infrastructureRead: false } as never,
    });

    const noteOnlyState: ResourceOperatorState = {
      canonicalId: 'host:viewer-note-only',
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      note: 'Watching disk fill',
      setAt: '2026-12-16T07:00:00Z',
      setBy: 'viewer',
    };

    let cleared = false;
    apiClientMock.apiFetchJSON.mockImplementation(async (_url: string, init?: RequestInit) => {
      if (init?.method === 'DELETE') {
        cleared = true;
        return undefined;
      }
      return cleared ? { configured: false } : { configured: true, state: noteOnlyState };
    });

    render(() => (
      <ResourceOperatorStateSection
        resourceId="host:viewer-note-only"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    await screen.findByText(/Set by viewer/);
    const notice = screen.getByTestId('operator-state-remediation-readonly-notice');
    expect(notice).toHaveTextContent(
      'Monitoring mode, priority, notes, and maintenance windows can still be updated here.',
    );
    expect(screen.getByLabelText('Lifecycle')).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'Never auto-remediate this resource' }),
    ).toBeDisabled();

    const clearTrigger = screen.getByRole('button', { name: 'Clear all overrides' });
    expect(clearTrigger).toBeEnabled();
    fireEvent.click(clearTrigger);
    fireEvent.click(screen.getByRole('button', { name: 'Clear overrides' }));

    await waitFor(() => {
      expect(
        apiClientMock.apiFetchJSON.mock.calls.filter(([, init]) => init?.method === 'DELETE'),
      ).toHaveLength(1);
    });
  });

  it('keeps remediation controls enabled for monitoring:write API tokens and action-approving admins', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'monitoring:write'],
      settingsCapabilities: { actionApprove: false } as never,
    });
    apiClientMock.apiFetchJSON.mockResolvedValue({
      configured: true,
      state: {
        canonicalId: 'host:token-write',
        monitoringMode: 'normal',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: true,
        setAt: '2026-12-16T07:00:00Z',
        setBy: 'token',
      },
    });

    render(() => (
      <ResourceOperatorStateSection
        resourceId="host:token-write"
        capabilities={RESTART_CAPABILITY}
      />
    ));

    await screen.findByText(/Set by token/);
    const lifecycle = screen.getByLabelText('Lifecycle');
    expect(lifecycle).toBeEnabled();
    expect(
      screen.getByRole('button', { name: 'Never auto-remediate this resource' }),
    ).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Clear all overrides' })).toBeEnabled();
    expect(screen.queryByTestId('operator-state-remediation-readonly-notice')).toBeNull();
  });

  it('binds expectedOrgID on reads and writes and ignores cross-org state notifications', async () => {
    setOrgID('org-alpha');
    apiClientMock.apiFetchJSON.mockReset();
    apiClientMock.apiFetchJSON.mockImplementation(
      async (_url: string, init?: { method?: string }) => {
        if (init?.method === 'PUT') {
          return {
            canonicalId: 'host:org-scoped',
            monitoringMode: 'muted',
            lifecycleState: 'active',
            intentionallyOffline: false,
            neverAutoRemediate: false,
            setAt: '2026-12-29T05:10:00Z',
            setBy: 'admin',
          } satisfies ResourceOperatorState;
        }
        return { configured: false };
      },
    );

    render(() => <ResourceOperatorStateSection resourceId="host:org-scoped" />);

    await waitFor(() =>
      expect(apiClientMock.apiFetchJSON).toHaveBeenCalledWith(
        '/api/resources/host%3Aorg-scoped/operator-state?view=lookup',
        expect.objectContaining({ expectedOrgID: 'org-alpha', cache: 'no-store' }),
      ),
    );

    const callsAfterInitialLoad = apiClientMock.apiFetchJSON.mock.calls.length;
    notifyResourceOperatorStateChanged('host:org-scoped', null, 'org-beta');
    await Promise.resolve();
    expect(apiClientMock.apiFetchJSON).toHaveBeenCalledTimes(callsAfterInitialLoad);

    fireEvent.change(screen.getByLabelText('Monitoring'), { target: { value: 'muted' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save overrides' }));

    await waitFor(() =>
      expect(apiClientMock.apiFetchJSON).toHaveBeenCalledWith(
        '/api/resources/host%3Aorg-scoped/operator-state',
        expect.objectContaining({ method: 'PUT', expectedOrgID: 'org-alpha' }),
      ),
    );

    setOrgID('default');
    eventBus.emit('org_switched', 'default');
  });
});
