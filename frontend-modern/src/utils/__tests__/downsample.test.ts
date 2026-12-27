import { describe, it, expect } from 'vitest';
import { calculateOptimalPoints } from '../downsample';

describe('calculateOptimalPoints', () => {
  describe('sparkline mode', () => {
    it('returns ~1 point per 1.5 pixels', () => {
      const result = calculateOptimalPoints(120, 'sparkline');
      // 120px / 1.5 = 80 points
      expect(result).toBe(80);
    });

    it('clamps to minimum of 20 points', () => {
      const result = calculateOptimalPoints(10, 'sparkline');
      expect(result).toBe(20);
    });

    it('clamps to maximum of 100 points', () => {
      const result = calculateOptimalPoints(500, 'sparkline');
      expect(result).toBe(100);
    });
  });

  describe('history mode', () => {
    it('returns ~1 point per 2 pixels', () => {
      const result = calculateOptimalPoints(400, 'history');
      // 400px / 2 = 200 points
      expect(result).toBe(200);
    });

    it('clamps to minimum of 60 points', () => {
      const result = calculateOptimalPoints(50, 'history');
      expect(result).toBe(60);
    });

    it('clamps to maximum of 600 points', () => {
      const result = calculateOptimalPoints(2000, 'history');
      expect(result).toBe(600);
    });
  });
});
