import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { AlertResourceMetricEditor } from '../AlertResourceMetricEditor';
import { AlertResourceTableMobile } from '../AlertResourceTableMobile';
import { AlertResourceTableRow } from '../AlertResourceTableRow';
import { ResourceTable, type Resource, type ResourceTableProps } from '../ResourceTable';

const makeResource = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'vm-101',
  name: 'web-edge-01',
  type: 'guest',
  status: 'running',
  disabled: false,
  hasOverride: false,
  thresholds: {},
  defaults: { cpu: 80, memory: 85 },
  ...overrides,
});

const makeTableProps = (overrides: Partial<ResourceTableProps> = {}): ResourceTableProps => ({
  title: 'Guests',
  resources: [makeResource()],
  columns: ['CPU %', 'Memory %'],
  onEdit: vi.fn(),
  onSaveEdit: vi.fn(),
  onCancelEdit: vi.fn(),
  onRemoveOverride: vi.fn(),
  editingId: () => null,
  editingThresholds: () => ({}),
  setEditingThresholds: vi.fn(),
  formatMetricValue: (_metric, value) => `${value ?? 0}%`,
  hasActiveAlert: () => false,
  editingNote: () => '',
  setEditingNote: vi.fn(),
  globalDefaults: { cpu: 80, memory: -1 },
  setGlobalDefaults: vi.fn(),
  setHasUnsavedChanges: vi.fn(),
  showOfflineAlertsColumn: true,
  ...overrides,
});

describe('AlertResourceTable usability and semantic tokens', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('keeps explicit border-border and semantic focus styling on card metric editors when off or enabled', () => {
    render(() => (
      <div>
        <AlertResourceMetricEditor
          metric="memory"
          column="Memory %"
          scope="default"
          layout="card"
          value={-1}
          onChange={vi.fn()}
        />
        <AlertResourceMetricEditor
          metric="cpu"
          column="CPU %"
          scope="default"
          layout="card"
          value={80}
          onChange={vi.fn()}
        />
      </div>
    ));

    const offInput = screen.getByLabelText('Memory % default');
    expect(offInput.className).toContain('border-border');
    expect(offInput.className).toContain('text-muted');

    const onInput = screen.getByLabelText('CPU % default');
    expect(onInput.className).toContain('border-border');
    expect(onInput.className).toContain('bg-surface');
    expect(onInput.className).toContain('focus:ring-blue-500');
  });

  it('uses border-border on mobile metric grid dividers and text-muted instead of low-contrast slate labels', () => {
    const { container } = render(() => (
      <AlertResourceTableMobile
        table={makeTableProps({
          groupedResources: { 'pve-prod-01': [makeResource()] },
          resources: undefined,
        })}
        hasRows={() => true}
        hasCustomGlobalDefaults={() => false}
        activeMetricInput={() => null}
        setActiveMetricInput={vi.fn()}
      />
    ));

    const divider = container.querySelector('.grid.border-t');
    expect(divider).not.toBeNull();
    expect(divider?.className).toContain('border-border');
    expect(container.querySelector('.text-slate-500')).toBeNull();
    expect(container.querySelector('.text-slate-400')).toBeNull();
  });

  it('gives desktop metric threshold cells focus-visible rings and renders disabled names with text-muted', () => {
    const { container } = render(() => (
      <table>
        <tbody>
          <AlertResourceTableRow
            resource={makeResource({ disabled: true })}
            columns={['CPU %']}
            editingId={() => null}
            editingThresholds={() => ({})}
            setEditingThresholds={vi.fn()}
            formatMetricValue={(_metric, value) => `${value ?? 0}%`}
            hasActiveAlert={() => false}
            onEdit={vi.fn()}
            onSaveEdit={vi.fn()}
            onCancelEdit={vi.fn()}
            onRemoveOverride={vi.fn()}
            editingNote={() => ''}
            setEditingNote={vi.fn()}
            activeMetricInput={() => null}
            isActiveLayout={() => true}
            setActiveMetricInput={vi.fn()}
            showOfflineAlertsColumn
          />
        </tbody>
      </table>
    ));

    const metricTrigger = screen.getByRole('button', {
      name: /Edit CPU % threshold for web-edge-01/,
    });
    expect(metricTrigger.className).toContain('focus-visible:ring-2');
    expect(screen.getByText('web-edge-01').className).toContain('text-muted');
    expect(container.querySelector('.text-slate-500')).toBeNull();
    expect(container.querySelector('.text-slate-400')).toBeNull();
  });

  it.each(['Backup', 'Snapshot'])(
    'keeps the focused desktop %s badge in sync when the same guest is updated',
    (column) => {
      const [enabled, setEnabled] = createSignal(false);
      const toggle = () => setEnabled((value) => !value);
      const props = makeTableProps({
        resources: undefined,
        columns: ['Backup', 'Snapshot'],
        onToggleBackup: column === 'Backup' ? toggle : vi.fn(),
        onToggleSnapshot: column === 'Snapshot' ? toggle : vi.fn(),
      });
      render(() => (
        <ResourceTable
          {...props}
          groupedResources={{
            node: [makeResource({ [column.toLowerCase()]: { enabled: enabled() } })],
          }}
        />
      ));

      const name = `${column} alerts for web-edge-01`;
      const badge = screen.getByRole('button', { name: `${name}: Disabled` });
      expect(badge.closest('tr')).not.toBeNull();
      badge.focus();
      for (const state of ['Enabled', 'Disabled']) {
        fireEvent.click(badge);
        expect(badge).toHaveFocus();
        expect(badge).toHaveTextContent(state);
        expect(badge).toHaveAccessibleName(`${name}: ${state}`);
        expect(badge).toHaveAttribute('aria-pressed', String(state === 'Enabled'));
        expect(badge.title).toContain(`${column} alerts ${state.toLowerCase()}.`);
      }
    },
  );

  it('exposes global default reset, per-metric alert delays, and bulk selection in card layout', () => {
    const onResetDefaults = vi.fn();
    const onMetricDelayChange = vi.fn();
    const setHasUnsavedChanges = vi.fn();
    const toggleSelection = vi.fn();
    const toggleAll = vi.fn();
    const [showDelayRow, setShowDelayRow] = createSignal(false);
    const [selectedIds] = createSignal(new Set<string>(['vm-101']));

    render(() => (
      <AlertResourceTableMobile
        table={makeTableProps({
          resources: [
            makeResource({
              id: 'vm-101',
              name: 'web-edge-01',
              hasOverride: true,
              note: 'Database failover headroom',
            }),
            makeResource({ id: 'vm-102', name: 'db-primary-02' }),
          ],
          columns: ['CPU %', 'Memory %', 'Backup'],
          globalDefaults: { cpu: 92, memory: 85 },
          factoryDefaults: { cpu: 80, memory: 85 },
          onResetDefaults,
          showDelayColumn: true,
          globalDelaySeconds: 10,
          metricDelaySeconds: { cpu: 25 },
          onMetricDelayChange,
          setHasUnsavedChanges,
          onBulkEdit: vi.fn(),
        })}
        hasRows={() => true}
        hasCustomGlobalDefaults={() => true}
        activeMetricInput={() => null}
        setActiveMetricInput={vi.fn()}
        showDelayRow={showDelayRow}
        setShowDelayRow={setShowDelayRow}
        selectedIds={selectedIds}
        toggleSelection={toggleSelection}
        toggleAll={toggleAll}
        allSelected={() => false}
        someSelected={() => true}
      />
    ));

    // Reset factory defaults button
    fireEvent.click(screen.getByRole('button', { name: 'Reset to factory defaults' }));
    expect(onResetDefaults).toHaveBeenCalledTimes(1);

    // Overridden card shows Custom badge and saved override note
    expect(screen.getAllByText('Custom')).toHaveLength(2);
    expect(screen.getByText('Database failover headroom')).toBeTruthy();

    // Per-metric alert delay settings expand and save changes (omitting Backup)
    fireEvent.click(screen.getByRole('button', { name: 'Show alert delay settings' }));
    const cpuDelayInput = screen.getByLabelText('CPU % alert delay in seconds') as HTMLInputElement;
    expect(cpuDelayInput.value).toBe('25');
    expect(screen.queryByLabelText('Backup alert delay in seconds')).toBeNull();
    fireEvent.input(cpuDelayInput, { target: { value: '45' } });
    expect(onMetricDelayChange).toHaveBeenCalledWith('cpu', 45);
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);

    // Bulk selection toolbar + per-card checkboxes
    const selectAll = screen.getByRole('checkbox', {
      name: 'Select all resources',
    }) as HTMLInputElement;
    expect(selectAll.indeterminate).toBe(true);
    fireEvent.click(selectAll);
    expect(toggleAll).toHaveBeenCalledWith(true);

    fireEvent.click(screen.getByRole('checkbox', { name: 'Select db-primary-02' }));
    expect(toggleSelection).toHaveBeenCalledWith('vm-102', true);
  });

  it('shows the wait the server applies and saves a shorter one in card layout', () => {
    const onMetricDelayChange = vi.fn();
    const [showDelayRow, setShowDelayRow] = createSignal(true);
    render(() => (
      <AlertResourceTableMobile
        table={makeTableProps({
          resources: [makeResource({ id: 'vm-101', name: 'web-edge-01' })],
          columns: ['CPU %', 'Disk %'],
          globalDefaults: { cpu: 80, disk: 90 },
          showDelayColumn: true,
          globalDelaySeconds: 5,
          metricDelaySeconds: {},
          onMetricDelayChange,
        })}
        hasRows={() => true}
        hasCustomGlobalDefaults={() => false}
        activeMetricInput={() => null}
        setActiveMetricInput={vi.fn()}
        showDelayRow={showDelayRow}
        setShowDelayRow={setShowDelayRow}
      />
    ));

    const cpu = screen.getByLabelText('CPU % alert delay in seconds') as HTMLInputElement;
    const disk = screen.getByLabelText('Disk % alert delay in seconds') as HTMLInputElement;
    expect(cpu.placeholder).toBe('300');
    expect(disk.placeholder).toBe('5');

    // 5 is no longer the CPU default, so it has to be saved, not dropped.
    fireEvent.input(cpu, { target: { value: '5' } });
    expect(onMetricDelayChange).toHaveBeenLastCalledWith('cpu', 5);
    fireEvent.input(cpu, { target: { value: '300' } });
    expect(onMetricDelayChange).toHaveBeenLastCalledWith('cpu', null);
    fireEvent.input(disk, { target: { value: '5' } });
    expect(onMetricDelayChange).toHaveBeenLastCalledWith('disk', null);
  });

  it('respects editable=false, shows dockerHost revert, and renders empty filter state in card layout', () => {
    const onRemoveOverride = vi.fn();

    render(() => (
      <AlertResourceTableMobile
        table={makeTableProps({
          resources: [
            makeResource({
              id: 'k8s-ns-1',
              name: 'production',
              type: 'k8sNamespace',
              editable: false,
            }),
            makeResource({
              id: 'docker-host-1',
              name: 'docker-prod-01',
              type: 'dockerHost',
              editable: false,
              disableConnectivity: true,
            }),
          ],
          columns: ['CPU %'],
          onRemoveOverride,
          onToggleNodeConnectivity: vi.fn(),
        })}
        hasRows={() => true}
        hasCustomGlobalDefaults={() => false}
        activeMetricInput={() => null}
        setActiveMetricInput={vi.fn()}
      />
    ));

    expect(screen.queryByRole('button', { name: /Edit thresholds for production/i })).toBeNull();
    expect(
      screen.queryByRole('button', { name: /Edit CPU % threshold for production/i }),
    ).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Revert to defaults for docker-prod-01' }));
    expect(onRemoveOverride).toHaveBeenCalledWith('docker-host-1');
    expect(screen.getByText('Custom')).toBeTruthy();

    cleanup();

    // Filtered zero-match state shows emptyMessage even when globalDefaults is set
    render(() => (
      <AlertResourceTableMobile
        table={makeTableProps({
          resources: [],
          emptyMessage: 'No guests match your filter.',
        })}
        hasRows={() => true}
        hasCustomGlobalDefaults={() => false}
        activeMetricInput={() => null}
        setActiveMetricInput={vi.fn()}
      />
    ));
    expect(screen.getByText('No guests match your filter.')).toBeTruthy();

    cleanup();

    // Global-defaults-only tables (no resources/groupedResources props) do not render a bogus empty box
    render(() => (
      <AlertResourceTableMobile
        table={makeTableProps({
          resources: undefined,
          groupedResources: undefined,
          emptyMessage: 'No backup defaults.',
        })}
        hasRows={() => true}
        hasCustomGlobalDefaults={() => false}
        activeMetricInput={() => null}
        setActiveMetricInput={vi.fn()}
      />
    ));
    expect(screen.queryByText('No backup defaults.')).toBeNull();
  });
});
