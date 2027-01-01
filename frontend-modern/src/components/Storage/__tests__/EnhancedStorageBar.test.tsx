import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { AlertConfig } from '@/types/alerts';
import type { ZFSPool } from '@/types/api';
import { resolveMetricDisplayThresholds } from '@/utils/metricThresholds';
import { EnhancedStorageBar } from '../EnhancedStorageBar';

let mockAlertConfig: AlertConfig | null = null;

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    getMetricThresholds: (
      scope: Parameters<typeof resolveMetricDisplayThresholds>[1],
      metric: Parameters<typeof resolveMetricDisplayThresholds>[2],
      resourceIds?: string | string[],
    ) => resolveMetricDisplayThresholds(mockAlertConfig, scope, metric, resourceIds),
  }),
}));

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

afterEach(() => {
  mockAlertConfig = null;
  cleanup();
});

it('says the figures of an S3 datastore are its local cache', () => {
  const { container } = render(() => (
    <EnhancedStorageBar used={50} free={50} total={100} localCache />
  ));
  expect(container).toHaveTextContent('50% (50 B/100 B local cache)');
  fireEvent.mouseEnter(container.querySelector('[data-usage-reading] > *')!);
  expect(screen.getByText('Local cache, not the S3 bucket')).toBeInTheDocument();
});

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

describe('EnhancedStorageBar alert thresholds', () => {
  it('applies per-storage usage overrides when alertResourceIds are provided', () => {
    mockAlertConfig = {
      enabled: true,
      guestDefaults: {},
      nodeDefaults: {},
      storageDefault: { trigger: 85, clear: 80 },
      overrides: {
        'pve1-archive': { usage: { trigger: 95, clear: 90 } },
        'pve1-nvme': { usage: { trigger: 70, clear: 65 } },
      },
    };

    const { container: raised } = render(() => (
      <EnhancedStorageBar used={88} free={12} total={100} alertResourceIds={['pve1-archive']} />
    ));
    expect(raised.querySelector('.progress-fill')).toHaveClass('bg-metric-normal-bg');

    const { container: tightened } = render(() => (
      <EnhancedStorageBar used={74} free={26} total={100} alertResourceIds={['pve1-nvme']} />
    ));
    expect(tightened.querySelector('.progress-fill')).toHaveClass('bg-metric-critical-bg');
  });
});
