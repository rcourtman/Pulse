import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Node } from '@/types/api';
import { RootDiskCard } from '../RootDiskCard';

vi.mock('@/components/Workloads/StackedDiskBar', () => ({
  StackedDiskBar: (props: {
    aggregateDisk?: { total?: number; used?: number; free?: number; usage?: number };
    thresholds?: { warning: number; critical: number } | null;
  }) => (
    <div
      data-testid="stacked-disk-bar"
      data-total={props.aggregateDisk?.total}
      data-used={props.aggregateDisk?.used}
      data-usage={props.aggregateDisk?.usage}
      data-warning={props.thresholds?.warning}
      data-critical={props.thresholds?.critical}
    />
  ),
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

const GB = 1024 ** 3;

describe('RootDiskCard', () => {
  it('passes root disk usage as a 0-100 percentage and forwards alert thresholds', () => {
    const node = {
      id: 'pve-01-pve1',
      name: 'pve1',
      disk: { total: 100 * GB, used: 88 * GB, free: 12 * GB, usage: 88 },
    } as Node;

    render(() => <RootDiskCard node={node} thresholds={{ warning: 65, critical: 70 }} />);

    const bar = screen.getByTestId('stacked-disk-bar');
    expect(Number(bar.getAttribute('data-usage'))).toBeCloseTo(88, 5);
    expect(bar).toHaveAttribute('data-warning', '65');
    expect(bar).toHaveAttribute('data-critical', '70');
  });
});
