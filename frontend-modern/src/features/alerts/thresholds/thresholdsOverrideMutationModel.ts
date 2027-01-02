import type { RawOverrideConfig } from '@/types/alerts';

import type { Override } from './types';

export const upsertOverride = (overrides: Override[], override: Override): Override[] => {
  const existingIndex = overrides.findIndex((entry) => entry.id === override.id);
  if (existingIndex >= 0) {
    const nextOverrides = [...overrides];
    nextOverrides[existingIndex] = override;
    return nextOverrides;
  }

  return [...overrides, override];
};

export const withThresholdEntries = (
  rawConfig: RawOverrideConfig,
  thresholds: Record<string, number | undefined>,
  previous?: RawOverrideConfig,
): RawOverrideConfig => {
  const next = { ...rawConfig };

  Object.entries(thresholds).forEach(([metric, value]) => {
    if (value !== undefined && value !== null) {
      // SMART limits are plain numbers. The server refuses a pair for them.
      if (metric.startsWith('smart')) {
        next[metric] = value;
        return;
      }
      // Editing another metric must not reset a custom recovery point.
      const saved = previous?.[metric];
      next[metric] =
        saved && typeof saved === 'object' && 'trigger' in saved && saved.trigger === value
          ? saved
          : {
              clear: Math.max(0, value - 5),
              trigger: value,
            };
    }
  });

  return next;
};
