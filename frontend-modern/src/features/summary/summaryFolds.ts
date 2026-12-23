import { createSignal } from 'solid-js';

const HISTORY_KEY = 'summaryFolds';

const keptFolds = (): Record<string, boolean> => {
  const kept = (window.history.state as Record<string, unknown> | null)?.[HISTORY_KEY];
  return kept && typeof kept === 'object' ? (kept as Record<string, boolean>) : {};
};

/**
 * Whether one part of Summary is open. What someone opens or closes stays with
 * the page's history entry, so Back from a row returns to the same view, and a
 * new visit starts folded.
 */
export function createSummaryFold(id: string, openByDefault: () => boolean = () => false) {
  const [chosen, setChosen] = createSignal<boolean | undefined>(keptFolds()[id]);
  const open = () => chosen() ?? openByDefault();
  const choose = (next: boolean) => {
    if (next === open()) return;
    setChosen(next);
    window.history.replaceState(
      { ...window.history.state, [HISTORY_KEY]: { ...keptFolds(), [id]: next } },
      '',
    );
  };
  return [open, choose] as const;
}
