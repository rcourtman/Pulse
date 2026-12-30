import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { IncidentEventFilters } from '../IncidentEventFilters';

describe('IncidentEventFilters', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('shows the selection before opening the event filters', () => {
    const [filters, setFilters] = createSignal(new Set(['alert_fired']));

    const { container } = render(() => (
      <IncidentEventFilters
        filters={filters}
        setFilters={setFilters}
        variant="panel"
        showQuickSelection
      />
    ));

    const toggle = container.querySelector('summary')!;
    expect(toggle).toHaveTextContent('Filter events: Fired');
    const fired = screen.getByText('Fired', { selector: 'button' });
    expect(fired).not.toBeVisible();
    fireEvent.click(toggle);
    expect(fired).toBeVisible();
    fireEvent.click(fired);
    expect(toggle).toHaveTextContent('Filter events: None');
    fireEvent.click(toggle);
    expect(fired).not.toBeVisible();
    expect(filters().size).toBe(0);

    fireEvent.click(toggle);
    fireEvent.click(screen.getByRole('button', { name: 'All' }));
    expect(toggle).toHaveTextContent('Filter events: All');
    fireEvent.click(toggle);
    expect(fired).not.toBeVisible();
    expect(filters().size).toBe(10);

    fireEvent.click(toggle);
    fireEvent.click(fired);
    expect(toggle).toHaveTextContent('All except Fired');
    fireEvent.click(screen.getByRole('button', { name: 'Command' }));
    expect(toggle).toHaveTextContent('8 of 10');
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

    const label = screen.getByText('Filters');
    expect(label.closest('summary')).toHaveTextContent('Fired, Note');
    fireEvent.click(label.closest('summary')!);
    expect(screen.getByRole('group', { name: 'Filter timeline events' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByRole('button', { name: 'None' })).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByRole('button', { name: 'Fired' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Acknowledged' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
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
    expect(screen.getByRole('button', { name: 'Acknowledged' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });

  it('renders panel filters without quick selection controls', () => {
    const [filters, setFilters] = createSignal(new Set(['alert_fired']));

    render(() => (
      <IncidentEventFilters filters={filters} setFilters={setFilters} variant="panel" />
    ));

    fireEvent.click(screen.getByText('Filter events:').closest('summary')!);
    expect(screen.queryByText('All')).not.toBeInTheDocument();
    expect(screen.queryByText('None')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('Acknowledged'));
    expect(filters().has('alert_acknowledged')).toBe(true);
  });
});
