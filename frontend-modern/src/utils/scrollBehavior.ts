import { REDUCED_MOTION_QUERY } from '@/components/shared/animatedNumberModel';

/** Smooth scrolling, unless the person asked their system for less motion. */
export const preferredScrollBehavior = (): ScrollBehavior =>
  typeof window !== 'undefined' &&
  typeof window.matchMedia === 'function' &&
  window.matchMedia(REDUCED_MOTION_QUERY)?.matches
    ? 'auto'
    : 'smooth';
