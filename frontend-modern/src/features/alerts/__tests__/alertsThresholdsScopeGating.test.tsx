import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  ResourceTable,
  type Resource,
  type ResourceTableProps,
} from '@/components/Alerts/ResourceTable';
import { ThresholdPairValidationBanner } from '@/components/Alerts/Thresholds/ThresholdPairValidationBanner';
import { TagInput } from '@/components/shared/TagInput';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import {
  createDefaultCooldown,
  createDefaultEscalation,
  createDefaultGrouping,
  createDefaultQuietHours,
} from '../helpers';
import ScheduleTabContent from '../tabs/ScheduleTabContent';

const mockIsMobile = vi.fn(() => false);

vi.mock('@/hooks/useBreakpoint', () => ({
  useBreakpoint: () => ({
    isMobile: mockIsMobile,
  }),
}));

vi.mock('@/hooks/useObservedElementWidth', () => ({
  useObservedElementWidth: () => ({
    width: () => 1400,
    setElement: () => undefined,
  }),
}));

const sampleResource = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'node:pve-01',
  name: 'pve-01',
  type: 'node',
  status: 'online',
  hasOverride: true,
  note: 'High burst compute node',
  thresholds: { cpu: 92 },
  defaults: { cpu: 82, memory: 85 },
  ...overrides,
});

function buildResourceTableProps(overrides: Partial<ResourceTableProps> = {}): ResourceTableProps {
  const [editingId] = createSignal<string | null>(null);
  const [editingThresholds, setEditingThresholds] = createSignal<
    Record<string, number | undefined>
  >({});
  const [editingNote, setEditingNote] = createSignal('');

  return {
    title: 'Proxmox Nodes',
    resources: [sampleResource()],
    columns: ['CPU %', 'Memory %'],
    onEdit: vi.fn(),
    onSaveEdit: vi.fn(),
    onCancelEdit: vi.fn(),
    onRemoveOverride: vi.fn(),
    onToggleDisabled: vi.fn(),
    onToggleNodeConnectivity: vi.fn(),
    onConfigureResourceIntent: vi.fn(),
    showOfflineAlertsColumn: true,
    editingId,
    editingThresholds,
    setEditingThresholds,
    editingNote,
    setEditingNote,
    onBulkEdit: vi.fn(),
    formatMetricValue: (_metric, value) => (value === undefined ? '—' : `${value}%`),
    hasActiveAlert: () => false,
    globalDefaults: { cpu: 82, memory: 85 },
    factoryDefaults: { cpu: 80, memory: 85 },
    setGlobalDefaults: vi.fn(),
    setHasUnsavedChanges: vi.fn(),
    globalDisableFlag: () => false,
    onToggleGlobalDisable: vi.fn(),
    globalDisableOfflineFlag: () => false,
    onToggleGlobalDisableOffline: vi.fn(),
    showDelayColumn: true,
    globalDelaySeconds: 5,
    metricDelaySeconds: { cpu: 15 },
    onMetricDelayChange: vi.fn(),
    onResetDefaults: vi.fn(),
    ...overrides,
  };
}

describe('Alerts thresholds & schedule write-scope gating', () => {
  beforeEach(() => {
    mockIsMobile.mockReturnValue(false);
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: false,
      },
      tokenScopes: ['*'],
      settingsCapabilities: {
        infrastructureRead: true,
        availabilityRead: true,
        systemSettingsRead: true,
        alertPolicyWrite: true,
        relayRead: true,
      } as never,
    });
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it.each([false, true])(
    'disables all threshold mutation controls in ResourceTable when readOnly=true (mobile=%s)',
    (mobile) => {
      mockIsMobile.mockReturnValue(mobile);
      const props = buildResourceTableProps({ readOnly: true });

      render(() => <ResourceTable {...props} />);

      // Saved state remains visible for inspection.
      expect(screen.getByText('Global Defaults')).toBeInTheDocument();
      expect(screen.getByText('pve-01')).toBeInTheDocument();
      expect(screen.getByText('High burst compute node')).toBeInTheDocument();
      expect(screen.getByText('92%')).toBeInTheDocument();

      // Mutation-only controls are hidden.
      expect(screen.queryByLabelText('Select all resources')).not.toBeInTheDocument();
      expect(screen.queryByLabelText(/Edit thresholds for/i)).not.toBeInTheDocument();
      expect(screen.queryByLabelText(/Configure alert delay for/i)).not.toBeInTheDocument();
      expect(screen.queryByLabelText(/Revert to defaults for/i)).not.toBeInTheDocument();
      expect(screen.queryByLabelText(/Reset to factory defaults/i)).not.toBeInTheDocument();
      expect(screen.queryByLabelText(/Edit CPU % threshold for/i)).not.toBeInTheDocument();

      // Global and row toggles/inputs are disabled.
      expect(screen.getByLabelText('Global alerts toggle')).toBeDisabled();
      expect(screen.getByLabelText('CPU % default')).toBeDisabled();
      expect(screen.getByLabelText(/^CPU % default alerts:/)).toBeDisabled();
      expect(screen.getByLabelText(/^Offline alerts default:/)).toBeDisabled();
      expect(screen.getByLabelText('Alerts for pve-01')).toBeDisabled();
      expect(screen.getByLabelText(/^Offline alerts for pve-01:/)).toBeDisabled();

      // Read-only sessions can still expand per-metric alert delays to inspect them,
      // while the delay inputs themselves stay disabled.
      const showDelayBtn = screen.getByLabelText('Show alert delay settings');
      expect(showDelayBtn).not.toBeDisabled();
      fireEvent.click(showDelayBtn);
      const delayInputs = screen.getAllByPlaceholderText('300') as HTMLInputElement[];
      expect(delayInputs.length).toBeGreaterThan(0);
      for (const input of delayInputs) {
        expect(input).toBeDisabled();
      }

      // Clicking disabled controls does not fire mutation callbacks.
      fireEvent.click(screen.getByLabelText('Global alerts toggle'));
      fireEvent.click(screen.getByLabelText('Alerts for pve-01'));
      expect(props.onToggleGlobalDisable).not.toHaveBeenCalled();
      expect(props.onToggleDisabled).not.toHaveBeenCalled();
      expect(props.onEdit).not.toHaveBeenCalled();
      expect(props.setHasUnsavedChanges).not.toHaveBeenCalled();
    },
  );

  it('keeps full interactive controls in ResourceTable when readOnly is false', () => {
    mockIsMobile.mockReturnValue(false);
    const props = buildResourceTableProps({ readOnly: false });

    render(() => <ResourceTable {...props} />);

    expect(screen.getByLabelText('Select all resources')).toBeInTheDocument();
    expect(screen.getByLabelText('Edit thresholds for pve-01')).toBeInTheDocument();
    expect(screen.getByLabelText('Configure alert delay for pve-01')).toBeInTheDocument();
    expect(screen.getByLabelText('Revert to defaults for pve-01')).toBeInTheDocument();
    expect(screen.getByLabelText(/Reset to factory defaults/i)).toBeInTheDocument();
    expect(screen.getByLabelText('CPU % default')).not.toBeDisabled();
    expect(screen.getByLabelText('Global alerts toggle')).not.toBeDisabled();
  });

  it('renders TagInput read-only without remove buttons or text input when disabled', () => {
    const onChange = vi.fn();
    render(() => (
      <TagInput tags={['prod', 'critical']} label="Tag whitelist" disabled onChange={onChange} />
    ));

    expect(screen.getByText('prod')).toBeInTheDocument();
    expect(screen.getByText('critical')).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/Remove /i)).not.toBeInTheDocument();

    cleanup();
    render(() => <TagInput tags={[]} label="Empty tags" disabled onChange={onChange} />);
    expect(screen.getByText('None configured')).toBeInTheDocument();
    expect(onChange).not.toHaveBeenCalled();
  });

  it('keeps ThresholdPairValidationBanner warning visible while hiding quick fixes when hideQuickFixes=true', () => {
    const applyFix = vi.fn();
    render(() => (
      <ThresholdPairValidationBanner
        hideQuickFixes
        issues={[
          {
            id: 'pair-1',
            message: 'Warning must not exceed critical.',
            quickFixes: [{ label: 'Set critical to 80%', apply: applyFix }],
          },
        ]}
      />
    ));

    expect(screen.getByRole('alert')).toHaveTextContent('Warning must not exceed critical.');
    expect(screen.queryByRole('button', { name: 'Set critical to 80%' })).not.toBeInTheDocument();
  });

  it('disables all ScheduleTabContent controls when canWritePolicy is false while showing their values', () => {
    const [quietHours, setQuietHours] = createSignal({
      ...createDefaultQuietHours(),
      enabled: true,
      start: '22:00',
      end: '07:00',
      timezone: 'UTC',
    });
    const [cooldown, setCooldown] = createSignal({
      ...createDefaultCooldown(),
      enabled: true,
      minutes: 15,
      maxAlerts: 3,
    });
    const [grouping, setGrouping] = createSignal({
      ...createDefaultGrouping(),
      enabled: true,
    });
    const [initialNotify, setInitialNotify] = createSignal<'all'>('all');
    const [notifyOnResolve, setNotifyOnResolve] = createSignal(true);
    const [escalation, setEscalation] = createSignal({
      ...createDefaultEscalation(),
      enabled: true,
      levels: [{ after: 15, notify: 'all' as const, destinationIds: ['email'] }],
    });

    const { container } = render(() => (
      <ScheduleTabContent
        canWritePolicy={() => false}
        setHasUnsavedChanges={vi.fn()}
        quietHours={quietHours}
        setQuietHours={setQuietHours}
        cooldown={cooldown}
        setCooldown={setCooldown}
        grouping={grouping}
        setGrouping={setGrouping}
        initialNotify={initialNotify}
        setInitialNotify={setInitialNotify}
        notifyOnResolve={notifyOnResolve}
        setNotifyOnResolve={setNotifyOnResolve}
        escalation={escalation}
        setEscalation={setEscalation}
        escalationDestinations={() => [
          { id: 'email', label: 'Email', kind: 'email', enabled: true },
        ]}
        destinationsAvailable={() => true}
      />
    ));

    expect(screen.queryByRole('button', { name: /Reset to defaults/i })).not.toBeInTheDocument();

    const fieldset = container.querySelector('fieldset');
    expect(fieldset).not.toBeNull();
    expect(fieldset).toBeDisabled();

    // Every input, select, and button inside the disabled fieldset matches :disabled.
    const formControls = Array.from(
      fieldset!.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement>(
        'input, select, button',
      ),
    );
    expect(formControls.length).toBeGreaterThan(10);
    for (const control of formControls) {
      expect(control.matches(':disabled')).toBe(true);
    }

    // The saved values stay readable.
    expect(screen.getByLabelText('Start time')).toHaveValue('22:00');
  });
});
