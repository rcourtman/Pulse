import { describe, expect, it } from 'vitest';
import { MAP_PALETTES } from '@/features/infrastructureMap/infrastructureMapRender';

describe("Patrol's colour", () => {
  it.each(['light', 'dark'] as const)('belongs to Patrol alone on the %s map', (theme) => {
    const { patrol, ...others } = MAP_PALETTES[theme];
    expect(Object.values(others)).not.toContain(patrol);
  });
});
