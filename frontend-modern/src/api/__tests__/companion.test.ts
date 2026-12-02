import { beforeEach, describe, expect, it, vi } from 'vitest';
import { CompanionAPI } from '@/api/companion';
import { apiFetchJSON } from '@/utils/apiClient';

vi.mock('@/utils/apiClient', () => ({
  apiFetchJSON: vi.fn(),
}));

describe('CompanionAPI', () => {
  beforeEach(() => {
    vi.mocked(apiFetchJSON).mockReset();
  });

  it('calls canonical /api/settings/companion endpoints', async () => {
    vi.mocked(apiFetchJSON).mockResolvedValue({ watchdog_enabled: false } as never);

    await CompanionAPI.getConfig();
    expect(apiFetchJSON).toHaveBeenCalledWith('/api/settings/companion');

    await CompanionAPI.updateConfig({ watchdog_enabled: true, grace_seconds: 300 });
    expect(apiFetchJSON).toHaveBeenCalledWith('/api/settings/companion', {
      method: 'PUT',
      body: JSON.stringify({ watchdog_enabled: true, grace_seconds: 300 }),
    });

    await CompanionAPI.sendTestAlert();
    expect(apiFetchJSON).toHaveBeenCalledWith('/api/settings/companion/test-alert', {
      method: 'POST',
      body: JSON.stringify({}),
    });

    await CompanionAPI.createBrowserToken();
    expect(apiFetchJSON).toHaveBeenCalledWith('/api/settings/companion/browser-token', {
      method: 'POST',
      body: JSON.stringify({}),
    });

    await CompanionAPI.revokeBrowserToken();
    expect(apiFetchJSON).toHaveBeenCalledWith('/api/settings/companion/browser-token', {
      method: 'DELETE',
    });
  });
});
