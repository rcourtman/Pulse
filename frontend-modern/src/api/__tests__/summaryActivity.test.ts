import { beforeEach, describe, expect, it, vi } from 'vitest';

import { apiFetchJSON } from '@/utils/apiClient';
import { recordSummaryOpen, resetSummaryActivityForTest } from '../summaryActivity';

vi.mock('@/utils/apiClient', () => ({ apiFetchJSON: vi.fn() }));

describe('summary activity', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.sessionStorage.clear();
    resetSummaryActivityForTest();
    vi.mocked(apiFetchJSON).mockResolvedValue(null);
  });

  it('counts an open once per browser session, reload included, and sends only that', () => {
    recordSummaryOpen();
    recordSummaryOpen();
    resetSummaryActivityForTest();
    recordSummaryOpen();

    expect(apiFetchJSON).toHaveBeenCalledTimes(1);
    expect(apiFetchJSON).toHaveBeenCalledWith('/api/usage/summary', {
      method: 'POST',
      body: '{"activity":"open"}',
    });
  });
});
