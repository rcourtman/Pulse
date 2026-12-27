import { describe, expect, it } from 'vitest';
import { AI_SETUP_PROVIDER_OPTIONS } from '../aiSettingsModel';

describe('aiSettingsModel', () => {
  it('presents DeepSeek as the current V4 provider family', () => {
    const deepseekOption = AI_SETUP_PROVIDER_OPTIONS.find((option) => option.value === 'deepseek');

    expect(deepseekOption?.description).toBe('V4');
  });
});
