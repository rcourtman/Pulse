import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';
import type { ZFSPool } from '@/types/api';
import { EnhancedStorageBar } from '../EnhancedStorageBar';

const pool = (state: string): ZFSPool => ({
  name: 'tank',
  state,
  status: '',
  scan: '',
  readErrors: 0,
  writeErrors: 0,
  checksumErrors: 0,
  devices: [],
});

const stateWord = (state: string) => {
  const { container } = render(() => (
    <EnhancedStorageBar used={50} free={50} total={100} zfsPool={pool(state)} />
  ));
  fireEvent.mouseEnter(container.querySelector('[data-usage-reading] > *')!);
  return screen.getByText(state);
};

afterEach(cleanup);

// A mirror whose disk was pulled is DEGRADED with every error counter at 0.
describe('EnhancedStorageBar ZFS state', () => {
  it.each([
    ['ONLINE', 'text-emerald-700'],
    ['DEGRADED', 'text-amber-700'],
    ['SUSPENDED', 'text-red-700'],
  ])('colours %s by the state, not only by the error counters', (state, tone) => {
    expect(stateWord(state)).toHaveClass(tone);
  });
});
