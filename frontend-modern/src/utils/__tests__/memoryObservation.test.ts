import { describe, expect, it, vi, afterEach, beforeEach } from 'vitest';
import { createMemo, createRoot } from 'solid-js';
import type { WorkloadGuest } from '@/types/workloads';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';
import {
  getCurrentWorkloadMemoryUsage,
  getWorkloadMemoryObservationPresentation,
} from '../memoryObservation';

const guest = (changes: Partial<WorkloadGuest> = {}): WorkloadGuest =>
  ({
    id: 'fixture-pve1-101',
    vmid: 101,
    node: 'pve1',
    instance: 'fixture',
    type: 'qemu',
    memory: { total: 100, used: 25, free: 75, usage: 25 },
    ...changes,
  }) as WorkloadGuest;
const observedAt = '2026-09-30T11:00:00Z';
afterEach(() => vi.restoreAllMocks());

describe('selected workload memory observation', () => {
  it.each(['qemu', 'lxc'])('requires original provenance for a legacy %s reading', (type) => {
    expect(getWorkloadMemoryObservationPresentation(guest({ type }))?.state).toBe('unknown');
  });
  it('requires provenance for canonical Proxmox guests without legacy IDs', () => {
    expect(
      getWorkloadMemoryObservationPresentation(
        guest({ vmid: 0, node: '', instance: '', type: 'vm', platformScopes: ['proxmox-pve'] }),
      )?.state,
    ).toBe('unknown');
  });
  it.each([
    { type: 'vm', platformScopes: ['vmware-vsphere' as const] },
    { type: 'docker', vmid: 0, node: '', instance: '' },
  ])('preserves unannotated unrelated workloads ($type)', (changes) => {
    expect(getWorkloadMemoryObservationPresentation(guest(changes))).toBeNull();
  });
  it.each([undefined, -1, 101, NaN, Infinity])('keeps invalid usage unavailable (%s)', (usage) => {
    const memory = { ...guest().memory, usage } as WorkloadGuest['memory'];
    expect(getWorkloadMemoryObservationPresentation(guest({ memory }))?.state).toBe('unavailable');
  });
  it.each(['last-known', 'current'])('preserves measured zero and its %s state', (state) => {
    vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-10-01T12:00:00Z'));
    expect(
      getWorkloadMemoryObservationPresentation(
        guest({
          memory: {
            total: 100,
            used: 0,
            free: 100,
            usage: 0,
            observation: { state, source: 'agent', observedAt },
          },
        }),
      )?.state,
    ).toBe(state);
  });
  it('qualifies current row memory without allocating an unused date label', () => {
    vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-10-01T12:00:00Z'));
    const iso = vi.spyOn(Date.prototype, 'toISOString');
    const input = guest({
      memory: { ...guest().memory, observation: { state: 'current', source: 'agent', observedAt } },
    });
    expect(getWorkloadMemoryObservationPresentation(input, { includeCurrent: false })).toBeNull();
    expect(iso).not.toHaveBeenCalled();
    input.memory.observation!.state = 'last-known';
    expect(getWorkloadMemoryObservationPresentation(input, { includeCurrent: false })?.state).toBe(
      'last-known',
    );
    expect(iso).toHaveBeenCalledOnce();
  });

  it.each(['usageUnavailable', 'telemetryAvailability'])(
    'cannot revive a current numeric carrier under %s',
    (flag) => {
      const input = guest({
        memory: {
          ...guest().memory,
          observation: { state: 'current', source: 'agent', observedAt },
        },
      });
      if (flag === 'usageUnavailable') input.memory.usageUnavailable = true;
      else
        input.telemetryAvailability = {
          cpu: true,
          memory: false,
          disk: true,
          networkIO: true,
          diskIO: true,
          uptime: true,
        };
      expect(getWorkloadMemoryObservationPresentation(input)?.state).toBe('unavailable');
    },
  );
});

describe('cache-inclusive Proxmox memory sources', () => {
  const reading = (source: string, state = 'current', changes: Partial<WorkloadGuest> = {}) =>
    guest({
      memory: { ...guest().memory, observation: { state, source, observedAt } },
      ...changes,
    });
  beforeEach(() => {
    vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-10-01T12:00:00Z'));
  });

  it.each(['status-mem', 'status-freemem', 'cluster-resources', 'derived-total-minus-used'])(
    'keeps a current %s reading in the row presentation with its caveat',
    (source) => {
      const presentation = getWorkloadMemoryObservationPresentation(reading(source), {
        includeCurrent: false,
      });
      expect(presentation).toMatchObject({ state: 'current', mayIncludeCache: true });
      expect(presentation?.summary).toContain('Proxmox (may include cache)');
      expect(presentation?.message).toContain('may include cached memory');
      expect(presentation?.cacheNote).toBeTruthy();
    },
  );

  it.each(['status-mem', 'status-freemem', 'cluster-resources', 'derived-total-minus-used'])(
    'keeps %s setup advice behind the backup and guest-incident precaution',
    (source) => {
      const precaution =
        'Defer agent setup, restarts and live guest-agent probes during backups or a guest incident.';
      // A container's listing reading is cache-excluded, so it carries no note.
      for (const type of source === 'cluster-resources' ? ['qemu'] : ['qemu', 'lxc']) {
        for (const state of ['current', 'last-known', 'future-state']) {
          const input = reading(source, state, { type });
          const original = structuredClone(input);
          const presentation = getWorkloadMemoryObservationPresentation(input, {
            includeCurrent: false,
          })!;
          expect(presentation.cacheNote).toContain(precaution);
          expect(presentation.cacheNote!.indexOf(precaution)).toBeLessThan(
            presentation.cacheNote!.indexOf('Installing a Pulse agent'),
          );
          expect(presentation.message).toContain(precaution);
          expect(presentation.cacheNote).not.toMatch(/\bwill\b|qm agent|systemctl|curl/);
          expect(input).toEqual(original);
        }
      }
    },
  );

  it.each([
    'guest-agent-meminfo',
    'guest-agent-meminfo-derived',
    'agent',
    'available-field',
    'derived-free-buffers-cached',
    'previous-snapshot',
    'something-new',
  ])('does not flag %s as cache-inclusive', (source) => {
    const presentation = getWorkloadMemoryObservationPresentation(reading(source));
    expect(presentation?.mayIncludeCache).toBe(false);
    expect(presentation?.cacheNote).toBeUndefined();
    expect(presentation?.message).not.toContain('cached memory');
    expect(presentation?.summary).not.toContain('may include cache');
    expect(
      getWorkloadMemoryObservationPresentation(reading(source), { includeCurrent: false }),
    ).toBeNull();
  });

  it.each([
    { type: 'lxc' },
    { type: 'system-container', workloadType: 'system-container' as const },
  ])('reads a container listing value as cache-excluded (%o)', (changes) => {
    // Proxmox subtracts page cache from an LXC's cgroup usage before it
    // reaches /cluster/resources, unlike a QEMU guest's listing mem.
    for (const state of ['current', 'last-known']) {
      const presentation = getWorkloadMemoryObservationPresentation(
        reading('cluster-resources', state, changes),
      )!;
      expect(presentation.mayIncludeCache).toBe(false);
      expect(presentation.cacheNote).toBeUndefined();
      expect(presentation.summary).not.toContain('may include cache');
      expect(presentation.message).not.toContain('cached memory');
      expect(presentation.summary).toContain('Proxmox');
    }
    expect(
      getWorkloadMemoryObservationPresentation(reading('cluster-resources', 'current', changes), {
        includeCurrent: false,
      }),
    ).toBeNull();
    // Other Proxmox fallbacks keep their caveat for a container.
    expect(
      getWorkloadMemoryObservationPresentation(reading('status-mem', 'current', changes))
        ?.mayIncludeCache,
    ).toBe(true);
  });

  it('keeps a listing value of unknown guest kind cache-inclusive', () => {
    expect(
      getWorkloadMemoryObservationPresentation(
        reading('cluster-resources', 'current', { type: 'docker' }),
      )?.mayIncludeCache,
    ).toBe(true);
  });

  it('names the fix that fits the guest: the QEMU agent is a VM-only, Linux-only option', () => {
    const vm = getWorkloadMemoryObservationPresentation(reading('status-mem'))!;
    expect(vm.cacheNote).toContain('memory the VM can reuse');
    expect(vm.cacheNote).toContain('Pulse agent in the VM');
    // The advice is conditional: source selection does not promise a replacement.
    expect(vm.cacheNote).toContain('can let Pulse show its own figure');
    expect(vm.cacheNote).not.toMatch(/\bwill\b/);
    expect(vm.cacheNote).toContain('QEMU guest agent on a Linux VM');
    expect(vm.cacheNote).toContain(
      'sends memory alerts from this reading only on Windows, or if you turn them on',
    );
    const canonicalVm = getWorkloadMemoryObservationPresentation(
      reading('status-mem', 'current', { type: 'vm', workloadType: 'vm' }),
    )!;
    expect(canonicalVm.cacheNote).toContain('QEMU guest agent on a Linux VM');
    for (const changes of [
      { type: 'lxc' },
      { type: 'system-container', workloadType: 'system-container' as const },
    ]) {
      const note = getWorkloadMemoryObservationPresentation(
        reading('status-mem', 'current', changes),
      )!.cacheNote;
      expect(note).toContain('memory the container can reuse');
      expect(note).toContain('Pulse agent in the container');
      expect(note).not.toContain('QEMU');
    }
    const unknownKind = getWorkloadMemoryObservationPresentation(
      reading('status-mem', 'current', { type: 'docker' }),
    )!.cacheNote;
    expect(unknownKind).toContain('memory the guest can reuse');
    expect(unknownKind).not.toContain('agent');
  });

  it('keeps the caveat on a retained reading without calling it current', () => {
    const presentation = getWorkloadMemoryObservationPresentation(
      reading('status-mem', 'last-known'),
    )!;
    expect(presentation.state).toBe('last-known');
    expect(presentation.mayIncludeCache).toBe(true);
    expect(presentation.message).toContain('Not a current measurement.');
    expect(presentation.message).toContain('may include cached memory');
  });

  it.each([
    ['an unavailable observation', reading('status-mem', 'unavailable')],
    ['a reading with no usable number', reading('status-mem', 'current', { memory: undefined })],
  ])('never qualifies %s', (_label, input) => {
    const presentation = getWorkloadMemoryObservationPresentation(input);
    expect(presentation?.state).toBe('unavailable');
    expect(presentation?.mayIncludeCache).toBe(false);
    expect(presentation?.cacheNote).toBeUndefined();
  });

  it('says a powered-off guest has no memory reading, without an unknown source', () => {
    const presentation = getWorkloadMemoryObservationPresentation(
      guest({
        status: 'stopped',
        memory: {
          total: 100,
          used: 0,
          free: 0,
          usage: 0,
          observation: { state: 'unavailable', source: 'powered-off' },
        },
      }),
    )!;
    expect(presentation.state).toBe('unavailable');
    expect(presentation.message).toBe('Unavailable while the guest is powered off.');
    expect(presentation.summary).toBe('Unavailable · guest powered off');
  });

  it.each([
    [{ state: 'unavailable', source: 'unavailable' }, 'Unavailable.', 'Unavailable'],
    [
      { state: 'unavailable', source: 'agent', observedAt },
      'Unavailable. Source: Pulse Agent. Observed: 2026-09-30 11:00:00 UTC.',
      'Unavailable · Pulse Agent · 2026-09-30 11:00:00 UTC',
    ],
  ])(
    'names only what is known about an unavailable reading (%j)',
    (observation, message, summary) => {
      const presentation = getWorkloadMemoryObservationPresentation(
        guest({ memory: { ...guest().memory, observation } }),
      )!;
      expect(presentation.message).toBe(message);
      expect(presentation.summary).toBe(summary);
      expect(presentation.message).not.toContain('Unknown source');
    },
  );

  it('leaves the selected number unchanged', () => {
    expect(getCurrentWorkloadMemoryUsage(reading('status-mem'))).toBe(25);
    expect(getCurrentWorkloadMemoryUsage(reading('cluster-resources'))).toBe(25);
  });
});

describe('current workload memory selection', () => {
  const current = (changes: Partial<WorkloadGuest> = {}) =>
    guest({
      memory: {
        ...guest().memory,
        observation: { state: 'current', source: 'guest-agent-meminfo', observedAt },
      },
      ...changes,
    });

  it.each([
    undefined,
    { state: 'last-known', source: 'guest-agent-meminfo', observedAt },
    { state: 'unavailable', source: 'agent', observedAt },
    { state: 'future-state', source: 'agent', observedAt },
    { state: 'current', source: 'agent' },
    { state: 'current', source: 'agent', observedAt: 'invalid' },
    { state: 'current', source: 'agent', observedAt: '1970-01-01T00:00:00Z' },
    { state: 'current', source: 'agent', observedAt: '2099-01-01T00:00:00Z' },
  ])('does not select unqualified memory evidence (%j)', (observation) => {
    const input = current({ memory: { ...guest().memory, observation } });
    expect(getCurrentWorkloadMemoryUsage(input)).toBeNull();
    expect(getWorkloadMemoryObservationPresentation(input)?.state).not.toBe('current');
  });

  it.each([undefined, -1, 101, NaN, Infinity])('does not select invalid usage (%s)', (usage) => {
    const input = current();
    input.memory = { ...input.memory, usage } as WorkloadGuest['memory'];
    expect(getCurrentWorkloadMemoryUsage(input)).toBeNull();
  });

  it('keeps zero current and does not format a label for numeric selection', () => {
    const input = current();
    input.memory = { ...input.memory, used: 0, free: 100, usage: 0 };
    const iso = vi.spyOn(Date.prototype, 'toISOString');
    expect(getCurrentWorkloadMemoryUsage(input)).toBe(0);
    expect(iso).not.toHaveBeenCalled();
  });

  it.each(['guest-agent-meminfo', 'status-mem'])(
    'selects current %s memory independently of a QEMU disk deferral',
    (source) => {
      const input = current({
        diskStatusReason: 'prev-vm-locked',
        lock: 'backup',
        agentStale: true,
      });
      input.memory.observation!.source = source;
      expect(getCurrentWorkloadMemoryUsage(input)).toBe(25);
    },
  );

  it('selects a reporting agent independently of a QEMU disk deferral', () => {
    const input = current({ diskStatusReason: 'prev-vm-locked', lock: 'backup' });
    input.memory.observation!.source = 'agent';
    expect(getCurrentWorkloadMemoryUsage(input)).toBe(25);
  });

  it('cannot use current metadata to revive unavailable telemetry', () => {
    const input = current();
    input.memory.usageUnavailable = true;
    expect(getCurrentWorkloadMemoryUsage(input)).toBeNull();
    input.memory.usageUnavailable = false;
    input.telemetryAvailability = {
      cpu: true,
      memory: false,
      disk: true,
      networkIO: true,
      diskIO: true,
      uptime: true,
    };
    expect(getCurrentWorkloadMemoryUsage(input)).toBeNull();
  });

  it.each([
    { type: 'vm', platformScopes: ['vmware-vsphere'] },
    { type: 'docker', vmid: 0, node: '', instance: '' },
  ])('preserves valid unannotated unrelated workloads (%j)', (changes) => {
    expect(getCurrentWorkloadMemoryUsage(guest(changes))).toBe(25);
    const input = current(changes);
    input.memory.observation!.state = 'last-known';
    expect(getCurrentWorkloadMemoryUsage(input)).toBeNull();
  });
});

describe('TrueNAS API memory source', () => {
  beforeEach(() => {
    vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-10-01T12:00:00Z'));
  });

  const truenasGuest = (state = 'current', changes: Partial<WorkloadGuest> = {}) =>
    guest({
      memory: {
        total: 100,
        used: 32,
        free: 28,
        cache: 40,
        usage: 32,
        observation: { state, source: 'truenas', observedAt },
      },
      ...changes,
    });

  it('labels current TrueNAS API observations without a cache-inclusive caveat', () => {
    const input = truenasGuest('current');
    const presentation = getWorkloadMemoryObservationPresentation(input)!;
    expect(presentation).toMatchObject({
      state: 'current',
      mayIncludeCache: false,
      summary: 'Current · TrueNAS API · 2026-09-30 11:00:00 UTC',
      message: 'Current. Source: TrueNAS API. Observed: 2026-09-30 11:00:00 UTC.',
    });
    expect(presentation.cacheNote).toBeUndefined();
    expect(getWorkloadMemoryObservationPresentation(input, { includeCurrent: false })).toBeNull();
    expect(getCurrentWorkloadMemoryUsage(input)).toBe(32);
  });

  it('keeps TrueNAS API source provenance on retained and unavailable readings', () => {
    const retained = getWorkloadMemoryObservationPresentation(truenasGuest('last-known'), {
      includeCurrent: false,
    })!;
    expect(retained).toMatchObject({
      state: 'last-known',
      mayIncludeCache: false,
      summary: 'Last known · TrueNAS API · 2026-09-30 11:00:00 UTC',
      message:
        'Last known. Source: TrueNAS API. Observed: 2026-09-30 11:00:00 UTC. Not a current measurement.',
    });
    expect(getCurrentWorkloadMemoryUsage(truenasGuest('last-known'))).toBeNull();

    const unavailable = getWorkloadMemoryObservationPresentation(truenasGuest('unavailable'))!;
    expect(unavailable).toMatchObject({
      state: 'unavailable',
      mayIncludeCache: false,
      summary: 'Unavailable · TrueNAS API · 2026-09-30 11:00:00 UTC',
      message: 'Unavailable. Source: TrueNAS API. Observed: 2026-09-30 11:00:00 UTC.',
    });
  });

  it('does not downgrade a current TrueNAS API observation when agentStale is set', () => {
    const input = truenasGuest('current', { agentStale: true });
    const presentation = getWorkloadMemoryObservationPresentation(input)!;
    expect(presentation.state).toBe('current');
    expect(presentation.summary).toBe('Current · TrueNAS API · 2026-09-30 11:00:00 UTC');
    expect(presentation.message).not.toContain('stopped reporting');
    expect(getCurrentWorkloadMemoryUsage(input)).toBe(32);
  });
});

describe('memory freshness when the browser clock is wrong', () => {
  const SERVER_NOW = Date.parse('2026-10-01T12:00:00Z');
  const readingAt = (offsetMs: number) =>
    guest({
      memory: {
        ...guest().memory,
        observation: {
          state: 'current',
          source: 'agent',
          observedAt: new Date(SERVER_NOW + offsetMs).toISOString(),
        },
      },
    });
  const setBrowserClock = (skewMs: number) =>
    vi.spyOn(Date, 'now').mockReturnValue(SERVER_NOW + skewMs);

  beforeEach(resetServerClockOffset);
  afterEach(resetServerClockOffset);

  it.each([-3_600_000, -5_000, 3_600_000])(
    'keeps a reading current once the server time is known (browser %i ms out)',
    (skewMs) => {
      setBrowserClock(skewMs);
      observeServerClockSample(SERVER_NOW);
      const input = readingAt(-1_000);
      expect(getWorkloadMemoryObservationPresentation(input)?.state).toBe('current');
      expect(getCurrentWorkloadMemoryUsage(input)).toBe(25);
    },
  );

  it('tolerates the small skew the server clock deliberately ignores', () => {
    setBrowserClock(-2_400);
    expect(observeServerClockSample(SERVER_NOW)).toBe(false);
    expect(getCurrentWorkloadMemoryUsage(readingAt(0))).toBe(25);
  });

  it.each([-3_600_000, 0, 3_600_000])(
    'still calls a reading from the future unknown (browser %i ms out)',
    (skewMs) => {
      setBrowserClock(skewMs);
      observeServerClockSample(SERVER_NOW);
      for (const ahead of [6_000, 60_000, 365 * 24 * 3_600_000]) {
        expect(getWorkloadMemoryObservationPresentation(readingAt(ahead))?.state).toBe('unknown');
        expect(getCurrentWorkloadMemoryUsage(readingAt(ahead))).toBeNull();
      }
    },
  );

  it('re-reads mounted values when the first server time arrives after them', () => {
    setBrowserClock(-3_600_000);
    createRoot((dispose) => {
      const usage = createMemo(() => getCurrentWorkloadMemoryUsage(readingAt(-1_000)));
      expect(usage()).toBeNull();
      observeServerClockSample(SERVER_NOW);
      expect(usage()).toBe(25);
      dispose();
    });
  });
});
