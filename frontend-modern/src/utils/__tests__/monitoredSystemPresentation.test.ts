import { describe, expect, it } from 'vitest';

import {
  buildMonitoredSystemImpactPreviewUnavailableState,
  formatMonitoredSystemImpactPreviewSummary,
  formatMonitoredSystemImpactPreviewUnavailableMessage,
  formatMonitoredSystemSurfaceAttribution,
  getMonitoredSystemImpactPreviewTitle,
  getMonitoredSystemImpactPreviewUnavailableTitle,
  getMonitoredSystemExplanationFallbackSummary,
  getMonitoredSystemSourceLabel,
  getMonitoredSystemStatusFallbackSummary,
  getMonitoredSystemSurfaceTypeLabel,
} from '@/utils/monitoredSystemPresentation';

describe('monitoredSystemPresentation', () => {
  it('returns canonical ledger labels and fallback copy without capacity policy copy', () => {
    expect(getMonitoredSystemExplanationFallbackSummary()).toBe(
      'Pulse counts this top-level collection path as one monitored system.',
    );
  });

  it('returns status, source, type, and attribution labels', () => {
    expect(getMonitoredSystemStatusFallbackSummary('online')).toBe(
      'All included top-level collection paths currently report online status.',
    );
    expect(getMonitoredSystemStatusFallbackSummary('warning')).toContain('degraded');
    expect(getMonitoredSystemStatusFallbackSummary('offline')).toContain('offline or disconnected');
    expect(getMonitoredSystemStatusFallbackSummary()).toContain('cannot determine');
    expect(getMonitoredSystemSourceLabel('vmware')).toBe('VMware');
    expect(getMonitoredSystemSourceLabel('unknown')).toBe('');
    expect(getMonitoredSystemSurfaceTypeLabel('docker-host')).toBe('Docker Host');
    expect(getMonitoredSystemSurfaceTypeLabel('custom-system')).toBe('Custom System');
    expect(
      formatMonitoredSystemSurfaceAttribution({
        name: 'esx-a',
        type: 'host',
        source: 'vmware',
      }),
    ).toBe('esx-a (Host via VMware)');
  });

  it('returns impact preview copy without quota math', () => {
    expect(getMonitoredSystemImpactPreviewUnavailableTitle()).toBe(
      'Monitored-system verification is temporarily unavailable',
    );
    expect(getMonitoredSystemImpactPreviewTitle(null)).toBe('Monitored-system impact');
    expect(getMonitoredSystemImpactPreviewTitle({ current_count: 4, projected_count: 5 })).toBe(
      'This change adds monitored systems',
    );
    expect(getMonitoredSystemImpactPreviewTitle({ current_count: 4, projected_count: 3 })).toBe(
      'This change removes monitored systems',
    );
    expect(getMonitoredSystemImpactPreviewTitle({ current_count: 4, projected_count: 4 })).toBe(
      'This change keeps monitored-system count unchanged',
    );
    expect(
      formatMonitoredSystemImpactPreviewSummary({
        current_count: 9,
        projected_count: 11,
      }),
    ).toBe(
      'Pulse currently counts 9 monitored systems. Saving this change would bring the count to 11 monitored systems (+2).',
    );
  });

  it('returns monitored-system unavailable copy', () => {
    expect(
      formatMonitoredSystemImpactPreviewUnavailableMessage(
        'supplemental_inventory_rebuild_pending',
      ),
    ).toBe(
      'Pulse has settled provider-owned inventory and is rebuilding the canonical monitored-system view. You can still save the connection and review the impact in a moment.',
    );
    expect(
      buildMonitoredSystemImpactPreviewUnavailableState({
        code: 'monitored_system_usage_unavailable',
        reason: ' supplemental_inventory_unsettled ',
      }),
    ).toEqual({
      reason: 'supplemental_inventory_unsettled',
      title: 'Monitored-system verification is temporarily unavailable',
      message:
        'Pulse cannot verify the current connection inventory yet. Retry the preview after inventory refreshes. If it stays unavailable, check whether your saved connections load.',
    });
  });
});
