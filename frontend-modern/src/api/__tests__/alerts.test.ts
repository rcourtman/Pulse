import { describe, expect, it, vi, beforeEach } from 'vitest';
import { AlertsAPI } from '../alerts';
import { apiFetchJSON } from '@/utils/apiClient';

vi.mock('@/utils/apiClient', () => ({
  apiFetchJSON: vi.fn(),
}));

describe('AlertsAPI', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  describe('getActive', () => {
    it('fetches active alerts', async () => {
      const mockAlerts = [{ id: 'alert-1', severity: 'critical' }];
      vi.mocked(apiFetchJSON).mockResolvedValueOnce(mockAlerts);

      const result = await AlertsAPI.getActive();

      expect(apiFetchJSON).toHaveBeenCalledWith('/api/alerts/active');
      expect(result).toEqual(mockAlerts);
    });
  });

  describe('getHistory', () => {
    it('fetches history with no params', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce([]);

      await AlertsAPI.getHistory();

      expect(apiFetchJSON).toHaveBeenCalledWith('/api/alerts/history?');
    });

    it('fetches history with params', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce([]);

      await AlertsAPI.getHistory({ limit: 50, severity: 'critical' });

      expect(apiFetchJSON).toHaveBeenCalledWith('/api/alerts/history?limit=50&severity=critical');
    });

    it('handles undefined params', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce([]);

      await AlertsAPI.getHistory({ limit: 10, offset: undefined });

      expect(apiFetchJSON).toHaveBeenCalledWith('/api/alerts/history?limit=10');
    });
  });

  describe('getConfig', () => {
    it('fetches alert config', async () => {
      const mockConfig = { activationState: 'active' };
      vi.mocked(apiFetchJSON).mockResolvedValueOnce(mockConfig);

      const result = await AlertsAPI.getConfig();

      expect(apiFetchJSON).toHaveBeenCalledWith('/api/alerts/config', undefined);
      expect(result).toEqual(mockConfig);
    });

    it('uses canonical v6 payload as-is', async () => {
      const mockConfig = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: { cpu: { trigger: 80, clear: 75 } },
        overrides: {},
        storageDefault: { trigger: 90, clear: 85 },
        disableAllAgents: true,
        disableAllAgentsOffline: true,
        timeThresholds: { agent: 30 },
        metricTimeThresholds: { agent: { cpu: 45 } },
      };
      vi.mocked(apiFetchJSON).mockResolvedValueOnce(mockConfig);

      const result = await AlertsAPI.getConfig();

      expect(result).toEqual(mockConfig);
    });
  });

  describe('updateConfig', () => {
    it('updates alert config', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce({ success: true });

      const config = {
        enabled: true,
        activationState: 'active' as const,
        guestDefaults: {},
        nodeDefaults: {},
        storageDefault: { trigger: 90, clear: 80 },
        overrides: {},
      };
      const result = await AlertsAPI.updateConfig(config);

      expect(apiFetchJSON).toHaveBeenCalledWith(
        '/api/alerts/config',
        expect.objectContaining({
          method: 'PUT',
          body: JSON.stringify(config),
        }),
      );
      expect(result).toEqual({ success: true });
    });

    it('sends canonical v6 config without legacy host aliases', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce({ success: true });

      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: { cpu: { trigger: 80, clear: 75 } },
        overrides: {},
        storageDefault: { trigger: 90, clear: 85 },
        disableAllAgents: true,
        disableAllAgentsOffline: true,
        timeThresholds: { agent: 20 },
        metricTimeThresholds: { agent: { memory: 60 } },
      };

      await AlertsAPI.updateConfig(config as any);

      expect(apiFetchJSON).toHaveBeenCalledWith(
        '/api/alerts/config',
        expect.objectContaining({
          method: 'PUT',
          body: JSON.stringify(config),
        }),
      );
    });
  });

  describe('previewBackupAlerts', () => {
    it('posts backup/snapshot defaults together with draft overrides and guest exclusions', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce({ newAlerts: 3 });

      const draft = {
        backupDefaults: { enabled: false, warningDays: 7, criticalDays: 14, ignoreVMIDs: ['101'] },
        snapshotDefaults: { enabled: false, warningDays: 30, criticalDays: 45 },
        overrides: {
          'pve-1:node1:100': { backup: { enabled: true, warningDays: 7, criticalDays: 14 } },
        },
        ignoredGuestPrefixes: ['dev-'],
        guestTagWhitelist: ['prod'],
        guestTagBlacklist: ['ephemeral'],
      };

      const count = await AlertsAPI.previewBackupAlerts(draft, { expectedOrgID: 'default' });

      expect(apiFetchJSON).toHaveBeenCalledWith(
        '/api/alerts/backup-preview',
        expect.objectContaining({
          expectedOrgID: 'default',
          method: 'POST',
          body: JSON.stringify(draft),
        }),
      );
      expect(count).toBe(3);
    });
  });

  describe('activate', () => {
    it('activates alerts', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce({ success: true, state: 'active' });

      const result = await AlertsAPI.activate();

      expect(apiFetchJSON).toHaveBeenCalledWith(
        '/api/alerts/activate',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(result).toEqual({ success: true, state: 'active' });
    });
  });

  describe('clearHistory', () => {
    it('clears alert history', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce({ success: true });

      const result = await AlertsAPI.clearHistory();

      expect(apiFetchJSON).toHaveBeenCalledWith(
        '/api/alerts/history',
        expect.objectContaining({ method: 'DELETE' }),
      );
      expect(result).toEqual({ success: true });
    });
  });

  describe('bulkAcknowledge', () => {
    it('acknowledges multiple alerts', async () => {
      const results = {
        results: [
          { alertIdentifier: 'canonical:alert-1', success: true },
          { alertIdentifier: 'canonical:alert-2', success: true },
        ],
      };
      vi.mocked(apiFetchJSON).mockResolvedValueOnce(results);

      const result = await AlertsAPI.bulkAcknowledge(['alert-1', 'alert-2'], 'user1');

      expect(apiFetchJSON).toHaveBeenCalledWith(
        '/api/alerts/bulk/acknowledge',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ alertIdentifiers: ['alert-1', 'alert-2'], user: 'user1' }),
        }),
      );
      expect(result).toEqual(results);
    });
  });

  describe('incident normalization', () => {
    it('normalizes a single incident alert identifier', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce({
        id: 'incident-1',
        alertIdentifier: 'canonical:a1',
        alertType: 'cpu',
        level: 'warning',
        resourceId: 'resource-1',
        resourceName: 'resource-1',
        status: 'open',
        openedAt: '2026-03-01T00:00:00Z',
        acknowledged: false,
      });

      const result = await AlertsAPI.getIncidentTimeline('canonical:a1');

      expect(apiFetchJSON).toHaveBeenCalledWith(
        '/api/alerts/incidents?alertIdentifier=canonical%3Aa1',
      );

      expect(result).toMatchObject({
        alertIdentifier: 'canonical:a1',
      });
    });

    it('normalizes incident lists for resources', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce([
        {
          id: 'incident-1',
          alertIdentifier: 'canonical:a1',
          alertType: 'cpu',
          level: 'warning',
          resourceId: 'resource-1',
          resourceName: 'resource-1',
          status: 'open',
          openedAt: '2026-03-01T00:00:00Z',
          acknowledged: false,
        },
      ]);

      const result = await AlertsAPI.getIncidentsForResource('resource-1');

      expect(result[0]).toMatchObject({
        alertIdentifier: 'canonical:a1',
      });
    });

    it('normalizes malformed incident lists to empty arrays', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce(null);

      const result = await AlertsAPI.getIncidentsForResource('resource-1');

      expect(result).toEqual([]);
    });

    it('forwards expectedOrgID on incident timeline, resource incident, and note requests', async () => {
      vi.mocked(apiFetchJSON)
        .mockResolvedValueOnce(null)
        .mockResolvedValueOnce([])
        .mockResolvedValueOnce({ success: true });

      await AlertsAPI.getIncidentTimeline('canonical:a1', '2026-03-01T00:00:00Z', {
        expectedOrgID: 'org-a',
      });
      await AlertsAPI.getIncidentsForResource('resource-1', 10, { expectedOrgID: 'org-a' });
      await AlertsAPI.addIncidentNote(
        { alertIdentifier: 'canonical:a1', incidentId: 'inc-1', note: 'checked' },
        { expectedOrgID: 'org-a' },
      );

      expect(apiFetchJSON).toHaveBeenNthCalledWith(
        1,
        '/api/alerts/incidents?alertIdentifier=canonical%3Aa1&started_at=2026-03-01T00%3A00%3A00Z',
        { expectedOrgID: 'org-a' },
      );
      expect(apiFetchJSON).toHaveBeenNthCalledWith(
        2,
        '/api/alerts/incidents?resource_id=resource-1&limit=10',
        { expectedOrgID: 'org-a' },
      );
      expect(apiFetchJSON).toHaveBeenNthCalledWith(3, '/api/alerts/incidents/note', {
        expectedOrgID: 'org-a',
        method: 'POST',
        body: JSON.stringify({
          alertIdentifier: 'canonical:a1',
          incident_id: 'inc-1',
          note: 'checked',
          user: undefined,
        }),
      });
    });
  });

  describe('collection normalization', () => {
    it('normalizes missing bulk acknowledge results to empty arrays', async () => {
      vi.mocked(apiFetchJSON).mockResolvedValueOnce({ success: true });

      const result = await AlertsAPI.bulkAcknowledge(['alert-1']);

      expect(result).toEqual({ success: true, results: [] });
    });
  });

  describe('incident snooze', () => {
    it('snoozes and resumes by canonical alert identifier', async () => {
      vi.mocked(apiFetchJSON)
        .mockResolvedValueOnce({ success: true, snoozedUntil: '2026-08-27T14:00:00Z' })
        .mockResolvedValueOnce({ success: true });

      await AlertsAPI.snooze('cpu:vm/100', '2026-08-27T14:00:00Z');
      await AlertsAPI.unsnooze('cpu:vm/100');

      expect(apiFetchJSON).toHaveBeenNthCalledWith(1, '/api/alerts/snooze', {
        method: 'POST',
        body: JSON.stringify({
          alertIdentifier: 'cpu:vm/100',
          until: '2026-08-27T14:00:00Z',
        }),
      });
      expect(apiFetchJSON).toHaveBeenNthCalledWith(2, '/api/alerts/unsnooze', {
        method: 'POST',
        body: JSON.stringify({ alertIdentifier: 'cpu:vm/100' }),
      });
    });

    it('forwards expectedOrgID and retry options on alert reads and mutations', async () => {
      vi.mocked(apiFetchJSON)
        .mockResolvedValueOnce([])
        .mockResolvedValueOnce([])
        .mockResolvedValueOnce([])
        .mockResolvedValueOnce({ success: true })
        .mockResolvedValueOnce({ success: true })
        .mockResolvedValueOnce({ success: true, snoozedUntil: '2026-08-27T14:00:00Z' })
        .mockResolvedValueOnce({ success: true })
        .mockResolvedValueOnce({ success: true })
        .mockResolvedValueOnce({ results: [] });

      const readOpts = { expectedOrgID: 'org-a' };
      const writeOpts = { expectedOrgID: 'org-a', retry: false };
      await AlertsAPI.getActive(readOpts);
      await AlertsAPI.getHistory({ limit: 25 }, readOpts);
      await AlertsAPI.getDeliveryDiagnoses(readOpts);
      await AlertsAPI.acknowledge('a1', undefined, writeOpts);
      await AlertsAPI.unacknowledge('a1', writeOpts);
      await AlertsAPI.snooze('a1', '2026-08-27T14:00:00Z', writeOpts);
      await AlertsAPI.unsnooze('a1', writeOpts);
      await AlertsAPI.clearHistory(writeOpts);
      await AlertsAPI.bulkAcknowledge(['a1'], undefined, writeOpts);

      expect(apiFetchJSON).toHaveBeenNthCalledWith(1, '/api/alerts/active', readOpts);
      expect(apiFetchJSON).toHaveBeenNthCalledWith(2, '/api/alerts/history?limit=25', readOpts);
      expect(apiFetchJSON).toHaveBeenNthCalledWith(3, '/api/alerts/delivery-diagnosis', readOpts);
      expect(apiFetchJSON).toHaveBeenNthCalledWith(
        4,
        '/api/alerts/acknowledge',
        expect.objectContaining({ ...writeOpts, method: 'POST' }),
      );
      expect(apiFetchJSON).toHaveBeenNthCalledWith(
        5,
        '/api/alerts/unacknowledge',
        expect.objectContaining({ ...writeOpts, method: 'POST' }),
      );
      expect(apiFetchJSON).toHaveBeenNthCalledWith(
        6,
        '/api/alerts/snooze',
        expect.objectContaining({ ...writeOpts, method: 'POST' }),
      );
      expect(apiFetchJSON).toHaveBeenNthCalledWith(
        7,
        '/api/alerts/unsnooze',
        expect.objectContaining({ ...writeOpts, method: 'POST' }),
      );
      expect(apiFetchJSON).toHaveBeenNthCalledWith(
        8,
        '/api/alerts/history',
        expect.objectContaining({ ...writeOpts, method: 'DELETE' }),
      );
      expect(apiFetchJSON).toHaveBeenNthCalledWith(
        9,
        '/api/alerts/bulk/acknowledge',
        expect.objectContaining({ ...writeOpts, method: 'POST' }),
      );
    });
  });
});
