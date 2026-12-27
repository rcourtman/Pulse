import { describe, expect, it } from 'vitest';
import { MAP_PALETTES } from '@/features/infrastructureMap/infrastructureMapRender';

describe('Patrol warnings on the map', () => {
  it.each(['light', 'dark'] as const)(
    'keeps Patrol brand colours out of the %s map palette',
    (theme) => {
      const palette = MAP_PALETTES[theme];
      expect(palette).not.toHaveProperty('patrol');
      const colours = Object.values(palette).map((value) => value.toLowerCase());
      expect(colours).not.toContain('#c026d3');
      expect(colours).not.toContain('#e879f9');
    },
  );
});
