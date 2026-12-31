import { describe, expect, it } from 'vitest';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import {
  describeHostRowStatus,
  getHostOpenTemperatureAlertSeverity,
  getHostRowAlertPresentation,
} from '../hostRowAlerts';

const now = () => Date.parse('2026-12-22T12:00:00Z');
const host = {
  id: 'agent:docker-01',
  type: 'docker-host',
  name: 'docker-01',
  docker: { hostSourceId: 'docker-01' },
} as unknown as Resource;
const alert = (overrides: Partial<Alert>): Alert => ({
  id: overrides.message ?? 'alert',
  type: 'docker-host-offline',
  level: 'warning',
  resourceId: 'docker:docker-01',
  resourceName: 'Docker 01',
  node: 'docker-01',
  instance: 'Docker',
  message: 'Something is wrong',
  value: 0,
  threshold: 0,
  startTime: '2026-12-22T11:00:00Z',
  acknowledged: false,
  ...overrides,
});

describe('getHostRowAlertPresentation', () => {
  it('leads with the worst open alert and counts the rest', () => {
    const row = getHostRowAlertPresentation(
      host,
      [alert({ message: 'Slow' }), alert({ level: 'critical', message: 'Down' })],
      now,
    );
    expect(row.accent).toBe('critical');
    expect(row.backgroundClass).toContain('bg-red-50');
    expect(row.reason).toBe('Critical · Down (+1 more)');
  });

  it("names the container a metric belongs to, so it is not read as the host's", () => {
    const memory = alert({
      type: 'memory',
      resourceId: 'docker:docker-01/abc',
      resourceName: 'redis-cache',
      message: 'Application container memory at 96.0%',
      metricStatus: {
        phase: 'breaching',
        value: 96,
        unit: '%',
        trigger: 85,
        recovery: 80,
        observedAt: '2026-12-22T11:59:50Z',
      } as Alert['metricStatus'],
    });
    expect(getHostRowAlertPresentation(host, [memory], now).reason).toBe(
      'redis-cache: Memory warning · 96%',
    );
    expect(
      getHostRowAlertPresentation(host, [{ ...memory, resourceId: 'docker:docker-01' }], now)
        .reason,
    ).toBe('Memory warning · 96%');
  });

  it('keeps a grey edge and no reason once every alert is acknowledged', () => {
    expect(getHostRowAlertPresentation(host, [alert({ acknowledged: true })], now)).toEqual({
      accent: 'acknowledged',
      backgroundClass: '',
      reason: undefined,
    });
    expect(getHostRowAlertPresentation(host, [], now).accent).toBeUndefined();
  });

  it('keeps offline or stale first in the status words', () => {
    expect(describeHostRowStatus({ variant: 'success', label: 'Online' }, 'Critical · Down')).toBe(
      'Critical · Down',
    );
    expect(describeHostRowStatus({ variant: 'danger', label: 'Offline' }, 'Critical · Down')).toBe(
      'Offline · Critical · Down',
    );
    expect(describeHostRowStatus({ variant: 'success', label: 'Online' }, undefined)).toBe(
      'Online',
    );
  });

  it('resolves open host temperature and diskTemperature alert severity without leaking child or acknowledged alerts', () => {
    const childDiskTemp = alert({
      type: 'temperature',
      level: 'critical',
      resourceId: 'agent:docker-01/disk_temp:dev-sda',
    });
    const hostTempWarn = alert({
      type: 'temperature',
      level: 'warning',
      resourceId: 'docker:docker-01',
    });
    const hostDiskTempCrit = alert({
      type: 'diskTemperature',
      level: 'critical',
      resourceId: 'agent:docker-01/disk_temp:dev-sda',
    });
    expect(getHostOpenTemperatureAlertSeverity(host, [childDiskTemp])).toBeNull();
    expect(
      getHostOpenTemperatureAlertSeverity(host, [
        childDiskTemp,
        { ...hostTempWarn, acknowledged: true },
        { ...hostTempWarn, level: 'info' },
      ]),
    ).toBeNull();
    expect(getHostOpenTemperatureAlertSeverity(host, [childDiskTemp, hostTempWarn])).toBe(
      'warning',
    );
    expect(
      getHostOpenTemperatureAlertSeverity(
        host,
        [hostTempWarn, hostDiskTempCrit],
        'diskTemperature',
      ),
    ).toBe('critical');
    expect(
      getHostOpenTemperatureAlertSeverity(host, [
        alert({ type: 'requested-temperature', level: 'critical', resourceId: 'docker:docker-01' }),
      ]),
    ).toBe('critical');
    expect(
      getHostOpenTemperatureAlertSeverity(
        host,
        [
          alert({
            type: 'disk_temperature',
            level: 'warning',
            resourceId: 'agent:docker-01/disk_temp:dev-sdb',
          }),
        ],
        'diskTemperature',
      ),
    ).toBe('warning');
  });
});
