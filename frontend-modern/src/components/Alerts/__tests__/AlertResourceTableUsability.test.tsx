import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { AlertResourceMetricEditor } from '../AlertResourceMetricEditor';
import { AlertResourceTableMobile } from '../AlertResourceTableMobile';
import { AlertResourceTableRow } from '../AlertResourceTableRow';
import type { Resource, ResourceTableProps } from '../ResourceTable';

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
});
