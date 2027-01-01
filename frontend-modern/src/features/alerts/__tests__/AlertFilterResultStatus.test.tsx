import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AlertFilterResultStatus } from '../AlertFilterResultStatus';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('AlertFilterResultStatus', () => {
  it('says how many alerts a filter left and stays quiet for live updates', () => {
    vi.useFakeTimers();
    const [filters, setFilters] = createSignal('all');
    const [count, setCount] = createSignal(5);
    render(() => <AlertFilterResultStatus filters={filters()} count={count()} />);

    setCount(6);
    vi.advanceTimersByTime(1000);
    expect(screen.getByRole('status')).toBeEmptyDOMElement();

    setFilters('critical');
    setCount(1);
    vi.advanceTimersByTime(1000);
    expect(screen.getByRole('status')).toHaveTextContent('1 alert shown');

    setCount(2);
    vi.advanceTimersByTime(1000);
    expect(screen.getByRole('status')).toHaveTextContent('1 alert shown');
  });
});
