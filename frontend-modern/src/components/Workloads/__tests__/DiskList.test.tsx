import { describe, it, expect, afterEach } from 'vitest';
import { render, screen, cleanup } from '@solidjs/testing-library';
import { DiskList } from '../DiskList';
import { buildWorkloadsDiskPresentation, getWorkloadsDiskUsagePercent } from '../diskListModel';
import type { Disk } from '@/types/api';
import { createSignal } from 'solid-js';
import { guestDiskDeferrals } from '../__fixtures__/guestDiskDeferrals';

function makeDisk(overrides: Partial<Disk> = {}): Disk {
  const disk = {
    total: 107374182400, // 100 GB
    used: 53687091200, // 50 GB
    free: 53687091200,
    mountpoint: '/',
    type: 'ext4',
    device: '/dev/sda1',
    ...overrides,
  };
  return { usage: (disk.used / disk.total) * 100, ...disk };
}

/** Select the progress bar fill element (the absolutely-positioned inner div with an inline width style). */
function getBarFill(container: HTMLElement): HTMLElement | null {
  return container.querySelector('.absolute.inset-y-0.left-0[style]');
}

afterEach(() => {
  cleanup();
});

describe('filesystem presentation read admission', () => {
  it.each(['last-known', 'unavailable'] as const)(
    'keeps %s readings out of threshold-coloured utilization',
    (state) => {
      const disk = makeDisk();
      const reading = buildWorkloadsDiskPresentation(disk, 0, undefined, state);
      expect(reading.progressValue).toBeNull();
      expect(reading.progressWidth).toBe('0%');
      expect(reading.progressClass).toBe('bg-surface-hover');
      expect(reading.label).toBe('/');
      expect(reading.typeLabel).toBe('EXT4');
      expect(reading.usagePercentLabel).toBe(
        state === 'last-known' ? 'Last known 50%' : 'Usage unavailable',
      );
      expect(reading.usageText).toBe(state === 'last-known' ? '50.0 GB/100 GB' : '?/100 GB');
      expect(disk.used).toBe(53687091200);
    },
  );

  it('does not infer a retained value from capacity or free bytes', () => {
    const reading = buildWorkloadsDiskPresentation(
      makeDisk({ used: undefined }),
      0,
      undefined,
      'last-known',
    );
    expect(reading.usagePercentLabel).toBe('Usage unavailable');
    expect(reading.usageText).toBe('?/100 GB');
    expect(reading.progressValue).toBeNull();
  });
});

describe('DiskList', () => {
  describe('fallback when no disks', () => {
    it('renders fallback "-" when disks array is empty', () => {
      render(() => <DiskList disks={[]} />);
      expect(screen.getByText('-')).toBeInTheDocument();
    });

    it('shows default tooltip when no diskStatusReason', () => {
      render(() => <DiskList disks={[]} />);
      expect(screen.getByText('-')).toHaveAttribute(
        'title',
        'Guest filesystem usage is unavailable. The cause is unknown. Use guest-local filesystem tools. Defer setup and live probes during backups or a guest incident.',
      );
    });

    it.each([
      [
        'agent-not-running',
        'Proxmox could not query the guest agent. This does not prove it is absent or stopped. Defer setup and live probes during backups or a guest incident.',
      ],
      [
        'agent-timeout',
        'Guest request timed out. Completion is uncertain. Do not restart the guest agent during a backup.',
      ],
      [
        'permission-denied',
        "Permission denied. If this VM is an intended monitoring target, review the configured account and token's effective read permissions: VM.Monitor (PVE 8) or VM.GuestAgent.Audit (PVE 9+). Do not widen intentionally scoped access just to clear this error. A denied read does not establish guest or filesystem health. Defer access changes and live probes during backups or a guest incident.",
      ],
      [
        'agent-disabled',
        'Proxmox reports the guest agent disabled in VM configuration. Review guest-OS-specific setup outside backups or guest incidents.',
      ],
      ['no-filesystems', 'No filesystems found. VM may be booting or using a Live ISO.'],
      [
        'special-filesystems-only',
        'Only special filesystems detected (ISO/squashfs). This is normal for Live systems.',
      ],
      ['agent-error', 'Error communicating with guest agent.'],
      ['no-data', 'No disk data available from Proxmox API.'],
      ['vm-stopped', 'Guest filesystem stats unavailable while the VM is stopped.'],
      [
        'no-status',
        'Guest filesystem stats unavailable because Pulse could not read the VM status from Proxmox.',
      ],
      [
        'prev-no-filesystems',
        'Using last known disk stats. No filesystems found. VM may be booting or using a Live ISO.',
      ],
    ] as const)('shows correct tooltip for diskStatusReason="%s"', (reason, expected) => {
      render(() => <DiskList disks={[]} diskStatusReason={reason} />);
      expect(screen.getByText('-')).toHaveAttribute('title', expected);
    });

    it('shows default tooltip for unknown diskStatusReason', () => {
      render(() => <DiskList disks={[]} diskStatusReason="some-unknown-reason" />);
      expect(screen.getByText('-')).toHaveAttribute(
        'title',
        'Guest filesystem usage is unavailable. The cause is unknown. Use guest-local filesystem tools. Defer setup and live probes during backups or a guest incident.',
      );
    });
  });

  describe('rendering disks', () => {
    it.each(guestDiskDeferrals)(
      'keeps retained values and explains %s until fresh data resumes',
      (reason, message) => {
        const [disks, setDisks] = createSignal([makeDisk()]);
        const [status, setStatus] = createSignal<string | undefined>(`prev-${reason}`);
        render(() => <DiskList disks={disks()} diskStatusReason={status()} />);
        expect(screen.getByText(`Using last known disk stats. ${message}`)).toBeInTheDocument();
        expect(screen.getByText('50%')).toBeInTheDocument();
        setDisks([makeDisk({ used: 80530636800, usage: 75 })]);
        setStatus(undefined);
        expect(screen.queryByText(/Using last known/)).not.toBeInTheDocument();
        expect(screen.getByText('75%')).toBeInTheDocument();
      },
    );

    it.each(guestDiskDeferrals)(
      'explains %s without claiming previous values when none exist',
      (reason, message) => {
        render(() => <DiskList disks={[]} diskStatusReason={reason} />);
        expect(screen.getByText('-')).toHaveAttribute('title', message);
        expect(screen.queryByText(/Using last known/)).not.toBeInTheDocument();
      },
    );

    it('renders a single disk with correct label, usage, and type', () => {
      const disk = makeDisk({ mountpoint: '/data', type: 'xfs' });
      render(() => <DiskList disks={[disk]} />);

      expect(screen.getByText('/data')).toBeInTheDocument();
      expect(screen.getByText('XFS')).toBeInTheDocument();
      expect(screen.getByText('50%')).toBeInTheDocument();
      // Should NOT show fallback
      expect(screen.queryByText('-')).not.toBeInTheDocument();
    });

    it('renders multiple disks', () => {
      const disks = [
        makeDisk({ mountpoint: '/', device: '/dev/sda1' }),
        makeDisk({ mountpoint: '/home', device: '/dev/sda2', used: 80530636800, usage: 75 }),
      ];
      render(() => <DiskList disks={disks} />);

      expect(screen.getByText('/')).toBeInTheDocument();
      expect(screen.getByText('/home')).toBeInTheDocument();
    });

    it('shows formatted usage text (used/total) for disks with capacity', () => {
      // 50 GB used / 100 GB total
      const disk = makeDisk({ used: 53687091200, total: 107374182400 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('50.0 GB/100 GB')).toBeInTheDocument();
    });

    it('uses device as label when mountpoint is missing', () => {
      const disk = makeDisk({ mountpoint: undefined, device: '/dev/vda1' });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('/dev/vda1')).toBeInTheDocument();
    });

    it('uses "Unknown" label when both mountpoint and device are missing', () => {
      const disk = makeDisk({ mountpoint: undefined, device: undefined });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('Unknown')).toBeInTheDocument();
    });

    it('sets title attribute on label when label is not "Unknown"', () => {
      const disk = makeDisk({ mountpoint: '/var/log' });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('/var/log')).toHaveAttribute('title', '/var/log');
    });

    it('does not set title attribute when label is "Unknown"', () => {
      const disk = makeDisk({ mountpoint: undefined, device: undefined });
      render(() => <DiskList disks={[disk]} />);
      const label = screen.getByText('Unknown');
      expect(label).not.toHaveAttribute('title');
    });
  });

  describe('usage calculation', () => {
    it('withdraws one incomplete filesystem reading without losing another mount or inventing zero', () => {
      const stable = makeDisk({ mountpoint: '/stable', used: 26843545600 });
      const changing = makeDisk({ mountpoint: '/changing', device: '/dev/sda2' });
      const [disks, update] = createSignal([stable, changing]);
      render(() => <DiskList disks={disks()} />);
      expect(screen.getByText('25%')).toBeInTheDocument();
      expect(screen.getByText('50%')).toBeInTheDocument();

      update([stable, { ...changing, used: undefined }]);
      expect(screen.getByText('25%')).toBeInTheDocument();
      expect(screen.getByText('/changing').parentElement).toHaveTextContent('?/100 GB');
      expect(screen.getByText('—')).toBeInTheDocument();
      expect(screen.queryByText('0%')).not.toBeInTheDocument();
      expect(screen.queryByText('50%')).not.toBeInTheDocument();

      update([stable, { ...changing, used: 0, usage: undefined }]);
      expect(screen.getByText('25%')).toBeInTheDocument();
      expect(screen.getByText('0%')).toBeInTheDocument();
      expect(screen.queryByText('—')).not.toBeInTheDocument();
    });

    it('derives usage percent through the canonical disk-list model', () => {
      const disk = makeDisk({ used: 26843545600, total: 107374182400 });
      expect(getWorkloadsDiskUsagePercent(disk)).toBe(25);
    });

    it('uses the percentage a linked agent reports for a filesystem with reserved space', () => {
      expect(getWorkloadsDiskUsagePercent(makeDisk({ usage: 53 }))).toBe(53);
    });

    it('calculates usage percent correctly', () => {
      // 25 GB used / 100 GB total = 25%
      const disk = makeDisk({ used: 26843545600, total: 107374182400 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('25%')).toBeInTheDocument();
    });

    it('shows 0% for zero used', () => {
      const disk = makeDisk({ used: 0, total: 107374182400 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('0%')).toBeInTheDocument();
    });

    it('shows 100% for fully used disk', () => {
      const disk = makeDisk({ used: 107374182400, total: 107374182400, usage: 100 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('100%')).toBeInTheDocument();
    });

    it('handles zero total gracefully (shows dash instead of percent)', () => {
      const disk = makeDisk({ used: 500, total: 0 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('—')).toBeInTheDocument();
    });

    it('handles negative total gracefully', () => {
      const disk = makeDisk({ used: 500, total: -1 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('—')).toBeInTheDocument();
    });

    it('shows "Usage unavailable" when total is zero', () => {
      const disk = makeDisk({ total: 0 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('Usage unavailable')).toBeInTheDocument();
    });
  });

  describe('progress bar', () => {
    it('sets progress bar width to usage percent', () => {
      const disk = makeDisk({ used: 53687091200, total: 107374182400 }); // 50%
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar).toHaveStyle({ width: '50%' });
    });

    it('caps progress bar width at 100% even when usage exceeds 100', () => {
      const disk = makeDisk({ used: 214748364800, total: 107374182400 }); // 200%
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar).toHaveStyle({ width: '100%' });
    });

    it('applies normal color class for usage below warning threshold', () => {
      // 50% disk usage — below warning (80)
      const disk = makeDisk({ used: 53687091200, total: 107374182400 });
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar!.className).toContain('bg-metric-normal-bg');
    });

    it('applies normal color class at exactly 79% (just below warning)', () => {
      // 79% — boundary just under disk warning threshold of 80
      const disk = makeDisk({
        used: Math.round(107374182400 * 0.79),
        total: 107374182400,
      });
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar!.className).toContain('bg-metric-normal-bg');
    });

    it('applies warning color class at exactly 80% (disk warning threshold)', () => {
      // 80% — exactly at disk warning threshold
      const disk = makeDisk({
        used: Math.round(107374182400 * 0.8),
        total: 107374182400,
      });
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar!.className).toContain('bg-metric-warning-bg');
    });

    it('applies warning color class at 85% (between warning and critical)', () => {
      const disk = makeDisk({
        used: 91268055040, // ~85 GB
        total: 107374182400,
      });
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar!.className).toContain('bg-metric-warning-bg');
    });

    it('applies warning color class at exactly 89% (just below critical)', () => {
      const disk = makeDisk({
        used: Math.round(107374182400 * 0.89),
        total: 107374182400,
      });
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar!.className).toContain('bg-metric-warning-bg');
    });

    it('applies critical color class at exactly 90% (disk critical threshold)', () => {
      const disk = makeDisk({
        used: Math.round(107374182400 * 0.9),
        total: 107374182400,
      });
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar!.className).toContain('bg-metric-critical-bg');
    });

    it('applies critical color class for very high usage (95%)', () => {
      const disk = makeDisk({
        used: 102005473280,
        total: 107374182400,
      });
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar!.className).toContain('bg-metric-critical-bg');
    });
  });

  describe('config-only mounts (usage unknown sentinel)', () => {
    it('shows capacity with "?" used marker when usage is -1 and total is known', () => {
      const disk = makeDisk({
        mountpoint: '/data',
        type: 'mp0',
        used: 0,
        free: 0,
        usage: -1,
      });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('?/100 GB')).toBeInTheDocument();
    });

    it('shows dash instead of a percent when usage is -1 despite known capacity', () => {
      const disk = makeDisk({ used: 0, free: 0, usage: -1 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('—')).toBeInTheDocument();
      expect(screen.queryByText('0%')).not.toBeInTheDocument();
    });

    it('keeps the progress bar empty when usage is -1', () => {
      const disk = makeDisk({ used: 53687091200, usage: -1 });
      const { container } = render(() => <DiskList disks={[disk]} />);

      const bar = getBarFill(container);
      expect(bar).toBeInTheDocument();
      expect(bar).toHaveStyle({ width: '0%' });
    });

    it('shows "Usage unavailable" when usage is -1 and total is unknown', () => {
      const disk = makeDisk({ total: 0, used: 0, free: 0, usage: -1 });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('Usage unavailable')).toBeInTheDocument();
    });
  });

  describe('disk type display', () => {
    it('builds disk presentation through the canonical disk-list model', () => {
      const presentation = buildWorkloadsDiskPresentation(
        makeDisk({ mountpoint: undefined, device: undefined, type: 'ext4' }),
        0,
      );
      expect(presentation.label).toBe('Unknown');
      expect(presentation.labelTitle).toBeUndefined();
      expect(presentation.typeLabel).toBe('EXT4');
    });

    it('uppercases disk type', () => {
      const disk = makeDisk({ type: 'ext4' });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('EXT4')).toBeInTheDocument();
    });

    it('renders empty string when type is undefined', () => {
      const disk = makeDisk({ type: undefined });
      const { container } = render(() => <DiskList disks={[disk]} />);
      expect(container.textContent).not.toContain('UNDEFINED');
    });

    it('handles various disk types', () => {
      const disk = makeDisk({ type: 'zfs' });
      render(() => <DiskList disks={[disk]} />);
      expect(screen.getByText('ZFS')).toBeInTheDocument();
    });
  });
});
