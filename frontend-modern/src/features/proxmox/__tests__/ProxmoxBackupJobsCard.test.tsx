import { fireEvent, render, screen, within } from '@solidjs/testing-library';
import { describe, expect, it, vi } from 'vitest';
import { ProxmoxBackupJobsCard } from '../ProxmoxBackupJobsCard';
import { parseBackupJobsPayload } from '../proxmoxBackupJobs';
import type { BackupJobsDay, BackupJobsPayload } from '../proxmoxBackupJobs';

const hoverCapable = vi.hoisted(() => ({ value: true }));
vi.mock('@/components/shared/hoverCapability', () => ({
  supportsHoverTooltips: () => hoverCapable.value,
}));

const counts = (success = 0, failed = 0, running = 0) => ({
  success,
  failed,
  warning: 0,
  running,
  unknown: 0,
});

const days = (overrides: Partial<Record<number, Partial<BackupJobsDay>>> = {}): BackupJobsDay[] =>
  Array.from({ length: 14 }, (_, i) => ({
    date: `2026-10-${String(19 + i).padStart(2, '0')}`,
    historyState: 'complete' as const,
    counts: counts(10),
    failures: [],
    ...overrides[i],
  }));

const payload = (overrides: Partial<BackupJobsPayload> = {}): BackupJobsPayload => ({
  historyState: 'complete',
  timezone: 'UTC',
  last24h: {
    historyState: 'complete',
    counts: counts(456, 35, 33),
    failures: [
      { workloadId: 'vm-1', workloadName: 'web', instance: 'lab', at: '', outcome: 'failed' },
      { workloadId: 'vm-2', workloadName: 'db', instance: 'lab', at: '', outcome: 'failed' },
      { workloadId: 'vm-3', workloadName: 'cache', instance: 'lab', at: '', outcome: 'warning' },
    ],
  },
  days: days(),
  ...overrides,
});

describe('ProxmoxBackupJobsCard', () => {
  it('shows the last 24 hours as outcome pills and names failures on hover', () => {
    const { container } = render(() => <ProxmoxBackupJobsCard jobs={payload()} />);
    const pills = container.querySelectorAll('[data-backup-jobs-pill]');
    expect([...pills].map((pill) => pill.textContent)).toEqual([
      '456 ok',
      '33 running',
      '35 failed',
    ]);
    // Warnings are not named as failures.
    expect(container.querySelector('[data-backup-jobs-pill="failed"]')).toHaveAttribute(
      'title',
      'web, db',
    );
  });

  it('draws one bar per day and outlines days Pulse did not fully observe', () => {
    render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({
          historyState: 'partial',
          days: days({
            0: { historyState: 'partial', counts: counts() },
            13: { counts: counts(3, 1) },
          }),
        })}
      />
    ));
    const list = within(screen.getByRole('list', { name: 'Backups per day, last 14 days' }));
    const items = list.getAllByRole('listitem');
    expect(items).toHaveLength(14);
    expect(items[0]).toHaveAttribute('data-backup-jobs-day', 'partial');
    expect(items[0]).toHaveClass('border-dashed');
    expect(items[13]).toHaveAttribute('data-backup-jobs-day', 'observed');
    expect(items[13]).toHaveTextContent('3 ok, 1 failed');
    expect(items[0]).toHaveTextContent('no outcomes observed (not fully observed)');
  });

  it("names the pills' window, and only that window, in the header", () => {
    const { container } = render(() => <ProxmoxBackupJobsCard jobs={payload()} />);
    const header = container.querySelector('[data-backup-jobs-last24h]')!;
    expect(header).toHaveTextContent(/^24hLast 24h/);
    // The chart's span is on its axis; a "14 days" title beside the 24-hour
    // pills read as if they were the chart's totals.
    expect(container).not.toHaveTextContent('14 days');
    expect(container.querySelector('[data-backup-jobs-incomplete]')).toBeNull();
  });

  it('counts a single warning in the singular', () => {
    const { container } = render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({
          last24h: {
            historyState: 'complete',
            counts: { ...counts(12), warning: 1 },
            failures: [],
          },
        })}
      />
    ));
    expect(container.querySelector('[data-backup-jobs-pill="warning"]')).toHaveTextContent(
      /^1 warning$/,
    );
  });

  it('says plainly when Pulse saw only part of the last 24 hours', () => {
    const { container } = render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({
          last24h: { historyState: 'partial', counts: counts(12), failures: [] },
        })}
      />
    ));
    const tag = container.querySelector('[data-backup-jobs-incomplete]');
    expect(tag).toHaveTextContent(/^incomplete data$/);
    expect(tag).toHaveAttribute(
      'title',
      'Pulse did not see the whole last 24 hours, so these counts may be low',
    );
  });

  it('reports recorded history, not job activity up to the request, for a complete zero', () => {
    const { container } = render(() => {
      const jobs = parseBackupJobsPayload({
        data: {
          ...payload({
            days: days().map((day, i) => ({ ...day, date: `2026-10-${18 + i}` })),
          }),
          last24h: {
            start: '2026-10-30T12:00:00Z',
            // A healthy poll can mark history complete even though the
            // request at 12:00 UTC is one minute newer than this cutoff.
            end: '2026-10-31T11:59:00Z',
            historyState: 'complete',
            counts: counts(),
            failures: [],
          },
        },
      });
      if (!jobs) throw new Error('Expected valid backup jobs history');
      return <ProxmoxBackupJobsCard jobs={jobs} />;
    });
    const summary = container.querySelector('[data-backup-jobs-last24h]');
    expect(summary).toHaveTextContent('No jobs recorded');
    expect(summary).not.toHaveTextContent('incomplete data');
    expect(summary?.querySelector('[data-backup-jobs-pill]')).toBeNull();
    expect(container.querySelector('[data-backup-jobs-day="observed"]')).toHaveTextContent('10 ok');
  });

  it('does not infer zero jobs from an incomplete 24-hour window without observations', () => {
    const { container } = render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({ last24h: { historyState: 'partial', counts: counts(), failures: [] } })}
      />
    ));
    const summary = container.querySelector('[data-backup-jobs-last24h]');
    expect(summary).toHaveTextContent('No outcomes observed');
    expect(summary).toHaveTextContent('incomplete data');
    expect(summary?.querySelector('[data-backup-jobs-pill]')).toBeNull();
    expect(container.querySelector('[data-backup-jobs-day="observed"]')).toHaveTextContent('10 ok');
  });

  it('never presents unreadable history as counts', () => {
    const { container } = render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({
          historyState: 'unavailable',
          last24h: { historyState: 'unavailable', counts: counts(), failures: [] },
          days: days(
            Object.fromEntries(
              Array.from({ length: 14 }, (_, i) => [
                i,
                { historyState: 'unavailable', counts: counts() },
              ]),
            ),
          ),
        })}
      />
    ));
    expect(container).toHaveTextContent('History unavailable');
    expect(container.querySelector('[data-backup-jobs-pill]')).toBeNull();
  });

  const failure = (workloadName: string, outcome = 'failed') => ({
    workloadId: workloadName,
    workloadName,
    instance: 'lab',
    at: '',
    outcome,
  });

  it('shows the day and names who failed when a bar is hovered or focused', async () => {
    render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({
          days: days({
            2: {
              counts: { ...counts(9, 2), warning: 1 },
              failures: [failure('web'), failure('db'), failure('cache', 'warning')],
            },
          }),
        })}
      />
    ));
    const bar = screen.getAllByRole('button')[2];
    expect(document.querySelector('[data-backup-jobs-tooltip]')).toBeNull();

    await fireEvent.mouseEnter(bar);
    const tip = document.querySelector('[data-backup-jobs-tooltip]')!;
    expect(tip).toHaveTextContent('2');
    expect(tip).toHaveTextContent('web, db');
    expect(tip).toHaveTextContent('cache');
    expect(tip).toHaveTextContent('ok');

    await fireEvent.mouseLeave(bar);
    expect(document.querySelector('[data-backup-jobs-tooltip]')).toBeNull();

    await fireEvent.focus(bar);
    expect(document.querySelector('[data-backup-jobs-tooltip]')).not.toBeNull();
    await fireEvent.blur(bar);
    expect(document.querySelector('[data-backup-jobs-tooltip]')).toBeNull();
  });

  it('reports a clicked day, marks it, and says who failed without needing hover', async () => {
    const onSelectDay = vi.fn();
    const jobs = payload({
      days: days({ 2: { counts: counts(9, 2), failures: [failure('web'), failure('db')] } }),
    });
    const { container } = render(() => (
      <ProxmoxBackupJobsCard jobs={jobs} selectedDay="2026-10-21" onSelectDay={onSelectDay} />
    ));
    const bars = screen.getAllByRole('button');
    expect(bars[2]).toHaveAttribute('aria-pressed', 'true');
    expect(bars[3]).toHaveAttribute('aria-pressed', 'false');
    expect(bars[3]).toHaveClass('opacity-40');
    // Hover must not repaint the chosen bar's outline while the pointer is on it.
    expect(bars[2]).toHaveClass('outline-blue-500');
    expect(bars[2]).not.toHaveClass('hover:outline-border');
    expect(container.querySelector('[data-backup-jobs-chosen-day]')).toHaveTextContent(
      'Guests with failures: web, db',
    );

    // Hover already named who failed, so a click can move on to the list.
    await fireEvent.click(bars[5]);
    expect(onSelectDay).toHaveBeenLastCalledWith('2026-10-24', { reveal: true });
    await fireEvent.click(bars[2], { detail: 1 });
    expect(onSelectDay).toHaveBeenLastCalledWith('2026-10-21', { reveal: true });
    await fireEvent.click(bars[2], { detail: 0 });
    expect(onSelectDay).toHaveBeenLastCalledWith('2026-10-21', { reveal: false });

    // Without hover this card is the only place that says who failed.
    hoverCapable.value = false;
    try {
      await fireEvent.click(bars[5]);
      expect(onSelectDay).toHaveBeenLastCalledWith('2026-10-24', { reveal: true });
      await fireEvent.click(bars[2]);
      expect(onSelectDay).toHaveBeenLastCalledWith('2026-10-21', { reveal: false });
    } finally {
      hoverCapable.value = true;
    }
  });

  it('shows warning and failure names separately without replacing the selected day counts', async () => {
    const names = Array.from({ length: 10 }, (_, i) => failure(`warning-guest-${i}`, 'warning'));
    const onSelectDay = vi.fn();
    const { container } = render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({
          days: days({
            2: {
              counts: { ...counts(9, 1, 3), warning: 10, unknown: 2 },
              historyState: 'partial',
              failures: [failure('failed-guest'), ...names],
            },
          }),
        })}
        selectedDay="2026-10-21"
        onSelectDay={onSelectDay}
      />
    ));
    const detail = container.querySelector('[data-backup-jobs-chosen-day]')!;
    expect(detail).toHaveTextContent('9 ok, 2 unknown, 3 running, 10 warnings, 1 failed');
    expect(detail).toHaveTextContent('not fully observed');
    expect(detail).toHaveTextContent('Guests with failures: failed-guest');
    expect(detail).toHaveTextContent('Guests with warnings: warning-guest-0');
    expect(detail).not.toHaveTextContent('warning-guest-9');
    const bar = screen.getByRole('button', { name: /Oct 21: 9 ok/ });
    expect(bar).toHaveAccessibleDescription(/Guests with warnings: warning-guest-0/);

    await fireEvent.click(bar, { detail: 0 });
    expect(onSelectDay).toHaveBeenLastCalledWith('2026-10-21', { reveal: false });
    await fireEvent.click(bar, { detail: 1 });
    expect(onSelectDay).toHaveBeenLastCalledWith('2026-10-21', { reveal: true });

    const more = screen.getByRole('button', { name: 'Show 2 more guests with warnings' });
    await fireEvent.click(more);
    expect(more).toHaveAttribute('aria-expanded', 'true');
    expect(detail).toHaveTextContent('warning-guest-9');
    await fireEvent.click(more);
    expect(more).toHaveAttribute('aria-expanded', 'false');
    expect(detail).not.toHaveTextContent('warning-guest-9');
  });

  it('opens the rest of the names and offers the list from a failed day', async () => {
    const onRevealRestorePoints = vi.fn();
    const names = Array.from({ length: 10 }, (_, i) => failure(`guest-${i}`));
    const { container } = render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({ days: days({ 2: { counts: counts(0, 10), failures: names } }) })}
        selectedDay="2026-10-21"
        onRevealRestorePoints={onRevealRestorePoints}
      />
    ));
    const line = container.querySelector('[data-backup-jobs-chosen-day]')!;
    expect(line).toHaveTextContent('10 failed');
    expect(line).toHaveTextContent('Guests with failures: guest-0');
    expect(line).not.toHaveTextContent('guest-9');

    const more = screen.getByRole('button', { name: 'Show 2 more guests with failures' });
    await fireEvent.click(more);
    expect(line).toHaveTextContent('guest-9');
    expect(more).toHaveAccessibleName('Show fewer guests with failures');

    await fireEvent.click(screen.getByRole('button', { name: 'View restore points' }));
    expect(onRevealRestorePoints).toHaveBeenCalledOnce();
  });

  it('leaves the bars undimmed when the chosen day is outside the 14 days', () => {
    const { container } = render(() => (
      <ProxmoxBackupJobsCard jobs={payload()} selectedDay="2026-01-01" />
    ));
    expect(screen.getAllByRole('button')[0]).not.toHaveClass('opacity-40');
    expect(container.querySelector('[data-backup-jobs-chosen-day]')).toBeNull();
  });

  it('uses compact mobile spacing and pill typography so 24h outcome pills fit on one phone row', () => {
    const { container } = render(() => (
      <ProxmoxBackupJobsCard
        jobs={payload({
          last24h: {
            historyState: 'complete',
            counts: { success: 619, failed: 35, warning: 0, running: 33, unknown: 0 },
            failures: [],
          },
        })}
      />
    ));

    const strip = container.querySelector('[data-backup-jobs-last24h]')!;
    expect(strip).toHaveClass('gap-1', 'sm:gap-1.5');
    const failedPill = container.querySelector('[data-backup-jobs-pill="failed"]')!;
    expect(failedPill).toHaveClass('px-1', 'sm:px-1.5', 'text-[10px]', 'sm:text-[11px]');
  });
});
