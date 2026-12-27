import { describe, expect, it } from 'vitest';

import {
  RESOURCE_ANALYSIS_LABEL,
  RESOURCE_SAFE_SUMMARY_LABEL,
  formatResourceAnalysisSummary,
} from '@/utils/resourceAnalysisPresentation';

describe('resourceAnalysisPresentation', () => {
  it('keeps resource investigation labels product-neutral', () => {
    expect(RESOURCE_ANALYSIS_LABEL).toBe('Analysis');
    expect(RESOURCE_SAFE_SUMMARY_LABEL).toBe('Safe Summary');
  });

  it('formats resource analysis summaries with rounded health scores', () => {
    expect(formatResourceAnalysisSummary('A', 91.6)).toBe('Analysis A · 92/100');
  });
});
