import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import ChevronUpIcon from 'lucide-solid/icons/chevron-up';
import { Show, type Component } from 'solid-js';

// Below the `sm` breakpoint a stack of charts can push everything after it
// off the screen, so chart groups show their first chart (plus any carrying
// a problem) and fold the rest behind this compact toggle. Wider layouts
// always show every chart and never render it.
export const PhoneChartsToggle: Component<{
  /** Names of the charts folded away on a phone, in display order. */
  hiddenLabels: readonly string[];
  expanded: boolean;
  onToggle: () => void;
  /** Id of the element holding the folded charts. */
  controls: string;
  testId?: string;
}> = (props) => (
  <Show when={props.hiddenLabels.length > 0 || props.expanded}>
    <button
      type="button"
      class="flex min-h-9 w-full items-center justify-center gap-1.5 rounded-xs border border-border/70 bg-surface-alt/60 px-3 py-1 text-xs font-medium text-muted transition-colors hover:bg-surface hover:text-base-content sm:hidden"
      aria-controls={props.controls}
      aria-expanded={props.expanded}
      data-testid={props.testId ?? 'history-phone-toggle'}
      onClick={() => props.onToggle()}
    >
      <span>{props.expanded ? 'Show fewer charts' : `Show ${props.hiddenLabels.join(', ')}`}</span>
      <Show
        when={props.expanded}
        fallback={<ChevronDownIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />}
      >
        <ChevronUpIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
      </Show>
    </button>
  </Show>
);
