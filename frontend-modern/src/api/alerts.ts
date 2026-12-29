import type { Alert, AlertDeliveryDiagnosis, AlertEvent, Incident } from '@/types/api';
import type {
  AlertConfig,
  BackupAlertConfig,
  DeadManStatus,
  SnapshotAlertConfig,
} from '@/types/alerts';
import { apiFetchJSON, type APIContextOptions } from '@/utils/apiClient';
import { arrayOrEmpty } from './responseUtils';

export interface BackupAlertPreviewDraft {
  backupDefaults: BackupAlertConfig;
  snapshotDefaults: SnapshotAlertConfig;
  overrides?: AlertConfig['overrides'];
  ignoredGuestPrefixes?: string[];
  guestTagWhitelist?: string[];
  guestTagBlacklist?: string[];
}

export class AlertsAPI {
  private static baseUrl = '/api/alerts';

  static async getActive(options?: APIContextOptions): Promise<Alert[]> {
    const url = `${this.baseUrl}/active`;
    return (options ? apiFetchJSON(url, options) : apiFetchJSON(url)) as Promise<Alert[]>;
  }

  static async getHistory(
    params?: {
      limit?: number;
      offset?: number;
      startTime?: string;
      endTime?: string;
      severity?: 'info' | 'warning' | 'critical' | 'all';
      resourceId?: string;
    },
    options?: APIContextOptions,
  ): Promise<Alert[]> {
    const queryParams = new URLSearchParams();
    if (params) {
      Object.entries(params).forEach(([key, value]) => {
        if (value !== undefined) {
          queryParams.append(key, value.toString());
        }
      });
    }

    const url = `${this.baseUrl}/history?${queryParams}`;
    return (options ? apiFetchJSON(url, options) : apiFetchJSON(url)) as Promise<Alert[]>;
  }

  static async getDeliveryDiagnoses(
    options?: APIContextOptions,
  ): Promise<AlertDeliveryDiagnosis[]> {
    const url = `${this.baseUrl}/delivery-diagnosis`;
    const diagnoses = (await (options
      ? apiFetchJSON(url, options)
      : apiFetchJSON(url))) as AlertDeliveryDiagnosis[];
    return arrayOrEmpty<AlertDeliveryDiagnosis>(diagnoses);
  }

  static async getEvents(
    params?: {
      alertIdentifier?: string;
      types?: string[];
      since?: string;
      limit?: number;
    },
    options?: APIContextOptions,
  ): Promise<AlertEvent[]> {
    const query = new URLSearchParams();
    if (params?.alertIdentifier) query.set('alertIdentifier', params.alertIdentifier);
    if (params?.types?.length) query.set('type', params.types.join(','));
    if (params?.since) query.set('since', params.since);
    if (params?.limit) query.set('limit', String(params.limit));
    const suffix = query.size > 0 ? `?${query.toString()}` : '';
    const events = (await apiFetchJSON(`${this.baseUrl}/events${suffix}`, options)) as AlertEvent[];
    return arrayOrEmpty<AlertEvent>(events);
  }

  static async getIncidentTimeline(
    alertIdentifier: string,
    startedAt?: string,
    options?: APIContextOptions,
  ): Promise<Incident | null> {
    const query = new URLSearchParams({ alertIdentifier });
    if (startedAt) {
      query.set('started_at', startedAt);
    }
    const url = `${this.baseUrl}/incidents?${query.toString()}`;
    const incident = (await (options
      ? apiFetchJSON(url, options)
      : apiFetchJSON(url))) as Incident | null;
    return incident;
  }

  static async getIncidentsForResource(
    resourceId: string,
    limit?: number,
    options?: APIContextOptions,
  ): Promise<Incident[]> {
    const query = new URLSearchParams({ resource_id: resourceId });
    if (limit) query.set('limit', String(limit));
    const url = `${this.baseUrl}/incidents?${query.toString()}`;
    const incidents = (await (options
      ? apiFetchJSON(url, options)
      : apiFetchJSON(url))) as Incident[];
    return arrayOrEmpty<Incident>(incidents);
  }

  static async addIncidentNote(
    params: {
      alertIdentifier?: string;
      incidentId?: string;
      note: string;
      user?: string;
    },
    options?: APIContextOptions,
  ): Promise<{ success: boolean }> {
    return apiFetchJSON(`${this.baseUrl}/incidents/note`, {
      ...options,
      method: 'POST',
      body: JSON.stringify({
        alertIdentifier: params.alertIdentifier,
        incident_id: params.incidentId,
        note: params.note,
        user: params.user,
      }),
    }) as Promise<{ success: boolean }>;
  }

  static async acknowledge(
    alertIdentifier: string,
    user?: string,
    options?: APIContextOptions,
  ): Promise<{ success: boolean }> {
    // Use body-based endpoint to avoid URL encoding issues with reverse proxies
    return apiFetchJSON(`${this.baseUrl}/acknowledge`, {
      ...options,
      method: 'POST',
      body: JSON.stringify({ alertIdentifier, user }),
    });
  }

  static async unacknowledge(
    alertIdentifier: string,
    options?: APIContextOptions,
  ): Promise<{ success: boolean }> {
    // Use body-based endpoint to avoid URL encoding issues with reverse proxies
    return apiFetchJSON(`${this.baseUrl}/unacknowledge`, {
      ...options,
      method: 'POST',
      body: JSON.stringify({ alertIdentifier }),
    });
  }

  static async snooze(
    alertIdentifier: string,
    until: string,
    options?: APIContextOptions,
  ): Promise<{ success: boolean; snoozedUntil: string }> {
    return apiFetchJSON(`${this.baseUrl}/snooze`, {
      ...options,
      method: 'POST',
      body: JSON.stringify({ alertIdentifier, until }),
    });
  }

  static async unsnooze(
    alertIdentifier: string,
    options?: APIContextOptions,
  ): Promise<{ success: boolean }> {
    return apiFetchJSON(`${this.baseUrl}/unsnooze`, {
      ...options,
      method: 'POST',
      body: JSON.stringify({ alertIdentifier }),
    });
  }

  // Alert configuration methods
  static async getConfig(options?: APIContextOptions): Promise<AlertConfig> {
    return apiFetchJSON(`${this.baseUrl}/config`, options) as Promise<AlertConfig>;
  }

  // The server keeps the stored value of every top-level key left out.
  static async updateConfig(
    config: Partial<AlertConfig>,
    options?: APIContextOptions,
  ): Promise<{ success: boolean }> {
    return apiFetchJSON(`${this.baseUrl}/config`, {
      ...options,
      method: 'PUT',
      body: JSON.stringify(config),
    });
  }

  /** How many backup and snapshot alerts saving these would raise straight away. */
  static async previewBackupAlerts(
    draft: BackupAlertPreviewDraft,
    options?: APIContextOptions,
  ): Promise<number> {
    const { newAlerts } = (await apiFetchJSON(`${this.baseUrl}/backup-preview`, {
      ...options,
      method: 'POST',
      body: JSON.stringify(draft),
    })) as { newAlerts: number };
    return newAlerts;
  }

  static async getDeadManStatus(options?: APIContextOptions): Promise<DeadManStatus> {
    return (
      options
        ? apiFetchJSON(`${this.baseUrl}/deadman/status`, options)
        : apiFetchJSON(`${this.baseUrl}/deadman/status`)
    ) as Promise<DeadManStatus>;
  }

  static async getDeadManConfig(
    options?: APIContextOptions,
  ): Promise<{ pingUrl: string; configured: boolean }> {
    return apiFetchJSON(`${this.baseUrl}/deadman/config`, options) as Promise<{
      pingUrl: string;
      configured: boolean;
    }>;
  }

  static async updateDeadManConfig(
    pingUrl: string,
    options?: APIContextOptions,
  ): Promise<{
    success: boolean;
    configured: boolean;
  }> {
    return apiFetchJSON(`${this.baseUrl}/deadman/config`, {
      ...options,
      method: 'PUT',
      body: JSON.stringify({ pingUrl }),
    }) as Promise<{ success: boolean; configured: boolean }>;
  }

  static async activate(
    options?: APIContextOptions,
  ): Promise<{ success: boolean; state: string; activationTime?: string }> {
    return apiFetchJSON(`${this.baseUrl}/activate`, {
      ...options,
      method: 'POST',
    });
  }

  static async clearHistory(options?: APIContextOptions): Promise<{ success: boolean }> {
    return apiFetchJSON(`${this.baseUrl}/history`, {
      ...options,
      method: 'DELETE',
    });
  }

  static async bulkAcknowledge(
    alertIdentifiers: string[],
    user?: string,
    options?: APIContextOptions,
  ): Promise<{
    results: Array<{ alertIdentifier: string; success: boolean; error?: string }>;
  }> {
    const response = (await apiFetchJSON(`${this.baseUrl}/bulk/acknowledge`, {
      ...options,
      method: 'POST',
      body: JSON.stringify({ alertIdentifiers, user }),
    })) as {
      results?: Array<{
        alertIdentifier: string;
        success: boolean;
        error?: string;
      }>;
    };
    return {
      ...response,
      results: arrayOrEmpty<{
        alertIdentifier: string;
        success: boolean;
        error?: string;
      }>(response.results),
    };
  }
}
