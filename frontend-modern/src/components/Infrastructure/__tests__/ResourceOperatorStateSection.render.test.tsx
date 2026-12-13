import { afterEach, describe, expect, it, vi } from 'vitest';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library';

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

import {
  setResourceOperatorState,
  type ResourceOperatorState,
} from '@/api/resourceOperatorState';
import { ResourceOperatorStateSection } from '@/components/Infrastructure/ResourceOperatorStateSection';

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

describe('operator override validation', () => {
  it('keeps Save window disabled until a one-time window ends after it starts', async () => {
    apiClientMock.apiFetchJSON.mockResolvedValue({ canonicalId: 'schedule-validation' });
    render(() => <ResourceOperatorStateSection resourceId="schedule-validation" />);

    fireEvent.click(await screen.findByRole('button', { name: 'Schedule window' }));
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

    fireEvent.click(
      await screen.findByRole('button', { name: 'Limit automatic actions for this resource' }),
    );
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

    fireEvent.click(await screen.findByRole('button', { name: 'Schedule window' }));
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
