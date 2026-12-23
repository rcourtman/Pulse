import { describe, expect, it } from 'vitest';
import patrolIntelligenceHeaderSource from '../PatrolIntelligenceHeader.tsx?raw';

describe('patrol commercial boundary', () => {
  it('keeps blocked provider readiness to one primary action', () => {
    expect(patrolIntelligenceHeaderSource).toContain('Fix setup');
  });
});
