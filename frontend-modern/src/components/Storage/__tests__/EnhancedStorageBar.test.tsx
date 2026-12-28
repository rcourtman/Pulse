import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';
import type { ZFSPool } from '@/types/api';
import { EnhancedStorageBar } from '../EnhancedStorageBar';

const pool = (state: string, overrides: Partial<ZFSPool> = {}): ZFSPool => ({
  name: 'tank',
  state,
  status: '',
  scan: '',
  readErrors: 0,
  writeErrors: 0,
  checksumErrors: 0,
  devices: [],
  ...overrides,
});

const stateWord = (state: string, overrides: Partial<ZFSPool> = {}) => {
  const { container } = render(() => (
    <EnhancedStorageBar used={50} free={50} total={100} zfsPool={pool(state, overrides)} />
  ));
  fireEvent.mouseEnter(container.querySelector('[data-usage-reading] > *')!);
  return { container, stateEl: screen.getByText(state) };
};

afterEach(cleanup);

// A mirror whose disk was pulled is DEGRADED with every error counter at 0.
describe('EnhancedStorageBar ZFS state', () => {
  it.each([
    ['ONLINE', 'text-emerald-700'],
    ['DEGRADED', 'text-amber-700'],
    ['SUSPENDED', 'text-red-700'],
  ])('colours %s by the state, not only by the error counters', (state, tone) => {
    expect(stateWord(state).stateEl).toHaveClass(tone);
  });

  it('colours ONLINE red, renders error overlay, and shows data errors when dataErrors > 0', () => {
    const { container, stateEl } = stateWord('ONLINE', { dataErrors: 2 });
    expect(stateEl).toHaveClass('text-red-700');
    expect(screen.getByText('2 data errors (files may be damaged)')).toBeInTheDocument();
    expect(container.querySelector('.border-red-500')).not.toBeNull();
  });
});
