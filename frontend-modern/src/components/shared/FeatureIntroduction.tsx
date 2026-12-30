import { Show, createUniqueId, type JSX } from 'solid-js';
import { useKioskMode } from '@/hooks/useKioskMode';
import { closeIntroduction, introductionPending } from '@/stores/featureIntroductions';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { isFeatureAvailable } from '@/utils/featureReleases';
import type { IntroducedFeature } from '@/utils/newFeatures';
import { Button } from './Button';
import { Card } from './Card';

/** True while the page's introduction is on screen, for wording it would repeat. */
export function useIntroductionShown(feature: IntroducedFeature): () => boolean {
  const kioskMode = useKioskMode();
  return () =>
    isFeatureAvailable(feature) &&
    !kioskMode() &&
    !presentationPolicyIsReadOnly() &&
    introductionPending(feature);
}

/**
 * Introduces a new page on the page itself, once in each browser: what it is
 * for and one thing to do first. It stands above the page's results, so it stays
 * short enough to leave them on the first screen.
 */
export function FeatureIntroduction(props: {
  feature: IntroducedFeature;
  title: string;
  /** What the page does and what is left to choose, in a sentence or two. */
  lead: string;
  /** The one thing to do first. */
  action?: JSX.Element;
}) {
  const shown = useIntroductionShown(props.feature);
  const titleId = createUniqueId();
  return (
    <Show when={shown()}>
      <Card
        padding="sm"
        class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-4"
        role="region"
        aria-labelledby={titleId}
        data-testid={`introduction-${props.feature}`}
      >
        <div class="min-w-0 space-y-0.5">
          <h2 id={titleId} class="text-base font-semibold text-base-content">
            {props.title}
          </h2>
          <p class="max-w-3xl text-sm text-muted">{props.lead}</p>
        </div>
        <div class="flex shrink-0 flex-wrap items-center gap-2">
          {props.action}
          <Button
            variant="secondary"
            size="sm"
            class="min-h-11 sm:min-h-0"
            onClick={() => closeIntroduction(props.feature)}
          >
            Got it
          </Button>
        </div>
      </Card>
    </Show>
  );
}
