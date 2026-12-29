import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

const operatorStateMock = vi.hoisted(() => ({
  get: vi.fn(),
  set: vi.fn(),
}));

vi.mock('@/api/resourceOperatorState', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/resourceOperatorState')>();
  return {
    ...actual,
    getResourceOperatorState: operatorStateMock.get,
    setResourceOperatorState: operatorStateMock.set,
  };
});

vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));

import { eventBus } from '@/stores/events';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { setOrgID } from '@/utils/apiClient';
import { ResourceMonitoringPolicyAction } from '../ResourceMonitoringPolicyAction';

describe('ResourceMonitoringPolicyAction', () => {
  afterEach(() => {
    setOrgID('default');
    syncSessionPresentationPolicy(null);
    cleanup();
    vi.clearAllMocks();
  });

  it('persists expected-offline policy through the canonical resource state API', async () => {
    operatorStateMock.get.mockResolvedValue(null);
    operatorStateMock.set.mockResolvedValue({});
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    fireEvent.click(screen.getByText('Monitoring'));
    expect(screen.getByText(/Proxmox remains the inventory owner/)).toBeInTheDocument();
    fireEvent.click(screen.getByText('Expected offline'));

    await waitFor(() => {
      expect(operatorStateMock.set).toHaveBeenCalledWith(
        'vm:101',
        expect.objectContaining({
          monitoringMode: 'expected_offline',
          lifecycleState: 'active',
          intentionallyOffline: true,
        }),
        { expectedOrgID: 'default' },
      );
    });
  });

  it('opens menu sentences with a capitalised owner label', () => {
    operatorStateMock.get.mockResolvedValue(null);
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="app-container-7c1e"
        resourceName="nginx"
        resourceType="app-container"
        platformType="docker"
      />
    ));

    fireEvent.click(screen.getByText('Monitoring'));
    expect(
      screen.getByText(
        'This changes Pulse policy only. Container runtime remains the inventory owner.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText(/^Container runtime keeps the inventory record\./)).toBeInTheDocument();
  });

  it('renders the policy menu through a body portal so scroll containers cannot clip it', () => {
    operatorStateMock.get.mockResolvedValue(null);
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    const trigger = screen.getByText('Monitoring');
    fireEvent.click(trigger);
    const menu = screen.getByRole('menu');
    expect(trigger.parentElement?.contains(menu)).toBe(false);
    expect(document.body.contains(menu)).toBe(true);
    expect(menu.className).toContain('fixed');
  });

  it('moves keyboard focus through policy choices and returns it on Escape', async () => {
    operatorStateMock.get.mockResolvedValue(null);
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    const trigger = screen.getByRole('button', { name: 'Monitoring' });
    expect(trigger).toHaveAttribute('aria-haspopup', 'menu');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');

    fireEvent.keyDown(trigger, { key: 'ArrowDown' });
    const choices = await screen.findAllByRole('menuitem');
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('menu')).toHaveAccessibleName('Monitoring');
    await waitFor(() => expect(choices[0]).toHaveFocus());

    fireEvent.keyDown(choices[0], { key: 'ArrowDown' });
    expect(choices[1]).toHaveFocus();
    fireEvent.keyDown(choices[1], { key: 'End' });
    expect(choices.at(-1)).toHaveFocus();

    fireEvent.keyDown(choices.at(-1)!, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument());
    expect(trigger).toHaveFocus();
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
  });

  it('opens on ArrowUp with the last policy choice focused', async () => {
    operatorStateMock.get.mockResolvedValue(null);
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    const trigger = screen.getByRole('button', { name: 'Monitoring' });
    fireEvent.keyDown(trigger, { key: 'ArrowUp' });
    const choices = await screen.findAllByRole('menuitem');
    await waitFor(() => expect(choices.at(-1)).toHaveFocus());
  });

  it('closes before native Tab navigation leaves the portaled menu', async () => {
    operatorStateMock.get.mockResolvedValue(null);
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    const trigger = screen.getByRole('button', { name: 'Monitoring' });
    fireEvent.click(trigger);
    const firstChoice = (await screen.findAllByRole('menuitem'))[0];
    await waitFor(() => expect(firstChoice).toHaveFocus());

    fireEvent.keyDown(firstChoice, { key: 'Tab' });
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it('retires provider inventory without changing its previous monitoring mode', async () => {
    operatorStateMock.get.mockResolvedValue({
      canonicalId: 'vm:101',
      monitoringMode: 'expected_offline',
      lifecycleState: 'active',
      intentionallyOffline: true,
      neverAutoRemediate: false,
      autoRemediationPolicy: { enabled: false, capabilityNames: [] },
      setAt: '2026-08-11T09:00:00Z',
    });
    operatorStateMock.set.mockResolvedValue({});
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    fireEvent.click(screen.getByText('Monitoring'));
    fireEvent.click(screen.getByText('Retire from monitoring'));

    await waitFor(() => {
      expect(operatorStateMock.set).toHaveBeenCalledWith(
        'vm:101',
        expect.objectContaining({
          monitoringMode: 'expected_offline',
          lifecycleState: 'retired',
        }),
        { expectedOrgID: 'default' },
      );
    });
  });

  it('keeps a recurring maintenance window and its descendant scope when the policy changes', async () => {
    const recurrence = {
      timezone: 'Europe/London',
      weekdays: ['sunday'],
      startMinute: 120,
      endMinute: 240,
    };
    operatorStateMock.get.mockResolvedValue({
      canonicalId: 'vm:101',
      monitoringMode: 'normal',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      autoRemediationPolicy: { enabled: false, capabilityNames: [] },
      maintenanceRecurrence: recurrence,
      maintenanceScope: 'resource_and_descendants',
      setAt: '2026-08-11T09:00:00Z',
    });
    operatorStateMock.set.mockResolvedValue({});
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    fireEvent.click(screen.getByText('Monitoring'));
    fireEvent.click(screen.getByText('Mute all attention'));

    await waitFor(() => {
      expect(operatorStateMock.set).toHaveBeenCalledWith(
        'vm:101',
        expect.objectContaining({
          monitoringMode: 'muted',
          maintenanceRecurrence: recurrence,
          maintenanceScope: 'resource_and_descendants',
        }),
        { expectedOrgID: 'default' },
      );
    });
  });

  it('gives the Monitoring trigger and menu items touch-safe sizing and keyboard focus styling', async () => {
    operatorStateMock.get.mockResolvedValue(null);
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    const trigger = screen.getByRole('button', { name: 'Monitoring' });
    expect(trigger.className).toContain('min-h-11');
    expect(trigger.className).toContain('focus-visible:ring-2');

    fireEvent.click(trigger);
    const items = await screen.findAllByRole('menuitem');
    expect(items.length).toBeGreaterThanOrEqual(4);
    for (const item of items) {
      expect(item.className).toContain('focus:bg-surface-hover');
      expect(item.className).toContain('focus-visible:ring-2');
    }
  });

  it('loads and highlights the current monitoring mode when the menu opens', async () => {
    operatorStateMock.get.mockResolvedValue({
      canonicalId: 'vm:101',
      monitoringMode: 'expected_offline',
      lifecycleState: 'active',
      intentionallyOffline: true,
      neverAutoRemediate: false,
      autoRemediationPolicy: { enabled: false, capabilityNames: [] },
      setAt: '2026-12-06T12:00:00Z',
    });
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Monitoring' }));
    const expectedOffline = await screen.findByRole('menuitem', { name: /Expected offline/ });
    await waitFor(() => expect(expectedOffline).toHaveAttribute('aria-current', 'true'));
    expect(expectedOffline).toHaveTextContent('Current');
    expect(screen.getByRole('menuitem', { name: /Normal monitoring/ })).not.toHaveAttribute(
      'aria-current',
    );
  });

  it('disables the trigger while saving and ignores late completion after unmount', async () => {
    let resolveSave!: (value: Record<string, unknown>) => void;
    operatorStateMock.get.mockResolvedValue(null);
    operatorStateMock.set.mockReturnValue(
      new Promise((resolve) => {
        resolveSave = resolve;
      }),
    );
    const { unmount } = render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    const trigger = screen.getByRole('button', { name: 'Monitoring' });
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole('menuitem', { name: /Mute all attention/ }));
    await waitFor(() => expect(trigger).toBeDisabled());
    expect(trigger).toHaveAttribute('aria-busy', 'true');

    unmount();
    resolveSave({});
    await Promise.resolve();
    const { notificationStore } = await import('@/stores/notifications');
    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  it('hides the Monitoring control in read-only and monitoring:read-only token sessions', () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    const { unmount } = render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));
    expect(screen.queryByRole('button', { name: 'Monitoring' })).not.toBeInTheDocument();
    unmount();

    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: ['monitoring:read'],
    });
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));
    expect(screen.queryByRole('button', { name: 'Monitoring' })).not.toBeInTheDocument();
  });

  it('surfaces inline error and retry when loading current monitoring policy fails', async () => {
    operatorStateMock.get
      .mockRejectedValueOnce(new Error('Backend unavailable'))
      .mockResolvedValueOnce({
        canonicalId: 'vm:101',
        monitoringMode: 'muted',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        autoRemediationPolicy: { enabled: false, capabilityNames: [] },
        setAt: '2026-12-06T12:00:00Z',
      });
    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Monitoring' }));
    const errorBanner = await screen.findByTestId('monitoring-policy-load-error');
    expect(errorBanner).toHaveTextContent('Could not load current monitoring policy.');
    expect(screen.queryByText('Current')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    const mutedChoice = await screen.findByRole('menuitem', { name: /Mute all attention/ });
    await waitFor(() => expect(mutedChoice).toHaveAttribute('aria-current', 'true'));
    expect(screen.queryByTestId('monitoring-policy-load-error')).not.toBeInTheDocument();
  });

  it('invokes onPolicyApplied after saving and aborts stale reads/writes across org switches', async () => {
    setOrgID('org-alpha');
    let resolvePolicyRead!: (value: unknown) => void;
    operatorStateMock.get.mockResolvedValueOnce(null).mockReturnValueOnce(
      new Promise((resolve) => {
        resolvePolicyRead = resolve;
      }),
    );
    operatorStateMock.set.mockResolvedValue({
      canonicalId: 'vm:101',
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      setAt: '2026-12-29T02:00:00Z',
    });
    const onPolicyApplied = vi.fn();

    render(() => (
      <ResourceMonitoringPolicyAction
        resourceId="vm:101"
        resourceName="legacy-lxc"
        resourceType="system-container"
        onPolicyApplied={onPolicyApplied}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Monitoring' }));
    await waitFor(() =>
      expect(operatorStateMock.get).toHaveBeenCalledWith('vm:101', { expectedOrgID: 'org-alpha' }),
    );
    fireEvent.click(screen.getByRole('menuitem', { name: /Mute all attention/ }));

    // Switch organization before applyChoice finishes its pre-write read.
    setOrgID('org-beta');
    eventBus.emit('org_switched', 'org-beta');
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();

    resolvePolicyRead(null);
    await Promise.resolve();
    await Promise.resolve();
    expect(operatorStateMock.set).not.toHaveBeenCalled();
    expect(onPolicyApplied).not.toHaveBeenCalled();
    const { notificationStore } = await import('@/stores/notifications');
    expect(notificationStore.success).not.toHaveBeenCalled();

    // A fresh save in org-beta succeeds with org-beta's expectedOrgID and invokes onPolicyApplied.
    operatorStateMock.get.mockResolvedValue(null);
    fireEvent.click(screen.getByRole('button', { name: 'Monitoring' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: /Mute all attention/ }));
    await waitFor(() => expect(onPolicyApplied).toHaveBeenCalledTimes(1));
    expect(operatorStateMock.set).toHaveBeenCalledWith(
      'vm:101',
      expect.objectContaining({ monitoringMode: 'muted' }),
      { expectedOrgID: 'org-beta' },
    );
  });
});
