import { apiFetchJSON } from '@/utils/apiClient';

export type CompanionWebhookFormat = 'generic' | 'discord' | 'ntfy' | 'slack';

export interface CompanionRelayStatus {
  instance_id: string;
  watchdog_enabled: boolean;
  grace_seconds: number;
  webhook_configured: boolean;
  webhook_format?: CompanionWebhookFormat;
  instance_label?: string;
  state: 'online' | 'offline' | 'alerted' | string;
  last_delivery_at?: string;
  last_delivery_error?: string;
  test_alert_result?: string;
  browser_remote_enabled: boolean;
  browser_token_active: boolean;
  browser_token_expires_at?: number;
  browser_remote_base_url?: string;
  error?: string;
}

export interface CompanionConfigState {
  watchdog_enabled: boolean;
  grace_seconds: number;
  webhook_configured: boolean;
  webhook_host?: string;
  webhook_format: CompanionWebhookFormat;
  instance_label?: string;
  browser_remote_enabled: boolean;
  browser_token_active: boolean;
  browser_token_expires_at?: number;
  tunnel_enabled: boolean;
  tunnel_connected: boolean;
  instance_id?: string;
  last_tunnel_error?: string;
  remote_base_url?: string;
  relay_status?: CompanionRelayStatus;
}

export interface UpdateCompanionConfigRequest {
  watchdog_enabled?: boolean;
  grace_seconds?: number;
  webhook_url?: string;
  clear_webhook?: boolean;
  webhook_format?: CompanionWebhookFormat;
  instance_label?: string;
  browser_remote_enabled?: boolean;
}

export interface CompanionBrowserTokenResponse {
  token: string;
  expires_at: number;
  remote_base_url?: string;
  remote_url?: string;
}

export interface CompanionTestAlertResponse {
  status: string;
  message: string;
}

export class CompanionAPI {
  static async getConfig(): Promise<CompanionConfigState> {
    return apiFetchJSON<CompanionConfigState>('/api/settings/companion');
  }

  static async updateConfig(update: UpdateCompanionConfigRequest): Promise<CompanionConfigState> {
    return apiFetchJSON<CompanionConfigState>('/api/settings/companion', {
      method: 'PUT',
      body: JSON.stringify(update),
    });
  }

  static async sendTestAlert(): Promise<CompanionTestAlertResponse> {
    return apiFetchJSON<CompanionTestAlertResponse>('/api/settings/companion/test-alert', {
      method: 'POST',
      body: JSON.stringify({}),
    });
  }

  static async createBrowserToken(): Promise<CompanionBrowserTokenResponse> {
    return apiFetchJSON<CompanionBrowserTokenResponse>('/api/settings/companion/browser-token', {
      method: 'POST',
      body: JSON.stringify({}),
    });
  }

  static async revokeBrowserToken(): Promise<CompanionConfigState> {
    return apiFetchJSON<CompanionConfigState>('/api/settings/companion/browser-token', {
      method: 'DELETE',
    });
  }
}
