import type { Component } from 'solid-js';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';

/** The Patrol tab in a drawer, marked the same way as Patrol everywhere else. */
export const PatrolTabLabel: Component = () => (
  <span class="inline-flex items-center gap-1.5">
    <PulsePatrolLogo class="h-3.5 w-3.5 shrink-0" decorative />
    Patrol
  </span>
);
