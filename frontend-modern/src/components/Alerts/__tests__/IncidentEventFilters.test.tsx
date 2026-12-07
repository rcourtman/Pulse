import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { IncidentEventFilters } from '../IncidentEventFilters';

describe('IncidentEventFilters', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('renders compact filters with quick selection controls', () => {
    const [filters, setFilters] = createSignal(new Set(['alert_fired', 'note']));

    render(() => (
      <IncidentEventFilters
        filters={filters}
        setFilters={setFilters}
        variant="compact"
        showQuickSelection
      />
    ));

    expect(screen.getByRole('group', { name: 'Filter timeline events' })).toBeInTheDocument();
    expect(screen.getByText('Filters')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByRole('button', { name: 'None' })).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByRole('button', { name: 'Fired' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Ack' })).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByRole('button', { name: 'Fired' })).toHaveClass('min-h-11', 'sm:min-h-0');

    fireEvent.click(screen.getByText('None'));
    expect(filters().size).toBe(0);
    expect(screen.getByRole('button', { name: 'None' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Fired' })).toHaveAttribute('aria-pressed', 'false');

    fireEvent.click(screen.getByText('All'));
    expect(filters().has('alert_fired')).toBe(true);
    expect(filters().has('note')).toBe(true);
    expect(filters().has('runbook')).toBe(true);
    expect(screen.getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Ack' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('renders panel filters without quick selection controls', () => {
    const [filters, setFilters] = createSignal(new Set(['alert_fired']));

    render(() => (
      <IncidentEventFilters filters={filters} setFilters={setFilters} variant="panel" />
    ));

    expect(screen.getByText('Filter events:')).toBeInTheDocument();
    expect(screen.queryByText('All')).not.toBeInTheDocument();
    expect(screen.queryByText('None')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('Ack'));
    expect(filters().has('alert_acknowledged')).toBe(true);
  });
});
