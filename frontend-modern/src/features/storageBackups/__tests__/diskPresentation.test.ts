import { describe, expect, it } from 'vitest';
import { getPhysicalDiskOpenTemperatureAlertSeverity } from '@/features/storageBackups/diskTemperaturePresentation';
import type { AlertConfig } from '@/types/alerts';
import type { Alert } from '@/types/api';
import { isTrueNASPhysicalDiskResource } from '@/utils/metricThresholds';
import type { Resource } from '@/types/resource';
import {
  buildPhysicalDiskPresentationDataMap,
  buildPhysicalDiskGroupFilterOptions,
  buildPhysicalDiskRoleFilterOptions,
  comparePhysicalDiskPresentation,
  extractPhysicalDiskFreshness,
  extractPhysicalDiskPresentationData,
  filterAndSortPhysicalDisks,
  PHYSICAL_DISK_EMPTY_CARD_CLASS,
  PHYSICAL_DISK_ALL_GROUPS_FILTER_LABEL,
  PHYSICAL_DISK_ALL_ROLES_FILTER_LABEL,
  PHYSICAL_DISK_HEADER_DEVICE_CLASS,
  PHYSICAL_DISK_HEADER_DISK_CLASS,
  PHYSICAL_DISK_HEADER_LIFE_CLASS,
  PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS,
  PHYSICAL_DISK_NAME_TEXT_CLASS,
  PHYSICAL_DISK_SOURCE_BADGE_CLASS,
  PHYSICAL_DISK_TABLE_CLASS,
  PHYSICAL_DISK_TABLE_ROW_HOVER_CLASS,
  PHYSICAL_DISK_TEMPERATURE_LAST_KNOWN_CLASS,
  getPhysicalDiskEmptyStatePresentation,
  getPhysicalDiskCellPaddingClass,
  getPhysicalDiskColumnWidthStyle,
  getPhysicalDiskCollectionMessages,
  getPhysicalDiskFieldStatusMessage,
  getPhysicalDiskHealthCompactLabel,
  getPhysicalDiskHealthStatus,
  getPhysicalDiskHealthIndicator,
  isPhysicalDiskCollectionInStandby,
  getPhysicalDiskHealthSummary,
  getPhysicalDiskHostLabel,
  getPhysicalDiskLastKnownTemperatureTitle,
  getPhysicalDiskLifeLabel,
  getPhysicalDiskLifeTextClass,
  getPhysicalDiskNormalizedHealth,
  getPhysicalDiskParentLabel,
  getPhysicalDiskPlatformLabel,
  getPhysicalDiskRoleLabel,
  getPhysicalDiskRoleFilterValue,
  getPhysicalDiskSourceKey,
  getPhysicalDiskSourceBadgePresentation,
  getPhysicalDiskStaleDetail,
  getPhysicalDiskTableLayoutModeForContainer,
  getPhysicalDiskTemperaturePresentation,
  getPhysicalDiskTemperatureThresholds,
  hasUnraidPhysicalDiskFaultSignal,
  hasPhysicalDiskSmartWarning,
  isPhysicalDiskWearoutReported,
  isPhysicalDiskColumnVisible,
  isPhysicalDiskTemperatureCurrent,
  isUnraidPhysicalDisk,
  matchesPhysicalDiskSearch,
  normalizePhysicalDiskFacetFilter,
  type PhysicalDiskPresentationData,
} from '@/features/storageBackups/diskPresentation';
import * as diskTemperaturePresentation from '@/features/storageBackups/diskTemperaturePresentation';
import {
  resolveDiskTemperatureDisplayThresholds,
  type MetricDisplayThresholds,
} from '@/utils/metricThresholds';
import { getTemperatureTextClass } from '@/utils/temperature';

function makeDiskData(
  overrides: Partial<PhysicalDiskPresentationData> = {},
): PhysicalDiskPresentationData {
  return {
    node: '',
    instance: '',
    devPath: '',
    model: '',
    serial: '',
    wwn: '',
    size: 0,
    health: 'UNKNOWN',
    riskReasons: [],
    wearout: -1,
    type: '',
    temperature: 0,
    rpm: 0,
    used: '',
    ...overrides,
  };
}

describe('diskPresentation', () => {
  it('reads a disk temperature as current only when its collection state says so', () => {
    // Sources that predate collection state, and empty states, stay current.
    expect(isPhysicalDiskTemperatureCurrent(undefined)).toBe(true);
    expect(isPhysicalDiskTemperatureCurrent({})).toBe(true);
    expect(isPhysicalDiskTemperatureCurrent({ temperature: { state: '' as never } })).toBe(true);
    expect(
      isPhysicalDiskTemperatureCurrent({ temperature: { state: 'available', source: 'smartctl' } }),
    ).toBe(true);
    for (const state of ['unavailable', 'unsupported', 'missing'] as const) {
      expect(isPhysicalDiskTemperatureCurrent({ temperature: { state } })).toBe(false);
    }

    expect(
      getPhysicalDiskTemperaturePresentation(
        makeDiskData({
          temperature: 72,
          collection: { temperature: { state: 'available', source: 'host_agent' } },
        }),
      ),
    ).toEqual({ label: '72°C', current: true, title: undefined });
    expect(
      getPhysicalDiskTemperaturePresentation(
        makeDiskData({
          temperature: 72,
          collection: {
            temperature: {
              state: 'unavailable',
              source: 'host_agent',
              reason: 'host agent stopped reporting',
            },
          },
        }),
      ),
    ).toEqual({
      label: '72°C',
      current: false,
      title: 'Last known reading, not current: host agent stopped reporting',
    });
    expect(
      getPhysicalDiskTemperaturePresentation(
        makeDiskData({
          temperature: 41,
          collection: { temperature: { state: 'missing', source: 'smartctl', reason: '  ' } },
        }),
      ),
    ).toEqual({ label: '41°C', current: false, title: 'Last known reading, not current' });
    // No reading at all is not a last-known reading either.
    for (const temperature of [0, -1, NaN]) {
      expect(
        getPhysicalDiskTemperaturePresentation(
          makeDiskData({
            temperature,
            collection: { temperature: { state: 'unavailable', reason: 'disk is in standby' } },
          }),
        ),
      ).toBeNull();
    }
  });

  it('serves the same temperature decision the Machines table and drawers import directly', () => {
    // Tables outside Storage import the small module so they do not pull this
    // one into their chunks. Both paths must stay one implementation.
    expect(isPhysicalDiskTemperatureCurrent).toBe(
      diskTemperaturePresentation.isPhysicalDiskTemperatureCurrent,
    );
    expect(getPhysicalDiskTemperaturePresentation).toBe(
      diskTemperaturePresentation.getPhysicalDiskTemperaturePresentation,
    );
    expect(getPhysicalDiskLastKnownTemperatureTitle).toBe(
      diskTemperaturePresentation.getPhysicalDiskLastKnownTemperatureTitle,
    );
    expect(PHYSICAL_DISK_TEMPERATURE_LAST_KNOWN_CLASS).toBe(
      diskTemperaturePresentation.PHYSICAL_DISK_TEMPERATURE_LAST_KNOWN_CLASS,
    );
  });

  it('distinguishes unsupported, unavailable, and unexpectedly missing disk evidence', () => {
    expect(
      getPhysicalDiskFieldStatusMessage('Disk I/O', {
        state: 'unsupported',
        source: 'controller',
        reason: 'per-member counters unavailable',
      }),
    ).toBe('Disk I/O is unsupported: per-member counters unavailable');
    expect(
      getPhysicalDiskFieldStatusMessage('Temperature', {
        state: 'unavailable',
        source: 'smartctl',
        reason: 'collection deadline exceeded',
      }),
    ).toBe('Temperature is temporarily unavailable: collection deadline exceeded');
    expect(
      getPhysicalDiskFieldStatusMessage('Serial number', {
        state: 'missing',
        source: 'smartctl',
        reason: 'serial absent from successful response',
      }),
    ).toBe('Serial number is unexpectedly missing: serial absent from successful response');
    expect(
      getPhysicalDiskCollectionMessages(
        makeDiskData({
          collection: {
            serial: { state: 'available', source: 'smartctl' },
            temperature: { state: 'unavailable', source: 'smartctl' },
            io: { state: 'unsupported', source: 'controller' },
            controller: { state: 'missing', source: 'linux-sysfs' },
            pool: { state: 'available', source: 'zpool-status' },
          },
        }),
      ),
    ).toEqual([
      'Temperature is temporarily unavailable.',
      'Disk I/O is unsupported.',
      'Controller association is unexpectedly missing.',
    ]);
  });

  it('returns critical presentation for failed disks', () => {
    expect(PHYSICAL_DISK_EMPTY_CARD_CLASS).toBe('text-center');
    expect(PHYSICAL_DISK_TABLE_CLASS).toBe('platform-table w-full table-fixed text-xs');
    expect(PHYSICAL_DISK_TABLE_ROW_HOVER_CLASS).toContain('hover:bg-surface-hover');
    expect(PHYSICAL_DISK_HEADER_DISK_CLASS).toContain('uppercase');
    expect(PHYSICAL_DISK_HEADER_DEVICE_CLASS).toContain('uppercase');
    expect(PHYSICAL_DISK_HEADER_LIFE_CLASS).toContain('uppercase');
    expect(PHYSICAL_DISK_NAME_TEXT_CLASS).toContain('font-semibold');
    expect(PHYSICAL_DISK_SOURCE_BADGE_CLASS).toContain('justify-center');

    expect(
      getPhysicalDiskHealthStatus({
        ...makeDiskData({
          health: 'FAILED',
          wearout: 20,
          type: 'ssd',
        }),
      }),
    ).toEqual({
      label: 'Replace Now',
      summary: 'Disk health has degraded to a critical state.',
      tone: 'text-red-700 dark:text-red-300',
    });
  });

  it('selects operator-priority disk layouts from the rendered table width', () => {
    expect(getPhysicalDiskTableLayoutModeForContainer(0)).toBe('compact');
    expect(getPhysicalDiskTableLayoutModeForContainer(359)).toBe('narrow');
    expect(getPhysicalDiskTableLayoutModeForContainer(360)).toBe('compact');
    expect(getPhysicalDiskTableLayoutModeForContainer(519)).toBe('compact');
    expect(getPhysicalDiskTableLayoutModeForContainer(520)).toBe('basic');
    expect(getPhysicalDiskTableLayoutModeForContainer(649)).toBe('basic');
    expect(getPhysicalDiskTableLayoutModeForContainer(650)).toBe('operational');
    expect(getPhysicalDiskTableLayoutModeForContainer(899)).toBe('operational');
    expect(getPhysicalDiskTableLayoutModeForContainer(900)).toBe('expanded');
    expect(getPhysicalDiskTableLayoutModeForContainer(1_119)).toBe('expanded');
    expect(getPhysicalDiskTableLayoutModeForContainer(1_120)).toBe('full');
    expect(isPhysicalDiskColumnVisible('operational', 'parent')).toBe(true);
    expect(isPhysicalDiskColumnVisible('operational', 'device')).toBe(false);
    expect(isPhysicalDiskColumnVisible('expanded', 'role')).toBe(true);
    expect(isPhysicalDiskColumnVisible('expanded', 'device')).toBe(false);
    expect(
      ['disk', 'host', 'health', 'life', 'temp', 'size'].every((column) =>
        isPhysicalDiskColumnVisible(
          'compact',
          column as 'disk' | 'host' | 'health' | 'life' | 'temp' | 'size',
        ),
      ),
    ).toBe(true);
    expect(getPhysicalDiskColumnWidthStyle('compact', 'disk')).toEqual({ width: '34%' });
    expect(getPhysicalDiskColumnWidthStyle('compact', 'temp')).toEqual({ width: '12%' });
    expect(getPhysicalDiskColumnWidthStyle('compact', 'size')).toEqual({ width: '15%' });
    expect(getPhysicalDiskColumnWidthStyle('operational', 'life')).toEqual({ width: '9%' });
    expect(getPhysicalDiskColumnWidthStyle('compact', 'device')).toEqual({ width: '0%' });
    expect(isPhysicalDiskColumnVisible('narrow', 'life')).toBe(false);
    expect(isPhysicalDiskColumnVisible('narrow', 'temp')).toBe(true);
    expect(getPhysicalDiskColumnWidthStyle('narrow', 'disk')).toEqual({ width: '41%' });
    expect(getPhysicalDiskColumnWidthStyle('narrow', 'temp')).toEqual({ width: '12%' });
    expect(getPhysicalDiskColumnWidthStyle('narrow', 'size')).toEqual({ width: '16%' });
  });

  it('keeps the desktop disk column widths on the canonical weighted helper', () => {
    const columns = [
      'disk',
      'device',
      'host',
      'role',
      'parent',
      'health',
      'life',
      'temp',
      'size',
    ] as const;
    expect(columns.map((column) => getPhysicalDiskColumnWidthStyle('full', column).width)).toEqual([
      '19%',
      '9%',
      '10%',
      '8%',
      '12%',
      '17%',
      '6%',
      '7%',
      '12%',
    ]);
  });

  it('sheds the shared cell padding only on the phone disk layouts', () => {
    expect(getPhysicalDiskCellPaddingClass('narrow')).toBe('px-1!');
    expect(getPhysicalDiskCellPaddingClass('compact')).toBe('px-1!');
    expect(getPhysicalDiskCellPaddingClass('basic')).toBe('');
    expect(getPhysicalDiskCellPaddingClass('full')).toBe('');
  });

  it('shortens only the health words that cannot fit a phone health column', () => {
    expect(getPhysicalDiskHealthCompactLabel('Needs Attention')).toBe('Attention');
    expect(getPhysicalDiskHealthCompactLabel('Replace Now')).toBe('Replace');
    expect(getPhysicalDiskHealthCompactLabel('Running Hot')).toBe('Hot');
    expect(getPhysicalDiskHealthCompactLabel('Healthy')).toBe('Healthy');
    expect(getPhysicalDiskHealthCompactLabel('Unknown')).toBe('Unknown');
  });

  describe('heat judged by the alert disk temperature policy', () => {
    // Disk risk never carries heat. The verdict judges a current reading
    // against the same per-type alert thresholds the Temp cell colours by.
    const buildDisk = (id: string, overrides: Record<string, unknown> = {}): Resource =>
      ({
        id,
        name: id,
        type: 'physical_disk',
        status: 'online',
        physicalDisk: {
          devPath: `/dev/${id}`,
          model: 'Crucial MX500 2TB',
          diskType: 'sata',
          health: 'PASSED',
          wearout: 95,
          temperature: 40,
          collection: { temperature: { state: 'available', source: 'smartctl' } },
          ...overrides,
        },
        identity: { hostname: 'pve3' },
        canonicalIdentity: { hostname: 'pve3' },
        platformType: 'proxmox-pve',
      }) as unknown as Resource;
    const verdictOf = (
      disk: Resource,
      resolve?: (diskType: string) => MetricDisplayThresholds | null,
    ) => getPhysicalDiskHealthStatus(extractPhysicalDiskPresentationData(disk, resolve));
    // A user who raised the NVMe trigger to 75C in Alerts; warning colours
    // start at its 70C clear value.
    const raisedNVMe = (diskType: string) =>
      diskType === 'nvme'
        ? { warning: 70, critical: 75 }
        : resolveDiskTemperatureDisplayThresholds(null, diskType);

    it('calls a disk Running Hot from its type alert trigger, not a flat line', () => {
      expect(verdictOf(buildDisk('nvme0n1', { diskType: 'nvme', temperature: 63 })).label).toBe(
        'Healthy',
      );
      expect(verdictOf(buildDisk('nvme0n1', { diskType: 'nvme', temperature: 72 }))).toEqual({
        label: 'Running Hot',
        summary: 'Disk temperature is 72°C, at or above its 70°C alert threshold.',
        tone: 'text-red-700 dark:text-red-300',
      });
      expect(verdictOf(buildDisk('sda', { temperature: 56 }))).toEqual({
        label: 'Running Hot',
        summary: 'Disk temperature is 56°C, at or above its 55°C alert threshold.',
        tone: 'text-red-700 dark:text-red-300',
      });
      // The amber band below the trigger is a Temp cell colour, not a verdict.
      expect(verdictOf(buildDisk('sdb', { temperature: 52 })).label).toBe('Healthy');

      const hotDisk = buildDisk('sdc', { temperature: 56 });
      expect(
        getPhysicalDiskNormalizedHealth(hotDisk, extractPhysicalDiskPresentationData(hotDisk)),
      ).toBe('critical');
    });

    it('follows a raised trigger from the alert configuration', () => {
      const nvme72 = buildDisk('nvme0n1', { diskType: 'nvme', temperature: 72 });
      expect(verdictOf(nvme72, raisedNVMe).label).toBe('Healthy');
      expect(
        verdictOf(buildDisk('nvme1n1', { diskType: 'nvme', temperature: 76 }), raisedNVMe),
      ).toEqual({
        label: 'Running Hot',
        summary: 'Disk temperature is 76°C, at or above its 75°C alert threshold.',
        tone: 'text-red-700 dark:text-red-300',
      });
      expect(verdictOf(buildDisk('sda', { temperature: 56 }), raisedNVMe).label).toBe(
        'Running Hot',
      );
      expect(extractPhysicalDiskPresentationData(nvme72, raisedNVMe).temperatureThresholds).toEqual(
        { warning: 70, critical: 75 },
      );
    });

    it('reads red in the Temp cell exactly when the verdict says Running Hot', () => {
      const red = getTemperatureTextClass(99, { warning: 1, critical: 2 }, 'diskTemperature');
      // A user who switched disk temperature alerting off resolves to null.
      const alertingOff = () => null;
      for (const resolve of [undefined, raisedNVMe, alertingOff]) {
        for (const diskType of ['nvme', 'sata', 'sas', 'hdd', '']) {
          for (let celsius = 40; celsius <= 80; celsius += 1) {
            const data = extractPhysicalDiskPresentationData(
              buildDisk('sda', { diskType, temperature: celsius }),
              resolve,
            );
            const cellIsRed =
              getTemperatureTextClass(
                celsius,
                getPhysicalDiskTemperatureThresholds(data),
                'diskTemperature',
              ) === red;
            expect([
              diskType,
              celsius,
              getPhysicalDiskHealthStatus(data).label === 'Running Hot',
            ]).toEqual([diskType, celsius, cellIsRed]);
          }
        }
      }
    });

    it('judges a disk under the Disk Temp override of the machine that reports it', () => {
      const config = {
        agentDefaults: { diskTemperature: { trigger: 55, clear: 50 } },
        diskTempByType: { nvme: { trigger: 70, clear: 65 } },
        overrides: { 'host-raised': { diskTemperature: { trigger: 80, clear: 75 } } },
      } as unknown as AlertConfig;
      const resolve = (diskType: string, alertResourceIds?: string[]) =>
        resolveDiskTemperatureDisplayThresholds(config, diskType, alertResourceIds);
      const raisedHostDisk = buildDisk('nvme0n1', { diskType: 'nvme', temperature: 72 });
      const plainHostDisk = buildDisk('nvme1n1', { diskType: 'nvme', temperature: 72 });
      const dataMap = buildPhysicalDiskPresentationDataMap(
        [raisedHostDisk, plainHostDisk],
        resolve,
        (disk) => (disk === raisedHostDisk ? ['host-raised'] : ['host-plain']),
      );

      expect(dataMap.get('nvme0n1')!.temperatureThresholds).toEqual({ warning: 75, critical: 80 });
      expect(getPhysicalDiskHealthStatus(dataMap.get('nvme0n1')!).label).toBe('Healthy');
      expect(getPhysicalDiskHealthStatus(dataMap.get('nvme1n1')!).label).toBe('Running Hot');
      expect(
        extractPhysicalDiskPresentationData(raisedHostDisk, resolve, ['host-raised'])
          .temperatureThresholds,
      ).toEqual({ warning: 75, critical: 80 });
    });

    it('calls no disk hot when its temperature alerting is off', () => {
      const off = () => null;
      const data = extractPhysicalDiskPresentationData(buildDisk('sda', { temperature: 80 }), off);
      expect(data.temperatureThresholds).toBeNull();
      expect(getPhysicalDiskHealthStatus(data).label).toBe('Healthy');
      expect(
        getTemperatureTextClass(80, getPhysicalDiskTemperatureThresholds(data), 'diskTemperature'),
      ).toBe('text-base-content');
    });

    it('never calls a retained reading hot', () => {
      const silent = buildDisk('sda', {
        temperature: 80,
        collection: {
          temperature: {
            state: 'unavailable',
            source: 'host_agent',
            reason: 'host agent stopped reporting',
          },
        },
      });
      expect(verdictOf(silent).label).toBe('Healthy');
      // A source that predates collection state is current.
      expect(verdictOf(buildDisk('sdb', { temperature: 80, collection: undefined })).label).toBe(
        'Running Hot',
      );
    });

    it('keeps Replace Now for failure evidence on a hot disk', () => {
      const pending = verdictOf(
        buildDisk('sda', {
          temperature: 72,
          risk: {
            level: 'critical',
            reasons: [
              {
                code: 'pending_sectors',
                severity: 'critical',
                summary: 'Pending sectors detected (2)',
              },
            ],
          },
        }),
      );
      expect(pending).toEqual({
        label: 'Replace Now',
        summary: 'Pending sectors detected (2)',
        tone: 'text-red-700 dark:text-red-300',
      });
      expect(verdictOf(buildDisk('sdb', { temperature: 72, health: 'FAILED' })).label).toBe(
        'Replace Now',
      );
    });

    it('lets a hot disk outrank warning-level wear and SMART evidence', () => {
      const wornAndHot = verdictOf(
        buildDisk('sda', {
          temperature: 72,
          risk: {
            level: 'warning',
            reasons: [
              { code: 'wearout_low', severity: 'warning', summary: 'SSD life remaining is 8%' },
            ],
          },
        }),
      );
      expect(wornAndHot.label).toBe('Running Hot');

      const wornAndWarm = verdictOf(
        buildDisk('sdb', {
          temperature: 52,
          risk: {
            level: 'warning',
            reasons: [
              { code: 'wearout_low', severity: 'warning', summary: 'SSD life remaining is 8%' },
            ],
          },
        }),
      );
      expect(wornAndWarm).toEqual({
        label: 'Needs Attention',
        summary: 'SSD life remaining is 8%',
        tone: 'text-amber-700 dark:text-amber-300',
      });
    });

    it('keeps a critical level that no listed reason explains as Replace Now', () => {
      const data = extractPhysicalDiskPresentationData(
        buildDisk('sda', {
          risk: {
            level: 'critical',
            reasons: [
              { code: 'crc_errors', severity: 'monitor', summary: 'UDMA CRC errors detected (2)' },
              { code: 'wearout_low', severity: 'warning', summary: 'SSD life remaining is 8%' },
            ],
          },
        }),
      );
      expect(getPhysicalDiskHealthStatus(data)).toEqual({
        label: 'Replace Now',
        summary: 'Disk health has degraded to a critical state.',
        tone: 'text-red-700 dark:text-red-300',
      });
    });

    it('decides the verdict from severities even without display text', () => {
      const data = extractPhysicalDiskPresentationData(
        buildDisk('sda', {
          risk: {
            level: 'critical',
            reasons: [
              { code: 'wearout_low', severity: 'warning', summary: 'SSD life remaining is 8%' },
              { code: 'pending_sectors', severity: 'critical', summary: '' },
            ],
          },
        }),
      );
      expect(data.riskReasons).toEqual(['SSD life remaining is 8%']);
      expect(getPhysicalDiskHealthStatus(data)).toEqual({
        label: 'Replace Now',
        summary: 'Disk health has degraded to a critical state.',
        tone: 'text-red-700 dark:text-red-300',
      });
    });

    it('reads severities case-insensitively and in any order within a class', () => {
      const shouting = verdictOf(
        buildDisk('sda', {
          risk: {
            level: 'CRITICAL',
            reasons: [
              {
                code: 'media_errors',
                severity: ' Critical ',
                summary: 'Media errors detected (4)',
              },
            ],
          },
        }),
      );
      expect(shouting.label).toBe('Replace Now');
      expect(shouting.summary).toBe('Media errors detected (4)');

      const unsorted = verdictOf(
        buildDisk('sdb', {
          risk: {
            level: 'critical',
            reasons: [
              { code: 'wearout_low', severity: 'warning', summary: 'SSD life remaining is 8%' },
              {
                code: 'pending_sectors',
                severity: 'critical',
                summary: 'Pending sectors detected (2)',
              },
            ],
          },
        }),
      );
      expect(unsorted.summary).toBe('Pending sectors detected (2)');
    });

    it('sorts and filters hot disks by the action their verdict asks for', () => {
      const warm = buildDisk('sdc', { temperature: 52 });
      const worn = buildDisk('sdd', {
        risk: {
          level: 'warning',
          reasons: [
            { code: 'wearout_low', severity: 'warning', summary: 'SSD life remaining is 8%' },
          ],
        },
      });
      const hotDisk = buildDisk('sda', { temperature: 72 });
      const failing = buildDisk('sdb', {
        risk: {
          level: 'critical',
          reasons: [
            { code: 'media_errors', severity: 'critical', summary: 'Media errors detected (4)' },
          ],
        },
      });
      const healthy = buildDisk('sde', { temperature: 38 });
      const disks = [healthy, warm, worn, hotDisk, failing];
      const dataMap = buildPhysicalDiskPresentationDataMap(disks);
      const sorted = (healthFilter: 'all' | 'attention' | 'critical' | 'warning') =>
        filterAndSortPhysicalDisks(disks, {
          selectedNode: null,
          healthFilter,
          searchTerm: '',
          getDiskData: (disk) => dataMap.get(disk.id)!,
          matchesNode: () => true,
        }).map((disk) => disk.id);

      // Device order alone would put each hot disk first.
      expect(sorted('all')).toEqual(['sdb', 'sda', 'sdd', 'sdc', 'sde']);
      expect(sorted('attention')).toEqual(['sdb', 'sda', 'sdd']);
      expect(sorted('critical')).toEqual(['sdb', 'sda']);
      expect(sorted('warning')).toEqual(['sdd']);
    });
  });

  it('detects SMART warnings from counters', () => {
    expect(
      hasPhysicalDiskSmartWarning({
        ...makeDiskData({
          health: 'PASSED',
          wearout: 50,
          type: 'hdd',
        }),
        smartAttributes: { pendingSectors: 2 },
      }),
    ).toBe(true);
  });

  it('returns role, parent, and platform labels canonically', () => {
    expect(
      getPhysicalDiskRoleLabel({
        ...makeDiskData({
          health: 'PASSED',
          wearout: 50,
          type: 'ssd',
        }),
        storageRole: 'cache_pool',
      }),
    ).toBe('Cache Pool');
    expect(getPhysicalDiskRoleLabel(makeDiskData({ type: 'nvme' }))).toBe('NVMe disk');
    expect(getPhysicalDiskRoleLabel(makeDiskData({ type: 'sata' }))).toBe('SATA disk');
    expect(getPhysicalDiskRoleLabel(makeDiskData({ type: 'sas' }))).toBe('SAS disk');
    expect(
      getPhysicalDiskParentLabel({
        ...makeDiskData({
          health: 'PASSED',
          wearout: 50,
          type: 'ssd',
        }),
        storageGroup: 'tank',
      }),
    ).toBe('tank');
    expect(getPhysicalDiskParentLabel(makeDiskData({ storageGroup: '', used: 'ZFS' }))).toBe('ZFS');
    expect(getPhysicalDiskParentLabel(makeDiskData({ storageGroup: 'tank', used: 'ZFS' }))).toBe(
      'tank',
    );
    expect(getPhysicalDiskParentLabel(makeDiskData({ storageGroup: '', used: 'unknown' }))).toBe(
      '',
    );
    expect(getPhysicalDiskLifeLabel(makeDiskData({ wearout: 96 }))).toBe('96%');
    expect(getPhysicalDiskLifeLabel(makeDiskData({ wearout: 0, type: 'ssd' }))).toBe('0%');
    // Backend rule: a 0 from a spinning disk means no wear reading, not a spent disk.
    expect(getPhysicalDiskLifeLabel(makeDiskData({ wearout: 0, type: 'hdd' }))).toBe('');
    expect(getPhysicalDiskLifeLabel(makeDiskData({ wearout: -1 }))).toBe('');
    expect(getPhysicalDiskLifeTextClass(makeDiskData({ wearout: 96 }))).toContain('text-green');
    expect(getPhysicalDiskLifeTextClass(makeDiskData({ wearout: 35 }))).toContain('text-amber');
    expect(getPhysicalDiskLifeTextClass(makeDiskData({ wearout: 9 }))).toContain('text-red');
    expect(getPhysicalDiskPlatformLabel({} as Resource, 'PVE')).toBe('PVE');
    expect(
      getPhysicalDiskSourceBadgePresentation({
        platformType: 'proxmox-pve',
      } as Resource),
    ).toEqual({
      label: 'PVE',
      className:
        'bg-orange-100 text-orange-700 dark:bg-orange-900 dark:text-orange-400 inline-flex max-w-full min-w-0 justify-center overflow-hidden text-ellipsis px-1 sm:px-1.5 py-px text-[9px] font-medium',
    });
    expect(
      getPhysicalDiskSourceKey({
        platformType: 'agent',
        platformData: { sources: ['agent', 'proxmox'] },
      } as unknown as Resource),
    ).toBe('proxmox-pve');
    expect(
      getPhysicalDiskSourceBadgePresentation({
        platformType: 'agent',
        platformData: { sources: ['agent', 'proxmox'] },
      } as unknown as Resource).label,
    ).toBe('PVE');
    expect(
      getPhysicalDiskSourceKey({
        platformType: 'agent',
        sources: ['agent'],
        platformScopes: ['agent', 'proxmox-pve'],
      } as unknown as Resource),
    ).toBe('proxmox-pve');
  });

  it('returns host, health summary, and empty-state presentation canonically', () => {
    expect(
      getPhysicalDiskHostLabel(
        {
          ...makeDiskData({
            health: 'PASSED',
            wearout: 50,
            type: 'ssd',
          }),
          node: 'tower',
        },
        { parentName: 'fallback-host' } as Resource,
      ),
    ).toBe('tower');

    expect(
      getPhysicalDiskHealthSummary({
        label: 'Healthy',
        summary: 'No active disk-health issues.',
        tone: 'text-base-content',
      }),
    ).toBe('');

    expect(
      getPhysicalDiskHealthSummary({
        label: 'Needs Attention',
        summary: 'Pending sectors detected.',
        tone: 'text-amber-700 dark:text-amber-300',
      }),
    ).toBe('Pending sectors detected.');
    expect(getPhysicalDiskHealthStatus(makeDiskData({ health: 'UNKNOWN' })).label).toBe('Unknown');
    // PVE reports SCSI/SAS drives as OK; older servers pass it through raw (#1595)
    expect(getPhysicalDiskHealthStatus(makeDiskData({ health: 'OK' })).label).toBe('Healthy');

    expect(
      getPhysicalDiskEmptyStatePresentation({
        selectedNodeName: 'tower',
        searchTerm: '',
        diskCount: 0,
        hasPVENodes: true,
      }),
    ).toMatchObject({
      title: 'No physical disks found',
      nodeMessage: 'for node tower',
      filterMessages: [],
      showRequirements: true,
      fallbackMessage:
        'No Proxmox nodes configured. Add Proxmox VE in Settings → Infrastructure to monitor physical disks.',
      requirementsTitle: 'Physical disk monitoring requirements:',
      requirementsItems: expect.arrayContaining([
        'Enable "Monitor physical disk health (SMART)" in Settings → Infrastructure for the Proxmox node',
      ]),
    });

    expect(
      getPhysicalDiskEmptyStatePresentation({
        selectedNodeName: null,
        searchTerm: '',
        diskCount: 4,
        hasPVENodes: true,
        healthFilter: 'attention',
        sourceFilterLabel: 'PVE',
        roleFilterLabel: 'Cache Pool',
        groupFilterLabel: 'tank',
      }),
    ).toMatchObject({
      title: 'No disks need attention',
      filterMessages: ['from PVE', 'with role Cache Pool', 'in tank'],
      showRequirements: false,
    });
  });

  it('reads a disk the agent left asleep as Standby, not as unreported health (#6451)', () => {
    // smartctl -n standby on a Synology/TrueNAS/Linux agent: no SMART verdict,
    // serial and temperature marked unavailable because the disk is asleep.
    const standbyResource = {
      id: 'nas-sdb',
      type: 'physical_disk',
      name: 'sdb',
      platformType: 'agent',
      status: 'online',
      physicalDisk: {
        devPath: '/dev/sdb',
        model: 'WDC WD40EFRX',
        health: '',
        collection: {
          serial: { state: 'unavailable', source: 'smartctl', reason: 'disk is in standby' },
          temperature: { state: 'unavailable', source: 'smartctl', reason: 'disk is in standby' },
        },
      },
    } as unknown as Resource;
    const standby = extractPhysicalDiskPresentationData(standbyResource);

    expect(isPhysicalDiskCollectionInStandby(standbyResource.physicalDisk?.collection)).toBe(true);
    expect(standby.spunDown).toBe(true);
    expect(getPhysicalDiskHealthStatus(standby)).toEqual({
      label: 'Standby',
      summary:
        'Disk is spun down. Pulse does not wake it to read SMART health, so health updates when the disk is next active.',
      tone: 'text-base-content',
    });
    expect(getPhysicalDiskHealthIndicator(standby)).toEqual({ variant: 'muted', label: 'Standby' });
    // Its health is still not known, so it stays out of both Healthy and Attention.
    expect(getPhysicalDiskNormalizedHealth(standbyResource, standby)).toBe('unknown');

    // A disk whose probe simply returned nothing keeps the unreported reading.
    const noData = makeDiskData({
      health: 'UNKNOWN',
      collection: {
        temperature: {
          state: 'unavailable',
          source: 'smartctl',
          reason: 'SMART probe returned no usable temperature data',
        },
      },
    });
    expect(isPhysicalDiskCollectionInStandby(noData.collection)).toBe(false);
    expect(getPhysicalDiskHealthStatus(noData).label).toBe('Unknown');

    // A reported verdict outranks standby: a known-good disk stays Healthy,
    // a failed one still says Replace Now.
    expect(
      getPhysicalDiskHealthStatus(makeDiskData({ health: 'PASSED', spunDown: true })).label,
    ).toBe('Healthy');
    expect(
      getPhysicalDiskHealthStatus(makeDiskData({ health: 'FAILED', spunDown: true })).label,
    ).toBe('Replace Now');
  });

  it('keeps Unraid disks with missing SMART data out of attention unless Unraid reports a fault', () => {
    const spunDownUnraidDisk = makeDiskData({
      health: 'UNKNOWN',
      storageRole: 'data',
      storageGroup: 'unraid-array',
      storageState: 'online',
      spunDown: true,
      temperature: 0,
    });
    const spunDownResource = {
      status: 'offline',
      platformType: 'agent',
      physicalDisk: {
        health: 'UNKNOWN',
        storageRole: 'data',
        storageGroup: 'unraid-array',
        storageState: 'online',
        spunDown: true,
      },
    } as unknown as Resource;

    expect(isUnraidPhysicalDisk(spunDownUnraidDisk)).toBe(true);
    expect(hasUnraidPhysicalDiskFaultSignal(spunDownUnraidDisk)).toBe(false);
    expect(getPhysicalDiskHealthStatus(spunDownUnraidDisk)).toMatchObject({
      label: 'Online',
      summary: 'No active disk-health issues.',
    });
    expect(getPhysicalDiskNormalizedHealth(spunDownResource, spunDownUnraidDisk)).toBe('healthy');

    const diskWithUnraidErrors = makeDiskData({
      health: 'UNKNOWN',
      riskLevel: 'warning',
      riskReasons: ['Unraid disk disk2 reports 3 error(s)'],
      storageRole: 'data',
      storageGroup: 'unraid-array',
      storageState: 'online',
      errorCount: 3,
    });
    expect(hasUnraidPhysicalDiskFaultSignal(diskWithUnraidErrors)).toBe(true);
    expect(getPhysicalDiskHealthStatus(diskWithUnraidErrors)).toMatchObject({
      label: 'Needs Attention',
      summary: 'Unraid disk disk2 reports 3 error(s)',
    });

    const missingUnraidDisk = makeDiskData({
      health: 'FAILED',
      storageRole: 'data',
      storageGroup: 'unraid-array',
      storageState: 'missing',
      riskLevel: 'critical',
      riskReasons: ['Unraid disk disk3 is MISSING'],
    });
    expect(hasUnraidPhysicalDiskFaultSignal(missingUnraidDisk)).toBe(true);
    expect(getPhysicalDiskHealthStatus(missingUnraidDisk)).toMatchObject({
      label: 'Replace Now',
      summary: 'Unraid disk disk3 is MISSING',
    });
  });

  it('extracts search and sort presentation canonically from resources', () => {
    const warningDisk = {
      id: 'disk-warning',
      name: 'disk-warning',
      physicalDisk: {
        devPath: '/dev/sdb',
        model: 'Cache SSD',
        serial: 'SERIAL-2',
        diskType: 'ssd',
        health: 'PASSED',
        storageRole: 'cache_pool',
        storageGroup: 'tank',
        risk: {
          level: 'warning',
          reasons: [{ summary: 'Pending sectors detected.' }],
        },
        smart: { pendingSectors: 2 },
      },
      identity: { hostname: 'tower' },
      canonicalIdentity: { hostname: 'tower' },
      platformType: 'proxmox-pve',
    } as unknown as Resource;

    const healthyDisk = {
      id: 'disk-healthy',
      name: 'disk-healthy',
      physicalDisk: {
        devPath: '/dev/sda',
        model: 'Archive HDD',
        serial: 'SERIAL-1',
        diskType: 'hdd',
        health: 'PASSED',
      },
      identity: { hostname: 'tower' },
      canonicalIdentity: { hostname: 'tower' },
      platformType: 'proxmox-pve',
    } as unknown as Resource;

    const warningData = extractPhysicalDiskPresentationData(warningDisk);
    const healthyData = extractPhysicalDiskPresentationData(healthyDisk);

    expect(warningData.model).toBe('Cache SSD');
    expect(warningData.riskReasons).toEqual(['Pending sectors detected.']);
    expect(matchesPhysicalDiskSearch(warningDisk, warningData, 'cache')).toBe(true);
    expect(matchesPhysicalDiskSearch(warningDisk, warningData, 'tank')).toBe(true);
    expect(matchesPhysicalDiskSearch(warningDisk, warningData, 'node:tower')).toBe(true);
    expect(matchesPhysicalDiskSearch(warningDisk, warningData, 'node:pve1')).toBe(false);
    expect(
      matchesPhysicalDiskSearch(
        warningDisk,
        {
          ...warningData,
          wwn: '5-c500-da60ca43',
          controller: '/dev/sg2',
          target: 'sssraid,0,1',
          type: 'sas',
          instance: 'cluster-a',
        },
        '5-c500 sssraid cluster-a sas',
      ),
    ).toBe(true);
    expect(getPhysicalDiskSourceKey(warningDisk)).toBe('proxmox-pve');
    expect(getPhysicalDiskRoleFilterValue(warningData)).toBe('cache-pool');
    expect(normalizePhysicalDiskFacetFilter(' Cache Pool ')).toBe('cache-pool');
    expect(buildPhysicalDiskRoleFilterOptions([warningDisk, healthyDisk])).toContainEqual({
      value: 'cache-pool',
      label: 'Cache Pool',
    });
    expect(buildPhysicalDiskRoleFilterOptions([warningDisk, healthyDisk])[0]).toEqual({
      value: 'all',
      label: PHYSICAL_DISK_ALL_ROLES_FILTER_LABEL,
    });
    expect(buildPhysicalDiskGroupFilterOptions([warningDisk, healthyDisk])).toContainEqual({
      value: 'tank',
      label: 'tank',
    });
    expect(buildPhysicalDiskGroupFilterOptions([warningDisk, healthyDisk])[0]).toEqual({
      value: 'all',
      label: PHYSICAL_DISK_ALL_GROUPS_FILTER_LABEL,
    });
    expect(getPhysicalDiskNormalizedHealth(warningDisk, warningData)).toBe('warning');
    expect(
      comparePhysicalDiskPresentation(warningDisk, warningData, healthyDisk, healthyData),
    ).toBeLessThan(0);
    expect(buildPhysicalDiskPresentationDataMap([warningDisk, healthyDisk]).size).toBe(2);
    expect(
      filterAndSortPhysicalDisks([warningDisk, healthyDisk], {
        selectedNode: null,
        searchTerm: 'cache',
        sourceFilter: 'proxmox-pve',
        healthFilter: 'attention',
        roleFilter: 'cache-pool',
        groupFilter: 'tank',
        getDiskData: (disk) => (disk.id === warningDisk.id ? warningData : healthyData),
        matchesNode: () => true,
      }).map((disk) => disk.id),
    ).toEqual(['disk-warning']);
    expect(
      filterAndSortPhysicalDisks(
        [
          warningDisk,
          {
            ...healthyDisk,
            id: 'pbs-disk',
            platformType: 'proxmox-pbs',
            sources: ['agent', 'pbs'],
          },
        ],
        {
          selectedNode: null,
          searchTerm: '',
          sourceFilter: 'proxmox-all',
          healthFilter: 'all',
          getDiskData: (disk) => (disk.id === warningDisk.id ? warningData : healthyData),
          matchesNode: () => true,
        },
      ).map((disk) => disk.id),
    ).toEqual(['disk-warning', 'pbs-disk']);
    expect(
      filterAndSortPhysicalDisks(
        [
          {
            ...healthyDisk,
            id: 'megaraid-member',
            platformType: 'agent',
            sources: ['agent'],
            platformScopes: ['agent', 'proxmox-pve'],
          },
        ],
        {
          selectedNode: null,
          searchTerm: '',
          sourceFilter: 'proxmox-all',
          healthFilter: 'all',
          getDiskData: () => healthyData,
          matchesNode: () => true,
        },
      ).map((disk) => disk.id),
    ).toEqual(['megaraid-member']);
    expect(
      filterAndSortPhysicalDisks([warningDisk, healthyDisk], {
        selectedNode: null,
        searchTerm: '',
        sourceFilter: 'agent',
        healthFilter: 'all',
        getDiskData: (disk) => (disk.id === warningDisk.id ? warningData : healthyData),
        matchesNode: () => true,
      }).map((disk) => disk.id),
    ).toEqual([]);
  });
});

describe('wearout evidence boundary', () => {
  // Mirrors storagehealth.WearoutReported on the server. The Physical Disks
  // view and the alert path have to agree about the same disk, so both gate on
  // this predicate rather than each picking their own boundary.
  it('treats -1 as unreported and a real 0 as evidence only from endurance-reporting devices', () => {
    expect(isPhysicalDiskWearoutReported(makeDiskData({ wearout: -1, type: 'ssd' }))).toBe(false);
    expect(isPhysicalDiskWearoutReported(makeDiskData({ wearout: 0, type: 'ssd' }))).toBe(true);
    expect(isPhysicalDiskWearoutReported(makeDiskData({ wearout: 0, type: 'NVMe' }))).toBe(true);
    expect(isPhysicalDiskWearoutReported(makeDiskData({ wearout: 0, type: 'hdd' }))).toBe(false);
    expect(isPhysicalDiskWearoutReported(makeDiskData({ wearout: 0, type: '' }))).toBe(false);
    expect(isPhysicalDiskWearoutReported(makeDiskData({ wearout: 42, type: 'hdd' }))).toBe(true);
  });

  it('flags a spent SSD but leaves a rotational zero alone', () => {
    expect(
      getPhysicalDiskHealthStatus(makeDiskData({ health: 'PASSED', wearout: 0, type: 'ssd' }))
        .label,
    ).toBe('Needs Attention');
    expect(
      getPhysicalDiskHealthStatus(makeDiskData({ health: 'PASSED', wearout: 0, type: 'hdd' }))
        .label,
    ).toBe('Healthy');
  });

  it('trusts a proven 0 whose type names only the link', () => {
    const spent = makeDiskData({ health: 'PASSED', wearout: 0, wearoutSpent: true, type: 'sata' });
    expect(getPhysicalDiskHealthStatus(spent).label).toBe('Needs Attention');
    expect(getPhysicalDiskLifeTextClass(spent)).toBe('text-red-700 dark:text-red-300');
    expect(isPhysicalDiskWearoutReported(makeDiskData({ wearout: 0, type: 'sata' }))).toBe(false);
  });

  it('mutes the life column when there is no endurance evidence', () => {
    expect(getPhysicalDiskLifeTextClass(makeDiskData({ wearout: -1, type: 'ssd' }))).toBe(
      PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS,
    );
    expect(getPhysicalDiskLifeTextClass(makeDiskData({ wearout: 0, type: 'hdd' }))).toBe(
      PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS,
    );
    expect(getPhysicalDiskLifeTextClass(makeDiskData({ wearout: 0, type: 'ssd' }))).toBe(
      'text-red-700 dark:text-red-300',
    );
  });
});

describe('physical disk source freshness', () => {
  const makeResource = (overrides: Partial<Resource> = {}): Resource =>
    ({
      id: 'disk-stale-1',
      type: 'physical_disk',
      name: 'Samsung 870 EVO',
      platformId: 'pve-cluster',
      platformType: 'proxmox-pve',
      sourceType: 'api',
      status: 'online',
      lastSeen: Date.now() - 15 * 60_000,
      physicalDisk: {
        devPath: '/dev/sda',
        model: 'Samsung 870 EVO',
        diskType: 'ssd',
        sizeBytes: 1_000_000_000_000,
        health: 'PASSED',
        wearout: 94,
        temperature: 72,
      },
      ...overrides,
    }) as unknown as Resource;

  const isoAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();

  it('extracts stale freshness from impaired sourceStatus and prefers top-level over platformData', () => {
    const staleResource = makeResource({
      sourceStatus: {
        proxmox: {
          status: 'error',
          lastSeen: isoAgo(12),
          error: 'Proxmox API timed out',
        },
      },
    });
    expect(extractPhysicalDiskFreshness(staleResource)).toMatchObject({
      freshness: 'stale',
      freshnessError: 'Proxmox API timed out',
    });

    // Live top-level recovery clears an older stale platformData.sourceStatus copy.
    const recovered = makeResource({
      sourceStatus: { proxmox: { status: 'online', lastSeen: isoAgo(0) } },
      platformData: {
        sourceStatus: { proxmox: { status: 'stale', error: 'old timeout' } },
      },
    });
    expect(extractPhysicalDiskFreshness(recovered).freshness).toBe('fresh');

    // Availability checks are not a disk's own telemetry source.
    const availabilityOnly = makeResource({
      sourceStatus: {
        availability: { status: 'stale' },
        proxmox: { status: 'online', lastSeen: isoAgo(0) },
      },
    });
    expect(extractPhysicalDiskFreshness(availabilityOnly).freshness).toBe('fresh');
  });

  it('surfaces Stale for stale healthy disks, preserves Replace Now for stale failed disks, and treats stale temps and life as last known', () => {
    const staleHot = extractPhysicalDiskPresentationData(
      makeResource({
        sourceStatus: {
          proxmox: {
            status: 'stale',
            lastSeen: isoAgo(20),
            error: 'node polling stalled',
          },
        },
      }),
    );

    // Retained 72°C must not trigger live Running Hot; Health reads Stale instead.
    expect(getPhysicalDiskHealthStatus(staleHot)).toMatchObject({
      label: 'Stale',
      tone: 'text-amber-700 dark:text-amber-300',
    });
    expect(getPhysicalDiskHealthStatus(staleHot).summary).toContain('node polling stalled');
    expect(getPhysicalDiskTemperaturePresentation(staleHot)).toMatchObject({
      label: '72°C',
      current: false,
    });
    expect(getPhysicalDiskLifeTextClass(staleHot)).toBe(PHYSICAL_DISK_TEMPERATURE_LAST_KNOWN_CLASS);
    expect(getPhysicalDiskNormalizedHealth(makeResource(), staleHot)).toBe('warning');

    // A critical drive fault remains Replace Now even when its source stops updating.
    const staleFailed = extractPhysicalDiskPresentationData(
      makeResource({
        sourceStatus: { agent: { status: 'stale', lastSeen: isoAgo(10) } },
        physicalDisk: {
          devPath: '/dev/sdb',
          model: 'Archive HDD',
          diskType: 'hdd',
          sizeBytes: 4_000_000_000_000,
          health: 'FAILED',
          temperature: 44,
        },
      }),
    );
    expect(getPhysicalDiskHealthStatus(staleFailed)).toMatchObject({
      label: 'Replace Now',
      tone: 'text-red-700 dark:text-red-300',
    });
    expect(getPhysicalDiskNormalizedHealth(makeResource(), staleFailed)).toBe('critical');
  });

  it('sorts stale disks above fresh healthy disks and matches stale and error search terms', () => {
    const freshResource = makeResource({
      id: 'disk-fresh',
      sourceStatus: { proxmox: { status: 'online', lastSeen: isoAgo(0) } },
      physicalDisk: {
        devPath: '/dev/sda',
        model: 'Fresh SSD',
        diskType: 'ssd',
        sizeBytes: 1_000_000_000_000,
        health: 'PASSED',
        temperature: 34,
      },
    });
    const staleResource = makeResource({
      id: 'disk-stale',
      sourceStatus: {
        proxmox: {
          status: 'error',
          lastSeen: isoAgo(15),
          error: 'pve-b API timed out',
        },
      },
      physicalDisk: {
        devPath: '/dev/sdb',
        model: 'Stale SSD',
        diskType: 'ssd',
        sizeBytes: 1_000_000_000_000,
        health: 'PASSED',
        temperature: 38,
      },
    });
    const failedResource = makeResource({
      id: 'disk-failed',
      sourceStatus: { proxmox: { status: 'online', lastSeen: isoAgo(0) } },
      physicalDisk: {
        devPath: '/dev/sdc',
        model: 'Failed HDD',
        diskType: 'hdd',
        sizeBytes: 2_000_000_000_000,
        health: 'FAILED',
        temperature: 40,
      },
    });
    const byId = new Map(
      [freshResource, staleResource, failedResource].map((item) => [
        item.id,
        extractPhysicalDiskPresentationData(item),
      ]),
    );

    expect(
      filterAndSortPhysicalDisks([freshResource, staleResource, failedResource], {
        selectedNode: null,
        searchTerm: '',
        healthFilter: 'all',
        getDiskData: (item) => byId.get(item.id)!,
        matchesNode: () => true,
      }).map((item) => item.id),
    ).toEqual(['disk-failed', 'disk-stale', 'disk-fresh']);

    expect(
      filterAndSortPhysicalDisks([freshResource, staleResource], {
        selectedNode: null,
        searchTerm: '',
        healthFilter: 'healthy',
        getDiskData: (item) => byId.get(item.id)!,
        matchesNode: () => true,
      }).map((item) => item.id),
    ).toEqual(['disk-fresh']);

    expect(
      filterAndSortPhysicalDisks([freshResource, staleResource], {
        selectedNode: null,
        searchTerm: '',
        healthFilter: 'attention',
        getDiskData: (item) => byId.get(item.id)!,
        matchesNode: () => true,
      }).map((item) => item.id),
    ).toEqual(['disk-stale']);

    expect(matchesPhysicalDiskSearch(staleResource, byId.get('disk-stale')!, 'stale')).toBe(true);
    expect(matchesPhysicalDiskSearch(staleResource, byId.get('disk-stale')!, 'api timed out')).toBe(
      true,
    );
    expect(matchesPhysicalDiskSearch(freshResource, byId.get('disk-fresh')!, 'stale')).toBe(false);
  });

  it('qualifies backend health-stale physical disks and ignores availability-only staleness when primary source is online', () => {
    const healthStaleDisk = makeResource({
      id: 'disk-health-stale',
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    });
    expect(extractPhysicalDiskFreshness(healthStaleDisk)).toMatchObject({
      freshness: 'stale',
      freshnessError: 'No report for 14m',
    });

    const presentation = extractPhysicalDiskPresentationData(healthStaleDisk);
    expect(getPhysicalDiskHealthStatus(presentation)).toMatchObject({
      label: 'Stale',
      tone: 'text-amber-700 dark:text-amber-300',
    });
    expect(getPhysicalDiskStaleDetail(presentation)).toContain('No report for 14m');
    expect(getPhysicalDiskNormalizedHealth(healthStaleDisk, presentation)).toBe('warning');

    const availabilityOnly = makeResource({
      id: 'disk-avail-only',
      sourceStatus: {
        availability: { status: 'stale' },
        proxmox: { status: 'online', lastSeen: isoAgo(0) },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    });
    expect(extractPhysicalDiskFreshness(availabilityOnly).freshness).toBe('fresh');
  });

  it('keeps silent disk source timestamps separate from an online sibling source and ignores Go zero-time', () => {
    const maskedDisk = makeResource({
      id: 'disk-masked',
      lastSeen: Date.parse('2026-12-05T05:00:00Z'),
      sourceStatus: {
        proxmox: {
          status: 'stale',
          lastSeen: '0001-01-01T00:00:00Z',
          error: 'SMART poll stalled',
        },
        agent: {
          status: 'online',
          lastSeen: '2026-12-05T05:00:00Z',
        },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
    });

    expect(extractPhysicalDiskFreshness(maskedDisk)).toEqual({
      freshness: 'stale',
      freshnessWarning: 'stale',
      freshnessError: 'SMART poll stalled',
      observedAt: undefined,
      reportedAge: '22m',
    });
  });

  it('classifies disk collection failure statuses separately from silent staleness', () => {
    const failedDisk = makeResource({
      id: 'disk-failed',
      sourceStatus: {
        agent: { status: 'stale', lastSeen: '2026-12-05T04:00:00Z' },
        proxmox: {
          status: 'failed',
          lastSeen: '2026-12-05T04:45:00Z',
          error: 'smartctl permission denied',
        },
      },
    });

    expect(extractPhysicalDiskFreshness(failedDisk)).toEqual({
      freshness: 'stale',
      freshnessWarning: 'collection',
      freshnessError: 'smartctl permission denied',
      observedAt: Date.parse('2026-12-05T04:45:00Z'),
      reportedAge: undefined,
    });
    const failedData = extractPhysicalDiskPresentationData(failedDisk);
    expect(failedData.freshnessWarning).toBe('collection');
    expect(getPhysicalDiskHealthStatus(failedData, Date.parse('2026-12-05T05:00:00Z'))).toEqual({
      label: 'Poll failed',
      summary:
        'Poll failed. Retained last-known disk readings. Last successful refresh 15 mins ago. smartctl permission denied',
      tone: 'text-amber-700 dark:text-amber-300',
    });
    expect(getPhysicalDiskHealthIndicator(failedData)).toEqual({
      variant: 'warning',
      label: 'Poll failed',
    });
    expect(matchesPhysicalDiskSearch(failedDisk, failedData, 'poll failed')).toBe(true);
    expect(matchesPhysicalDiskSearch(failedDisk, failedData, 'collection failed')).toBe(true);
    expect(matchesPhysicalDiskSearch(failedDisk, failedData, 'stale')).toBe(true);
  });

  it('detects TrueNAS physical disks across platformType, sources, sourceStatus, and truenas payload', () => {
    expect(isTrueNASPhysicalDiskResource({ id: 'd1', platformType: 'truenas' })).toBe(true);
    expect(isTrueNASPhysicalDiskResource({ id: 'd2', sources: ['agent', 'truenas'] })).toBe(true);
    expect(
      isTrueNASPhysicalDiskResource({
        id: 'd3',
        sourceStatus: { truenas: { status: 'online' }, agent: { status: 'online' } },
      }),
    ).toBe(true);
    expect(isTrueNASPhysicalDiskResource({ id: 'd4', platformType: 'proxmox-pve' })).toBe(false);
  });

  it('resolves open unacknowledged physical-disk temperature alert severity across metric names', () => {
    const mk = (type: string, level: Alert['level'], acknowledged = false): Alert => ({
      id: `${type}-${level}-${acknowledged}`,
      type,
      level,
      resourceId: 'disk-1',
      resourceName: 'disk-1',
      node: 'nas',
      instance: 'nas',
      message: 'hot',
      value: 52,
      threshold: 55,
      startTime: '2026-12-31T00:00:00Z',
      acknowledged,
    });
    expect(getPhysicalDiskOpenTemperatureAlertSeverity([mk('diskTemperature', 'warning')])).toBe(
      'warning',
    );
    expect(
      getPhysicalDiskOpenTemperatureAlertSeverity([
        mk('temperature', 'warning'),
        mk('disk_temperature', 'critical'),
      ]),
    ).toBe('critical');
    expect(
      getPhysicalDiskOpenTemperatureAlertSeverity([
        mk('diskTemperature', 'critical', true),
        mk('diskTemperature', 'info'),
        mk('disk-health', 'critical'),
      ]),
    ).toBeNull();
  });
});
