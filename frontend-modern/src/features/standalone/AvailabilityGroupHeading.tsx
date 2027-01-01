import type { Component } from 'solid-js';
import {
  GROUPED_TABLE_ROW_BADGE_CLASS,
  GROUPED_TABLE_ROW_META_CLASS,
} from '@/components/shared/groupedTableRowPresentation';
import { StatusDot } from '@/components/shared/StatusDot';
import type { AvailabilityCheckGroupHeading } from './availabilityViewPresentation';

/** One group's name, size and health, the same in the table and the fleet view. */
export const AvailabilityGroupHeading: Component<{ heading: AvailabilityCheckGroupHeading }> = (
  props,
) => (
  <span class="flex min-w-0 items-center gap-2">
    <StatusDot size="sm" variant={props.heading.variant} ariaHidden />
    <span class="truncate" title={props.heading.label}>
      {props.heading.label}
    </span>
    <span class={`shrink-0 ${GROUPED_TABLE_ROW_BADGE_CLASS}`}>
      {props.heading.count} {props.heading.count === 1 ? 'check' : 'checks'}
    </span>
    <span
      class={`max-w-1/2 shrink-0 truncate ${GROUPED_TABLE_ROW_META_CLASS}`}
      title={props.heading.summary}
    >
      {props.heading.summary}
    </span>
  </span>
);
