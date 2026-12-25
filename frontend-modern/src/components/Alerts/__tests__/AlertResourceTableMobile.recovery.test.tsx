import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { ResourceTable, type Resource } from '../ResourceTable';

vi.mock('@/hooks/useBreakpoint', () => ({
  useBreakpoint: () => ({
    isMobile: () => true,
    isAtLeast: () => false,
  }),
}));

afterEach(() => {
  cleanup();
});

const baseResource: Resource = {
  id: 'pve-main:pve-core:101',
  name: 'app-vm-01',
  displayName: 'app-vm-01',
  type: 'guest',
  resourceType: 'VM',
  status: 'running',
  hasOverride: true,
  thresholds: { cpu: 92 },
  defaults: { cpu: 80 },
};

const buildTableProps = (overrides: Partial<Parameters<typeof ResourceTable>[0]> = {}) => {
  const [editingId] = createSignal<string | null>(null);
  const [editingThresholds] = createSignal<Record<string, number | undefined>>({});
  const [editingNote] = createSignal('');
  return {
    title: 'VMs & Containers',
    resources: [baseResource],
    columns: ['CPU %'],
    onEdit: vi.fn(),
    onSaveEdit: vi.fn(),
    onCancelEdit: vi.fn(),
    onRemoveOverride: vi.fn(),
    onToggleDisabled: vi.fn(),
    editingId,
    editingThresholds,
    setEditingThresholds: vi.fn(),
    editingNote,
    setEditingNote: vi.fn(),
    formatMetricValue: (_metric: string, value: number | undefined) =>
      value === undefined ? '-' : `${value}%`,
    hasActiveAlert: () => false,
    onBulkEdit: vi.fn(),
    ...overrides,
  };
};

describe('AlertResourceTableMobile recovery and mobile touch targets', () => {
  it('renders an inline Reset filters button in the mobile empty state when onClearFilters is provided', () => {
    const onClearFilters = vi.fn();
    render(() => (
      <ResourceTable
        {...buildTableProps({
          resources: [],
          emptyMessage: 'No VMs or containers match the current filters.',
          onClearFilters,
        })}
      />
    ));

    expect(screen.getByText('No VMs or containers match the current filters.')).toBeInTheDocument();
    const resetButton = screen.getByRole('button', { name: 'Reset filters' });
    expect(resetButton.className).toContain('min-h-11');
    fireEvent.click(resetButton);
    expect(onClearFilters).toHaveBeenCalledTimes(1);
  });

  it('keeps a resource name and its actions in one wrapping row on a phone', () => {
    render(() => <ResourceTable {...buildTableProps()} />);

    const edit = screen.getByRole('button', { name: 'Edit thresholds for app-vm-01' });
    const row = edit.parentElement?.parentElement;
    expect(row).toContainElement(screen.getByRole('checkbox', { name: 'Select app-vm-01' }));
    expect(row).toHaveClass('flex', 'flex-wrap');
    expect(row).not.toHaveClass('flex-col');
  });

  it('gives mobile selection checkboxes and the floating bulk-edit bar 44px touch targets', () => {
    render(() => <ResourceTable {...buildTableProps()} />);

    const checkbox = screen.getByRole('checkbox', { name: 'Select app-vm-01' });
    const touchLabel = checkbox.closest('label');
    expect(touchLabel).not.toBeNull();
    expect(touchLabel?.className).toContain('min-h-11');
    expect(touchLabel?.className).toContain('min-w-11');

    fireEvent.click(checkbox);

    const bulkRegion = screen.getByRole('region', { name: 'Bulk edit selection' });
    expect(bulkRegion).toBeInTheDocument();

    const bulkEditButton = screen.getByRole('button', { name: 'Bulk Edit Settings' });
    expect(bulkEditButton.className).toContain('min-h-11');

    const clearSelectionButton = screen.getByRole('button', { name: 'Clear' });
    expect(clearSelectionButton.className).toContain('min-h-11');
    expect(clearSelectionButton.className).toContain('min-w-11');
  });
});
