import { describe, expect, it } from 'vitest';

import { agentSensorHistoryMetric, agentSensorResourceId } from './agentSensorIdentity';
import { getCanonicalAlertId, matchesAlertIdentifier } from './identity';

describe('alert identity helpers', () => {
  it('treats id as the canonical alert identifier', () => {
    expect(getCanonicalAlertId({ id: 'resource-a::spec-b' })).toBe('resource-a::spec-b');
  });

  it('matches only the canonical identifier', () => {
    const alert = { id: 'canonical-alert-1' };
    expect(matchesAlertIdentifier(alert, 'canonical-alert-1')).toBe(true);
    expect(matchesAlertIdentifier(alert, 'legacy-alert-1')).toBe(false);
    expect(matchesAlertIdentifier(alert, 'missing-alert')).toBe(false);
  });

  it("keeps one sensor's alert ID and history metric on the same encoded ID", () => {
    const metric = agentSensorHistoryMetric('nvme-pci-0100/temp1');
    expect(metric).toBe('sensor:6e766d652d7063692d303130302f74656d7031');
    expect(agentSensorResourceId('host-1', 'nvme-pci-0100/temp1')).toBe(`agent:host-1/${metric}`);
  });
});
